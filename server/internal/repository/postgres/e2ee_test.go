package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ekhrunov/messenger/server/internal/repository"
)

func TestE2EERepository_AddMembersWithKeyVersion(t *testing.T) {
	wraps := map[string]json.RawMessage{"u1": json.RawMessage(`{"v":1}`), "u2": json.RawMessage(`{"v":1}`)}

	t.Run("stores memberships, version and wraps in one transaction", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("create sqlmock: %v", err)
		}
		defer db.Close()

		mock.ExpectBegin()
		mock.ExpectExec(`INSERT INTO user_chats`).WithArgs("chat", `["u1","u2"]`).WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectQuery(`SELECT user_id FROM user_chats WHERE chat_id = \$1 ORDER BY user_id FOR UPDATE`).WithArgs("chat").
			WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow("u1").AddRow("u2"))
		mock.ExpectExec(`INSERT INTO chat_key_versions`).WithArgs("key", "chat", "admin").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`INSERT INTO user_chat_key_wraps`).WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectExec(`UPDATE chats SET key_rotation_needed = false`).WithArgs("chat").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		if err := NewE2EERepository(db).AddMembersWithKeyVersion(context.Background(), "chat", []string{"u1", "u2"}, "key", "admin", wraps); err != nil {
			t.Fatalf("AddMembersWithKeyVersion() error = %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("sql expectations: %v", err)
		}
	})

	t.Run("an existing member rolls the whole batch back", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("create sqlmock: %v", err)
		}
		defer db.Close()

		mock.ExpectBegin()
		mock.ExpectExec(`INSERT INTO user_chats`).WillReturnError(&pgconn.PgError{Code: "23505"})
		mock.ExpectRollback()

		err = NewE2EERepository(db).AddMembersWithKeyVersion(context.Background(), "chat", []string{"u1", "u2"}, "key", "admin", wraps)
		if !errors.Is(err, repository.ErrAlreadyMember) {
			t.Fatalf("error = %v, want ErrAlreadyMember", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("sql expectations: %v", err)
		}
	})

	t.Run("a reused key id rolls the memberships back", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("create sqlmock: %v", err)
		}
		defer db.Close()

		mock.ExpectBegin()
		mock.ExpectExec(`INSERT INTO user_chats`).WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectQuery(`SELECT user_id FROM user_chats WHERE chat_id = \$1 ORDER BY user_id FOR UPDATE`).WithArgs("chat").
			WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow("u1").AddRow("u2"))
		mock.ExpectExec(`INSERT INTO chat_key_versions`).WillReturnError(&pgconn.PgError{Code: "23505"})
		mock.ExpectRollback()

		err = NewE2EERepository(db).AddMembersWithKeyVersion(context.Background(), "chat", []string{"u1", "u2"}, "key", "admin", wraps)
		if !errors.Is(err, repository.ErrKeyVersionExists) {
			t.Fatalf("error = %v, want ErrKeyVersionExists", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("sql expectations: %v", err)
		}
	})
}

func TestE2EERepository_AddKeyVersionClearsRotationFlag(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id FROM user_chats WHERE chat_id = \$1 ORDER BY user_id FOR UPDATE`).WithArgs("chat").
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow("admin"))
	mock.ExpectExec(`INSERT INTO chat_key_versions`).WithArgs("key", "chat", "admin").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO user_chat_key_wraps`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE chats SET key_rotation_needed = false`).WithArgs("chat").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	wraps := map[string]json.RawMessage{"admin": json.RawMessage(`{"v":1}`)}
	if err := NewE2EERepository(db).AddKeyVersion(context.Background(), "chat", "key", "admin", wraps); err != nil {
		t.Fatalf("AddKeyVersion() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestE2EERepository_AddKeyVersionRejectsChangedMembers(t *testing.T) {
	cases := map[string][]string{
		"a member without a wrap":      {"admin", "other"},
		"a wrap for a departed member": {},
	}
	for name, members := range cases {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("create sqlmock: %v", err)
			}
			defer db.Close()

			rows := sqlmock.NewRows([]string{"user_id"})
			for _, m := range members {
				rows.AddRow(m)
			}
			mock.ExpectBegin()
			mock.ExpectQuery(`FOR UPDATE`).WithArgs("chat").WillReturnRows(rows)
			mock.ExpectRollback()

			wraps := map[string]json.RawMessage{"admin": json.RawMessage(`{"v":1}`)}
			err = NewE2EERepository(db).AddKeyVersion(context.Background(), "chat", "key", "admin", wraps)
			if !errors.Is(err, repository.ErrMemberSetChanged) {
				t.Fatalf("error = %v, want ErrMemberSetChanged", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("sql expectations: %v", err)
			}
		})
	}
}

func TestE2EERepository_KeyRotationRequired(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT key_rotation_needed FROM chats WHERE id = \$1`).WithArgs("chat").
		WillReturnRows(sqlmock.NewRows([]string{"key_rotation_needed"}).AddRow(true))

	got, err := NewE2EERepository(db).KeyRotationRequired(context.Background(), "chat")
	if err != nil || !got {
		t.Fatalf("KeyRotationRequired() = %v, %v, want true, nil", got, err)
	}
}
