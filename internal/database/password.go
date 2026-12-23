package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

var ErrPasswordChanged = errors.New("account changed; retry with current credentials")

// LockPassword serializes session issuance and password updates on the user row.
// The no-op UPDATE acquires a write lock on every supported provider; its affected
// row count is deliberately ignored (MySQL may report zero for unchanged values).
func (s *Store) LockPassword(ctx context.Context, tx *sql.Tx, id, expected string) error {
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE users SET username=username WHERE id=?`), id); err != nil {
		return err
	}
	var current string
	err := tx.QueryRowContext(ctx, s.Bind(`SELECT password_hash FROM users WHERE id=?`), id).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && current != expected) {
		return ErrPasswordChanged
	}
	return err
}

func (s *Store) PasswordHash(ctx context.Context, id string) (string, error) {
	var hash string
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT password_hash FROM users WHERE id=?`), id).Scan(&hash)
	return hash, err
}

// ChangePassword atomically replaces the verified hash, revokes every session,
// and API key, and records only account identifiers. Passwords/hashes never enter the audit.
func (s *Store) ChangePassword(ctx context.Context, id, expected, replacement, actor, action string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.LockPassword(ctx, tx, id, expected); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE users SET password_hash=? WHERE id=?`), replacement, id); err != nil {
		return err
	}
	for _, table := range []string{"sessions", "api_keys"} {
		if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM `+table+` WHERE user_id=?`), id); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor, action, id, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}
