package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ekhrunov/messenger/server/internal/domain"
	"github.com/ekhrunov/messenger/server/internal/repository"
)

type ChatRepository struct {
	db *sql.DB
}

func NewChatRepository(db *sql.DB) *ChatRepository {
	return &ChatRepository{db: db}
}

var _ repository.ChatRepository = (*ChatRepository)(nil)

func (r *ChatRepository) List(ctx context.Context, filter repository.ChatFilter) ([]domain.Chat, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.id,
			uc.name,
			c.disappear_after_minutes,
			c.created_by,
			(ca.user_id IS NOT NULL) AS is_admin,
			c.created_at,
			c.updated_at,
			COUNT(um.message_id)::int AS unread_message_count
		FROM chats c
		INNER JOIN user_chats uc ON uc.chat_id = c.id AND uc.user_id = $1
		LEFT JOIN unread_messages um ON um.chat_id = c.id AND um.user_id = $1
		LEFT JOIN chat_admins ca ON ca.chat_id = c.id AND ca.user_id = $1
		GROUP BY c.id, uc.name, c.disappear_after_minutes, c.created_by, ca.user_id, c.created_at, c.updated_at
		ORDER BY c.updated_at DESC`, filter.UserID)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	defer rows.Close()

	var chats []domain.Chat
	for rows.Next() {
		chat, err := scanChat(rows)
		if err != nil {
			return nil, err
		}
		chats = append(chats, chat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chats: %w", err)
	}

	return chats, nil
}

func (r *ChatRepository) Create(ctx context.Context, name string, userIDs []string, disappearAfterMinutes int, createdBy string) (domain.Chat, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Chat{}, fmt.Errorf("begin create chat tx: %w", err)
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

	if err := tx.Commit(); err != nil {
		return domain.Chat{}, fmt.Errorf("commit create chat tx: %w", err)
	}

	return chat, nil
}

func (r *ChatRepository) UserBelongsToChat(ctx context.Context, chatID, userID string) (bool, error) {
	var belongs bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM user_chats
			WHERE chat_id = $1 AND user_id = $2
		)`, chatID, userID).Scan(&belongs); err != nil {
		return false, fmt.Errorf("check chat membership: %w", err)
	}

	return belongs, nil
}

func (r *ChatRepository) IsAdmin(ctx context.Context, chatID, userID string) (bool, error) {
	var isAdmin bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM chat_admins
			WHERE chat_id = $1 AND user_id = $2
		)`, chatID, userID).Scan(&isAdmin); err != nil {
		return false, fmt.Errorf("check chat admin: %w", err)
	}

	return isAdmin, nil
}

func (r *ChatRepository) ListMembers(ctx context.Context, chatID string) ([]domain.ChatMember, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.id, u.oidc_provider_id, u.subject, u.name, u.created_at, u.updated_at,
			(ca.user_id IS NOT NULL) AS is_admin
		FROM user_chats uc
		INNER JOIN users u ON u.id = uc.user_id
		LEFT JOIN chat_admins ca ON ca.chat_id = uc.chat_id AND ca.user_id = uc.user_id
		WHERE uc.chat_id = $1
		ORDER BY u.name, u.id`, chatID)
	if err != nil {
		return nil, fmt.Errorf("list chat members: %w", err)
	}
	defer rows.Close()

	var members []domain.ChatMember
	for rows.Next() {
		var member domain.ChatMember
		var name sql.NullString
		if err := rows.Scan(
			&member.ID,
			&member.OIDCProviderID,
			&member.Subject,
			&name,
			&member.CreatedAt,
			&member.UpdatedAt,
			&member.IsAdmin,
		); err != nil {
			return nil, fmt.Errorf("scan chat member: %w", err)
		}
		member.Name = name.String
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chat members: %w", err)
	}

	return members, nil
}

