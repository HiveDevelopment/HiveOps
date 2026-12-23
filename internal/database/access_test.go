package database

import (
	"context"
	"errors"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func TestAccessUpgradePreservesDataAndDeniesImplicitGrants(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, query := range []string{
		`INSERT INTO users VALUES ('owner','admin','owner-hash','owner',1)`,
		`INSERT INTO users VALUES ('admin','staff','staff-hash','admin',1)`,
		`INSERT INTO game_servers VALUES ('a','Existing','localhost',28960,'iw4x',1)`,
		`INSERT INTO sessions VALUES ('session','admin',9999999999)`,
		`DROP TABLE server_access`, `DELETE FROM schema_migrations WHERE version>=8`,
	} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal("migration retry", err)
	}
	if allowed, err := s.ServerAllowed(ctx, "admin", "a", "servers.read"); err != nil || allowed {
		t.Fatal("legacy staff given implicit access", err)
	}
	if allowed, err := s.ServerAllowed(ctx, "owner", "a", "rcon.configure"); err != nil || !allowed {
		t.Fatal("owner locked out", err)
	}
	if _, err := s.Session(ctx, "session"); err != nil {
		t.Fatal("upgrade destroyed session", err)
	}
	if hash, err := s.PasswordHash(ctx, "admin"); err != nil || hash != "staff-hash" {
		t.Fatal("upgrade changed password")
	}
	grant := []ServerAccess{{ServerID: "a", Manage: true, RCONRead: true, RCONExecute: true}}
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_access_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "admin", grant); err == nil {
		t.Fatal("audit failure accepted")
	}
	if _, err := s.Session(ctx, "session"); err != nil {
		t.Fatal("failed change revoked session")
	}
	if grants, err := s.ServerAccess(ctx, "admin"); err != nil || len(grants) != 0 {
		t.Fatal("failed change leaked grants")
	}
	if _, err := s.DB.Exec(`DROP TRIGGER reject_access_audit`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "admin", grant); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, "session"); err == nil {
		t.Fatal("access change did not revoke session")
	}
	for _, cap := range []string{"servers.read", "servers.manage", "rcon.read", "rcon.execute"} {
		if allowed, err := s.ServerAllowed(ctx, "admin", "a", cap); err != nil || !allowed {
			t.Fatal("grant missing", cap, err)
		}
	}
	if err := s.ReplaceServerAccess(ctx, "admin", "owner", nil); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("non-owner changed grants", err)
	}
	if _, err := s.DB.Exec(`UPDATE users SET role='viewer' WHERE id='admin'`); err != nil {
		t.Fatal(err)
	}
	if allowed, err := s.ServerAllowed(ctx, "admin", "a", "rcon.execute"); err != nil || allowed {
		t.Fatal("grant elevated role", err)
	}
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id='admin'`); err != nil {
		t.Fatal(err)
	}
	if grants, err := s.ServerAccess(ctx, "admin"); err != nil || len(grants) != 0 {
		t.Fatal("deleted staff retained grants")
	}
}
