package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

// TwoFactor is one account's authenticator. Secret stays sealed here.
type TwoFactor struct {
	Secret      string
	ConfirmedAt int64
	LastStep    int64
	BackupCodes string // hashes, separated by spaces
}

func (v TwoFactor) On() bool { return v.ConfirmedAt > 0 }
func (v TwoFactor) CodesLeft() int {
	return len(strings.Fields(v.BackupCodes))
}

// TwoFactor returns an empty value for an account without one.
func (s *Store) TwoFactor(ctx context.Context, user string) (TwoFactor, error) {
	var v TwoFactor
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT secret,confirmed_at,last_step,backup_codes FROM account_security WHERE user_id=?`), user).Scan(&v.Secret, &v.ConfirmedAt, &v.LastStep, &v.BackupCodes)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	return v, err
}

// TwoFactorAccounts lists the accounts that have it turned on.
func (s *Store) TwoFactorAccounts(ctx context.Context) (map[string]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id FROM account_security WHERE confirmed_at>0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

var ErrTwoFactor = errors.New("two-factor login is already on for this account")

// StartTwoFactor stores an unconfirmed secret. It never replaces a working one.
func (s *Store) StartTwoFactor(ctx context.Context, user, sealed string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM account_security WHERE user_id=? AND confirmed_at=0`), user); err != nil {
		return err
	}
	var count int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM account_security WHERE user_id=?`), user).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return ErrTwoFactor
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO account_security(user_id,secret,confirmed_at,last_step,backup_codes) VALUES (?,?,0,0,'')`), user, sealed); err != nil {
		return err
	}
	return tx.Commit()
}

// ConfirmTwoFactor turns it on and signs out the account's other sessions.
func (s *Store) ConfirmTwoFactor(ctx context.Context, user, sealed string, step int64, codes []string, session string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE account_security SET confirmed_at=?,last_step=?,backup_codes=? WHERE user_id=? AND secret=? AND confirmed_at=0`), time.Now().UnixMilli(), step, strings.Join(codes, " "), user, sealed)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrTwoFactor
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM sessions WHERE user_id=? AND token_hash<>?`), user, session); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, user, "auth.two_factor.on", user); err != nil {
		return err
	}
	return tx.Commit()
}

// SpendStep accepts each authenticator code once.
func (s *Store) SpendStep(ctx context.Context, user string, step int64) (bool, error) {
	result, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE account_security SET last_step=? WHERE user_id=? AND last_step<?`), step, user, step)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// SpendBackupCode removes a matching code. Two simultaneous uses cannot both win.
func (s *Store) SpendBackupCode(ctx context.Context, user, hash string) (bool, error) {
	v, err := s.TwoFactor(ctx, user)
	if err != nil || !v.On() {
		return false, err
	}
	left, found := []string{}, false
	for _, stored := range strings.Fields(v.BackupCodes) {
		if stored == hash {
			found = true
		} else {
			left = append(left, stored)
		}
	}
	if !found {
		return false, nil
	}
	result, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE account_security SET backup_codes=? WHERE user_id=? AND backup_codes=?`), strings.Join(left, " "), user, v.BackupCodes)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// RemoveTwoFactor turns it off. Removing somebody else's also signs them out.
func (s *Store) RemoveTwoFactor(ctx context.Context, actor, user string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM account_security WHERE user_id=?`), user)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, sql.ErrNoRows)
	}
	if actor != user {
		if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM sessions WHERE user_id=?`), user); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "auth.two_factor.off", user); err != nil {
		return err
	}
	return tx.Commit()
}

// API keys act as the account that made them, for reading only.

type APIKey struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

var ErrKeyInput = errors.New("name the key with 1 to 64 characters; an account can hold 10 keys")

func (s *Store) APIKeys(ctx context.Context, user string) ([]APIKey, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT id,name,created_at,last_used_at FROM api_keys WHERE user_id=? ORDER BY created_at DESC,id`), user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []APIKey{}
	for rows.Next() {
		var v APIKey
		if err = rows.Scan(&v.ID, &v.Name, &v.CreatedAt, &v.LastUsedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) AddAPIKey(ctx context.Context, user, name, hash string) error {
	name, err := cleanText(name, "key name", 64, false)
	if err != nil || name == "" {
		return ErrKeyInput
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM api_keys WHERE user_id=?`), user).Scan(&count); err != nil {
		return err
	}
	if count >= 10 {
		return ErrKeyInput
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO api_keys(id,user_id,name,key_hash,created_at,last_used_at) VALUES (?,?,?,?,?,0)`), security.Token(), user, name, hash, time.Now().UnixMilli()); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, user, "auth.api_key.create", user); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteAPIKey(ctx context.Context, user, id string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM api_keys WHERE id=? AND user_id=?`), id, user)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, sql.ErrNoRows)
	}
	if err = s.auditTx(ctx, tx, user, "auth.api_key.delete", user); err != nil {
		return err
	}
	return tx.Commit()
}

// KeyOwner returns the current account behind a key and notes its use, at most
// once a minute.
func (s *Store) KeyOwner(ctx context.Context, hash string) (User, error) {
	var u User
	var id string
	var used int64
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT u.id,u.username,u.role,k.id,k.last_used_at FROM api_keys k JOIN users u ON u.id=k.user_id WHERE k.key_hash=?`), hash).Scan(&u.ID, &u.Username, &u.Role, &id, &used)
	if err != nil {
		return u, err
	}
	if now := time.Now().UnixMilli(); now-used > 60000 {
		_, err = s.DB.ExecContext(ctx, s.Bind(`UPDATE api_keys SET last_used_at=? WHERE id=?`), now, id)
	}
	return u, err
}
