package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ekhrunov/messenger/server/internal/domain"
	"github.com/ekhrunov/messenger/server/internal/repository"
)

type E2EERepository struct {
	db *sql.DB
}

func NewE2EERepository(db *sql.DB) *E2EERepository {
	return &E2EERepository{db: db}
}

var _ repository.E2EERepository = (*E2EERepository)(nil)

func (r *E2EERepository) UpsertIdentityKey(ctx context.Context, userID, deviceID string, publicKey json.RawMessage) error {
	if deviceID == "" {
		deviceID = "default"
	}

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO user_identity_keys (user_id, device_id, public_key)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE
		SET device_id = EXCLUDED.device_id,
		    public_key = EXCLUDED.public_key,
		    updated_at = NOW()`, userID, deviceID, publicKey)
	if err != nil {
		return fmt.Errorf("upsert identity key: %w", err)
	}

	return nil
}

func (r *E2EERepository) GetIdentityKey(ctx context.Context, userID string) (domain.UserIdentityKey, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT user_id, device_id, public_key, created_at, updated_at
		FROM user_identity_keys
		WHERE user_id = $1`, userID)

	var item domain.UserIdentityKey
	if err := row.Scan(&item.UserID, &item.DeviceID, &item.PublicKey, &item.CreatedAt, &item.UpdatedAt); err != nil {
		if err == sql.ErrNoRows {
			return domain.UserIdentityKey{}, fmt.Errorf("identity key not found")
		}
		return domain.UserIdentityKey{}, fmt.Errorf("get identity key: %w", err)
	}

	return item, nil
}

func (r *E2EERepository) CreateChatWithKeys(
	ctx context.Context,
	name string,
	userIDs []string,
	keyID, createdBy string,
	wraps map[string]json.RawMessage,
	disappearAfterMinutes int,
) (domain.Chat, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Chat{}, fmt.Errorf("begin create e2ee chat tx: %w", err)
	}
	defer tx.Rollback()

	var chat domain.Chat
	row := tx.QueryRowContext(ctx, `
		INSERT INTO chats (disappear_after_minutes, created_by)
		VALUES ($1, $2)
		RETURNING id, disappear_after_minutes, created_by, created_at, updated_at`, disappearAfterMinutes, createdBy)
	var chatCreatedBy sql.NullString
	if err := row.Scan(&chat.ID, &chat.DisappearAfterMinutes, &chatCreatedBy, &chat.CreatedAt, &chat.UpdatedAt); err != nil {
		return domain.Chat{}, fmt.Errorf("insert chat: %w", err)
	}
	chat.CreatedBy = chatCreatedBy.String
	chat.Name = name

	for _, userID := range userIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_chats (chat_id, user_id, name)
			VALUES ($1, $2, $3)`, chat.ID, userID, nullString(name)); err != nil {
			return domain.Chat{}, fmt.Errorf("insert user_chat: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_admins (chat_id, user_id)
		VALUES ($1, $2)`, chat.ID, createdBy); err != nil {
		return domain.Chat{}, fmt.Errorf("insert chat admin: %w", err)
	}
	chat.IsAdmin = true

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_key_versions (id, chat_id, created_by)
		VALUES ($1, $2, $3)`, keyID, chat.ID, createdBy); err != nil {
		return domain.Chat{}, fmt.Errorf("insert chat key version: %w", err)
	}

	if err := insertKeyWraps(ctx, tx, chat.ID, keyID, wraps); err != nil {
		return domain.Chat{}, err
	}

	if err := tx.Commit(); err != nil {
		return domain.Chat{}, fmt.Errorf("commit create e2ee chat tx: %w", err)
	}

	return chat, nil
}

func (r *E2EERepository) ListKeyWrapsForUser(ctx context.Context, chatID, userID string) ([]domain.UserChatKeyWrap, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT chat_id, key_id, user_id, wrap, created_at
		FROM user_chat_key_wraps
		WHERE chat_id = $1 AND user_id = $2
		ORDER BY created_at ASC, key_id ASC`, chatID, userID)
	if err != nil {
		return nil, fmt.Errorf("list key wraps: %w", err)
	}
	defer rows.Close()

	var wraps []domain.UserChatKeyWrap
	for rows.Next() {
		var item domain.UserChatKeyWrap
		if err := rows.Scan(&item.ChatID, &item.KeyID, &item.UserID, &item.Wrap, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan key wrap: %w", err)
		}
		wraps = append(wraps, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate key wraps: %w", err)
	}

	return wraps, nil
}

