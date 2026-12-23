package database

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func TestPublicationUpgradeAndAuditRollback(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, q := range []string{
		`INSERT INTO users VALUES ('owner','owner','unchanged-hash','owner',1)`,
		`INSERT INTO sessions VALUES ('session','owner',9999999999)`,
		`INSERT INTO game_servers VALUES ('old','Existing','localhost',28960,'iw4x',1)`,
		`DROP TABLE server_publication`,
		`DELETE FROM schema_migrations WHERE version>=10`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	all := Publication{true, true, true, true, true}
	if p, err := s.Publication(ctx, "old"); err != nil || p != all {
		t.Fatal("upgrade did not preserve existing public visibility", p, err)
	}
	if _, err := s.Session(ctx, "session"); err != nil {
		t.Fatal("session lost", err)
	}
	if hash, err := s.PasswordHash(ctx, "owner"); err != nil || hash != "unchanged-hash" {
		t.Fatal("password changed", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES ('new','Private','localhost',28961,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Publication(ctx, "new"); err != nil || p != (Publication{}) {
		t.Fatal("new server published by migration rerun", p, err)
	}
	if _, err := s.Publication(ctx, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER fail_publication_audit BEFORE INSERT ON audit_log WHEN NEW.action='server.publication.update' BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplacePublication(ctx, "owner", "old", Publication{}); err == nil {
		t.Fatal("audit failure accepted")
	}
	if p, err := s.Publication(ctx, "old"); err != nil || p != all {
		t.Fatal("audit failure did not roll back", p, err)
	}
	if _, err := s.DB.Exec(`DROP TRIGGER fail_publication_audit`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplacePublication(ctx, "owner", "old", Publication{}); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Publication(ctx, "old"); err != nil || p != (Publication{}) {
		t.Fatal("rerun republished hidden server", p, err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='server.publication.update' AND actor_id='owner' AND target_id='old'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("audit missing", count, err)
	}
	if err := s.ReplacePublication(ctx, "owner", "new", all); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM game_servers WHERE id='new'`); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM server_publication WHERE server_id='new'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("orphan publication", count, err)
	}

}
