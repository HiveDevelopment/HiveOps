package database

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func backupFixture(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(context.Background(), config.Config{Provider: "sqlite", DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	for _, q := range []string{
		`PRAGMA wal_autocheckpoint=0`,
		`INSERT INTO users VALUES ('owner','owner','private-password-hash','owner',1)`,
		`INSERT INTO sessions VALUES ('old-session','owner',9999999999)`,
		`INSERT INTO game_servers VALUES ('server','Fixture','127.0.0.1',28960,'iw4x',1)`,
		`INSERT INTO ingestion_sources VALUES ('source','server',5,'anchor')`,
		`INSERT INTO events VALUES ('event','server','source',0,'Unparsed','{"raw_base64":"cmF3"}',1)`,
		`INSERT INTO event_outbox(event_id,processed) VALUES ('event',0)`,
		`INSERT INTO rcon_commands(id,server_id,actor_id,action,state,detail,requested_at) VALUES ('queued','server','owner','map','queued','fixture',1)`,
		`INSERT INTO rcon_commands(id,server_id,actor_id,action,state,detail,requested_at) VALUES ('running','server','owner','say','running','fixture',2)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return s, dir
}

func TestSQLiteBackupIncludesWALAndRestorePreservesDataWithSafeOperations(t *testing.T) {
	ctx := context.Background()
	s, source := backupFixture(t)
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle ' unicode café")
	if info, err := os.Stat(filepath.Join(source, "hiveops.db-wal")); err != nil || info.Size() == 0 {
		t.Fatal("fixture must have uncheckpointed WAL", err)
	}
	m, err := BackupSQLite(ctx, source, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != CurrentSchemaVersion || m.Rows["events"] != 1 || m.Rows["sessions"] != 1 || m.Rows["rcon_commands"] != 2 {
		t.Fatal("snapshot missing WAL records", m.Rows)
	}
	if _, err := VerifySQLiteBackup(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatal("backup mutated source sessions", err)
	}
	restored := filepath.Join(root, "restored")
	report, err := RestoreSQLite(ctx, bundle, restored)
	if err != nil {
		t.Fatal(err)
	}
	if report.SessionsRevoked != 1 || report.QueuedCancelled != 1 || report.RunningUnknown != 1 {
		t.Fatal("restore safety not applied", report)
	}
	copyDB, err := readonlySQLite(ctx, filepath.Join(restored, "hiveops.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var payload, hash string
	if err := copyDB.QueryRow(`SELECT payload FROM events WHERE id='event'`).Scan(&payload); err != nil || payload != `{"raw_base64":"cmF3"}` {
		t.Fatal("raw data changed", err)
	}
	if err := copyDB.QueryRow(`SELECT password_hash FROM users WHERE id='owner'`).Scan(&hash); err != nil || hash != "private-password-hash" {
		t.Fatal("account changed", err)
	}
	if err := copyDB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatal("sessions resurrected", err)
	}
	var state string
	if err := copyDB.QueryRow(`SELECT state FROM rcon_commands WHERE id='running'`).Scan(&state); err != nil || state != "unknown" {
		t.Fatal("uncertain command replayable", err)
	}
	if _, err := VerifySQLiteBackup(ctx, bundle); err != nil {
		t.Fatal("restore modified backup", err)
	}
	data, err := os.ReadFile(filepath.Join(restored, "hiveops-restore.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil || cfg["shadow"] != true || cfg["monitoring"] != false || cfg["public_web"] != false || cfg["credential_key_file"] != "" || cfg["log_sources_file"] != "" {
		t.Fatal("unsafe rehearsal template", err)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{bundle, filepath.Join(bundle, "hiveops.db"), filepath.Join(bundle, "manifest.json"), restored, filepath.Join(restored, "hiveops.db")} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm()&0077 != 0 {
				t.Fatal("private output permissions missing", err)
			}
		}
	}
}

func TestBackupRestoreRefusesCorruptionOverwriteMissingSourcesAndCancellation(t *testing.T) {
	_, source := backupFixture(t)
	ctx := context.Background()
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	if _, err := BackupSQLite(ctx, source, bundle); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{source, bundle, root} {
		if _, err := BackupSQLite(ctx, source, target); err == nil {
			t.Fatal("backup overwrote existing path")
		}
		if _, err := RestoreSQLite(ctx, bundle, target); err == nil {
			t.Fatal("restore overwrote existing path")
		}
	}
	if _, err := BackupSQLite(ctx, filepath.Join(root, "missing-source"), filepath.Join(root, "missing-backup")); err == nil {
		t.Fatal("missing source created")
	}
	if _, err := os.Stat(filepath.Join(root, "missing-source")); !os.IsNotExist(err) {
		t.Fatal("backup created source")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := BackupSQLite(cancelled, source, filepath.Join(root, "cancelled")); err == nil {
		t.Fatal("cancelled backup succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "cancelled")); !os.IsNotExist(err) {
		t.Fatal("cancelled bundle remained")
	}
	manifestPath := filepath.Join(bundle, "manifest.json")
	original, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m BackupManifest
	if err := json.Unmarshal(original, &m); err != nil {
		t.Fatal(err)
	}
	m.Rows["events"]++
	bad, _ := json.Marshal(m)
	if err := os.WriteFile(manifestPath, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySQLiteBackup(ctx, bundle); err == nil {
		t.Fatal("changed row counts accepted")
	}
	if _, err := RestoreSQLite(ctx, bundle, filepath.Join(root, "invalid-restore")); err == nil {
		t.Fatal("invalid bundle restored")
	}
	if _, err := os.Stat(filepath.Join(root, "invalid-restore")); !os.IsNotExist(err) {
		t.Fatal("invalid restore created destination")
	}
	if err := os.WriteFile(manifestPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "hiveops.db-wal"), []byte("unexpected"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySQLiteBackup(ctx, bundle); err == nil {
		t.Fatal("sidecar accepted")
	}
	os.Remove(filepath.Join(bundle, "hiveops.db-wal"))
	f, err := os.OpenFile(filepath.Join(bundle, "hiveops.db"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("tampered"))
	f.Close()
	if _, err := VerifySQLiteBackup(ctx, bundle); err == nil || strings.Contains(err.Error(), "private-password-hash") {
		t.Fatal("corruption accepted or reflected")
	}
}

func TestBackupOlderSchemaThenUpgradeRestoredCopy(t *testing.T) {
	s, source := backupFixture(t)
	ctx := context.Background()
	for _, table := range []string{"player_match_presence", "player_sessions", "player_session_live_sources", "player_session_sources", "player_session_progress"} {
		if _, err := s.DB.Exec(`DROP TABLE ` + table); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"plugin_files", "plugin_schema", "site_images", "site_settings", "account_security", "api_keys", "player_tags", "tags", "player_pictures", "message_settings", "message_servers", "offline_messages", "alert_dismissals", "server_alerts", "announcements", "discord_channels", "protection_settings", "protection_servers", "player_notes", "player_addresses", "address_bans", "player_exemptions", "penalty_links", "protection_events", "chat_settings", "chat_servers", "player_ranks", "account_players", "player_reports", "chat_commands", "penalty_deliveries", "player_penalties", "server_moderators"} {
		if _, err := s.DB.Exec(`DROP TABLE ` + table); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(`DELETE FROM schema_migrations WHERE version>=11`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DROP TABLE server_publication`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM schema_migrations WHERE version=10`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	bundle := filepath.Join(root, "schema-nine")
	if _, err := BackupSQLite(ctx, source, bundle); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(root, "restored")
	if _, err := RestoreSQLite(ctx, bundle, restored); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: restored})
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.DB.Close()
	var version int
	if err := upgraded.DB.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != CurrentSchemaVersion {
		t.Fatal("restored upgrade failed", err)
	}
	var count int
	if err := upgraded.DB.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&count); err != nil || count != 1 {
		t.Fatal("upgrade lost source records", err)
	}
	m, err := VerifySQLiteBackup(ctx, bundle)
	if err != nil || m.Schema != 9 {
		t.Fatal("upgrade modified original backup", err)
	}
}

func TestBackupRejectsFutureSchemasAndRestoreAuditFailureCleansNewDirectory(t *testing.T) {
	s, source := backupFixture(t)
	ctx := context.Background()
	root := t.TempDir()
	if _, err := s.DB.Exec(`INSERT INTO schema_migrations VALUES (99,1)`); err != nil {
		t.Fatal(err)
	}
	failed := filepath.Join(root, "future")
	if _, err := BackupSQLite(ctx, source, failed); err == nil {
		t.Fatal("future schema accepted")
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatal("failed backup left completion artifacts")
	}
	if _, err := s.DB.Exec(`DELETE FROM schema_migrations WHERE version=99`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_restore_audit BEFORE INSERT ON audit_log WHEN NEW.action='database.restore' BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(root, "audit-failure")
	if _, err := BackupSQLite(ctx, source, bundle); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "failed-restore")
	if _, err := RestoreSQLite(ctx, bundle, target); err == nil {
		t.Fatal("restore without audit accepted")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("failed restore left a startable copy")
	}
	if _, err := VerifySQLiteBackup(ctx, bundle); err != nil {
		t.Fatal("failed restore modified backup", err)
	}
}