func (r *ChatRepository) RemoveMember(ctx context.Context, chatID, userID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin remove member tx: %w", err)
	}
	defer tx.Rollback()

	// Lock every membership row of the chat so concurrent removals run one after another; under read committed
	// the later one then sees the earlier one's deletes when it checks for a remaining member or admin.
	rows, err := tx.QueryContext(ctx, `
		SELECT user_id FROM user_chats WHERE chat_id = $1 ORDER BY user_id FOR UPDATE`, chatID)
	if err != nil {
		return fmt.Errorf("lock chat members: %w", err)
	}
	memberCount, found := 0, false
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan locked chat member: %w", err)
		}
		memberCount++
		found = found || id == userID
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("iterate locked chat members: %w", err)
	}
	if !found {
		return repository.ErrChatMemberNotFound
	}
	if memberCount == 1 {
		return repository.ErrLastChatMember
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM user_chats
		WHERE chat_id = $1 AND user_id = $2`, chatID, userID); err != nil {
		return fmt.Errorf("delete user_chat: %w", err)
	}

	for _, stmt := range []struct{ name, query string }{
		{"unread_messages", `DELETE FROM unread_messages WHERE chat_id = $1 AND user_id = $2`},
		{"user_chat_key_wraps", `DELETE FROM user_chat_key_wraps WHERE chat_id = $1 AND user_id = $2`},
		{"chat_admins", `DELETE FROM chat_admins WHERE chat_id = $1 AND user_id = $2`},
	} {
		if _, err := tx.ExecContext(ctx, stmt.query, chatID, userID); err != nil {
			return fmt.Errorf("delete %s: %w", stmt.name, err)
		}
	}

	var hasAdmin bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM chat_admins WHERE chat_id = $1)`, chatID).Scan(&hasAdmin); err != nil {
		return fmt.Errorf("check remaining chat admins: %w", err)
	}
	if !hasAdmin {
		return repository.ErrLastChatAdmin
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE chats SET key_rotation_needed = true WHERE id = $1`, chatID); err != nil {
		return fmt.Errorf("flag chat key rotation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit remove member tx: %w", err)
	}

	return nil
}

func (r *ChatRepository) UnreadCountsForChat(ctx context.Context, chatID string) ([]repository.ChatUnreadCount, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT uc.user_id, COUNT(um.message_id)::int
		FROM user_chats uc
		LEFT JOIN unread_messages um
			ON um.chat_id = uc.chat_id AND um.user_id = uc.user_id
		WHERE uc.chat_id = $1
		GROUP BY uc.user_id`, chatID)
	if err != nil {
		return nil, fmt.Errorf("unread counts for chat: %w", err)
	}
	defer rows.Close()

	var counts []repository.ChatUnreadCount
	for rows.Next() {
		var item repository.ChatUnreadCount
		if err := rows.Scan(&item.UserID, &item.Count); err != nil {
			return nil, fmt.Errorf("scan unread count: %w", err)
		}
		counts = append(counts, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unread counts: %w", err)
	}

	return counts, nil
}

func (r *ChatRepository) ListUnreadChatsForUser(ctx context.Context, userID string) ([]repository.UserChatUnread, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT um.chat_id, COUNT(um.message_id)::int, c.updated_at
		FROM unread_messages um
		INNER JOIN chats c ON c.id = um.chat_id
		WHERE um.user_id = $1
		GROUP BY um.chat_id, c.updated_at
		ORDER BY c.updated_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list unread chats for user: %w", err)
	}
	defer rows.Close()

	var chats []repository.UserChatUnread
	for rows.Next() {
		var item repository.UserChatUnread
		if err := rows.Scan(&item.ChatID, &item.Count, &item.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan unread chat: %w", err)
		}
		chats = append(chats, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unread chats: %w", err)
	}

	return chats, nil
}

type chatRow interface {
	Scan(dest ...any) error
}

func scanChat(row chatRow) (domain.Chat, error) {
	var chat domain.Chat
	var name sql.NullString
	var createdBy sql.NullString

	if err := row.Scan(
		&chat.ID,
		&name,
		&chat.DisappearAfterMinutes,
		&createdBy,
		&chat.IsAdmin,
		&chat.CreatedAt,
		&chat.UpdatedAt,
		&chat.UnreadMessageCount,
	); err != nil {
		return domain.Chat{}, fmt.Errorf("scan chat: %w", err)
	}

	chat.Name = name.String
	chat.CreatedBy = createdBy.String

	return chat, nil
}