func (r *E2EERepository) KeyRotationRequired(ctx context.Context, chatID string) (bool, error) {
	var required bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT key_rotation_needed FROM chats WHERE id = $1`, chatID).Scan(&required); err != nil {
		return false, fmt.Errorf("get chat key rotation flag: %w", err)
	}
	return required, nil
}

func (r *E2EERepository) AddKeyVersion(ctx context.Context, chatID, keyID, createdBy string, wraps map[string]json.RawMessage) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin add key version tx: %w", err)
	}
	defer tx.Rollback()

	if err := lockMembersMatchWraps(ctx, tx, chatID, wraps); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_key_versions (id, chat_id, created_by)
		VALUES ($1, $2, $3)`, keyID, chatID, createdBy); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return repository.ErrKeyVersionExists
		}
		return fmt.Errorf("insert chat key version: %w", err)
	}

	if err := insertKeyWraps(ctx, tx, chatID, keyID, wraps); err != nil {
		return err
	}

	if err := clearKeyRotation(ctx, tx, chatID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit add key version tx: %w", err)
	}
	return nil
}

func (r *E2EERepository) AddMembersWithKeyVersion(ctx context.Context, chatID string, userIDs []string, keyID, createdBy string, wraps map[string]json.RawMessage) error {
	payload, err := json.Marshal(userIDs)
	if err != nil {
		return fmt.Errorf("encode new members: %w", err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin add members tx: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_chats (chat_id, user_id, name)
		SELECT $1::uuid, m::uuid, (SELECT name FROM user_chats WHERE chat_id = $1::uuid LIMIT 1)
		FROM jsonb_array_elements_text($2::jsonb) AS m`, chatID, string(payload)); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return repository.ErrAlreadyMember
		}
		return fmt.Errorf("insert user_chats: %w", err)
	}

	if err := lockMembersMatchWraps(ctx, tx, chatID, wraps); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_key_versions (id, chat_id, created_by)
		VALUES ($1, $2, $3)`, keyID, chatID, createdBy); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return repository.ErrKeyVersionExists
		}
		return fmt.Errorf("insert chat key version: %w", err)
	}

	if err := insertKeyWraps(ctx, tx, chatID, keyID, wraps); err != nil {
		return err
	}

	if err := clearKeyRotation(ctx, tx, chatID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit add members tx: %w", err)
	}
	return nil
}

// lockMembersMatchWraps locks every membership row of the chat (the same lock RemoveMember takes, ordered by user id)
// and checks that wraps holds exactly one entry per member that is still in the chat. Without the lock a member who
// leaves while a key version is being added would keep a stored wrap for it, and the rotation flag set by the leave
// would be cleared. It returns repository.ErrMemberSetChanged when the member list changed since the wraps were built.
func lockMembersMatchWraps(ctx context.Context, tx *sql.Tx, chatID string, wraps map[string]json.RawMessage) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT user_id FROM user_chats WHERE chat_id = $1 ORDER BY user_id FOR UPDATE`, chatID)
	if err != nil {
		return fmt.Errorf("lock chat members: %w", err)
	}
	defer rows.Close()

	members := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scan locked chat member: %w", err)
		}
		if _, ok := wraps[id]; !ok {
			return repository.ErrMemberSetChanged
		}
		members++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate locked chat members: %w", err)
	}
	if members != len(wraps) {
		return repository.ErrMemberSetChanged
	}
	return nil
}

// insertKeyWraps stores every member's wrap of one chat key version with a
// single statement; wraps maps user id to the wrap JSON.
func insertKeyWraps(ctx context.Context, tx *sql.Tx, chatID, keyID string, wraps map[string]json.RawMessage) error {
	payload, err := json.Marshal(wraps)
	if err != nil {
		return fmt.Errorf("encode chat key wraps: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_chat_key_wraps (chat_id, key_id, user_id, wrap)
		SELECT $1::uuid, $2::uuid, w.key::uuid, w.value
		FROM jsonb_each($3::jsonb) AS w`, chatID, keyID, string(payload)); err != nil {
		return fmt.Errorf("insert chat key wraps: %w", err)
	}
	return nil
}

// clearKeyRotation marks the chat's key as fresh again; a new key version is wrapped only for current members.
func clearKeyRotation(ctx context.Context, tx *sql.Tx, chatID string) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE chats SET key_rotation_needed = false WHERE id = $1`, chatID); err != nil {
		return fmt.Errorf("clear chat key rotation flag: %w", err)
	}
	return nil
}
