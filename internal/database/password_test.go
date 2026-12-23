package database

import (
	"context"
	"errors"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func TestPasswordTransactionRollbackAndStaleLogin(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if _, err := s.DB.Exec(`INSERT INTO users VALUES ('owner','admin','old-hash','owner',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions VALUES ('session','owner',9999999999)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions VALUES ('second-session','owner',9999999999)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO users VALUES ('viewer','reader','other-hash','viewer',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions VALUES ('viewer-session','viewer',9999999999)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_password_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, "owner", "old-hash", "new-hash", "local-console", "auth.password.reset"); err == nil {
		t.Fatal("audit failure accepted")
	}
	hash, _ := s.PasswordHash(ctx, "owner")
	if hash != "old-hash" {
		t.Fatal("failed audit changed password")
	}
	if _, err := s.Session(ctx, "session"); err != nil {
		t.Fatal("failed audit revoked session", err)
	}
	if _, err := s.DB.Exec(`DROP TRIGGER reject_password_audit`); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, "owner", "old-hash", "new-hash", "local-console", "auth.password.reset"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, "session"); err == nil {
		t.Fatal("reset session survived")
	}
	if _, err := s.Session(ctx, "second-session"); err == nil {
		t.Fatal("second session survived reset")
	}
	if _, err := s.Session(ctx, "viewer-session"); err != nil {
		t.Fatal("other account session revoked", err)
	}
	// Models a login which verified old-hash before the reset committed.
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.LockPassword(ctx, tx, "owner", "old-hash"); !errors.Is(err, ErrPasswordChanged) {
		t.Fatal("stale login accepted", err)
	}
	tx.Rollback()
	if err := s.ChangePassword(ctx, "owner", "old-hash", "third-hash", "local-console", "auth.password.reset"); !errors.Is(err, ErrPasswordChanged) {
		t.Fatal("concurrent stale reset accepted", err)
	}
	hash, _ = s.PasswordHash(ctx, "owner")
	if hash != "new-hash" {
		t.Fatal("stale reset changed password")
	}
}
