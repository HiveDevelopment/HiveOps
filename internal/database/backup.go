package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

const CurrentSchemaVersion = 24
const maxBackupBytes int64 = 1 << 40

type BackupManifest struct {
	Format    int              `json:"format"`
	Provider  string           `json:"provider"`
	Schema    int              `json:"schema"`
	CreatedAt int64            `json:"created_at"`
	Bytes     int64            `json:"bytes"`
	SHA256    string           `json:"sha256"`
	Rows      map[string]int64 `json:"rows"`
}

var backupTables = [][]string{nil,
	{"schema_migrations", "users", "sessions", "game_servers", "audit_log"},
	{"ingestion_sources", "events"},
	{"event_outbox", "log_streams", "players", "player_aliases", "pipeline_counters"},
	{"rcon_settings", "rcon_commands"},
	{"server_population", "community_activity"},
	{"roster_subscriptions", "current_matches", "match_counts"},
	{"population_maps"}, {"server_access"}, {"player_observations", "player_history_progress"}, {"server_publication"},
	{"player_sessions", "player_session_sources", "player_session_live_sources", "player_match_presence", "player_session_progress"},
	{"server_moderators", "player_penalties", "penalty_deliveries"},
	{"chat_settings", "chat_servers", "player_ranks", "account_players", "player_reports", "chat_commands"},
	{"protection_settings", "protection_servers", "player_notes", "player_addresses", "address_bans", "player_exemptions", "penalty_links", "protection_events"},
	{"message_settings", "message_servers", "offline_messages", "server_alerts", "alert_dismissals", "announcements", "discord_channels"},
	{"site_settings", "account_security", "api_keys", "tags", "player_tags", "player_pictures"},
	{"script_settings", "script_servers", "cheat_detections"},
	{"plugin_settings", "plugin_servers"},
	{"stats_streams", "stat_sources", "player_stats", "player_weapon_stats", "player_hit_stats", "player_killstreak_stats", "player_match_stats", "player_map_stats", "stat_progress"},
	{"imported_players", "imported_servers", "imported_chat"},
	{"imported_stat_servers", "imported_player_stats"},
	{"site_images"},
	{}, // a preview version kept plugin tables here; see skipMigration
	{"plugin_files", "plugin_schema"},
}

func readonlySQLite(ctx context.Context, path string, immutable bool) (*sql.DB, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxBackupBytes {
		return nil, errors.New("SQLite source must be an existing regular file")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.New("invalid SQLite path")
	}
	uriPath := filepath.ToSlash(abs)
	if filepath.VolumeName(abs) != "" {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	if immutable {
		q.Set("immutable", "1")
		q.Add("_pragma", "query_only(1)")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, errors.New("cannot open SQLite source")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, errors.New("cannot read SQLite source")
	}
	return db, nil
}

func snapshotSummary(ctx context.Context, path string) (int, map[string]int64, error) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return 0, nil, errors.New("backup must be a standalone SQLite snapshot without sidecars")
		}
	}
	db, err := readonlySQLite(ctx, path, true)
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return 0, nil, errors.New("SQLite integrity check failed")
	}
	n := 0
	valid := true
	for rows.Next() {
		var message string
		if err := rows.Scan(&message); err != nil || message != "ok" {
			valid = false
			break
		}
		n++
	}
	err = rows.Err()
	rows.Close()
	if err != nil || !valid || n != 1 {
		return 0, nil, errors.New("SQLite integrity check failed")
	}
	rows, err = db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return 0, nil, errors.New("SQLite foreign-key check failed")
	}
	violation := rows.Next()
	err = rows.Err()
	rows.Close()
	if violation || err != nil {
		return 0, nil, errors.New("SQLite foreign-key check failed")
	}
	var version, count, min int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0),COUNT(*),COALESCE(MIN(version),0) FROM schema_migrations`).Scan(&version, &count, &min); err != nil || min != 1 || version < 1 || version > CurrentSchemaVersion || count != version {
		return 0, nil, errors.New("unsupported or incomplete HiveOps schema")
	}
	counts := make(map[string]int64)
	for v := 1; v <= version; v++ {
		for _, table := range backupTables[v] {
			var exists int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name=?`, table).Scan(&exists); err != nil || exists != 1 {
				return 0, nil, errors.New("required HiveOps table missing")
			}
			var value int64
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&value); err != nil {
				return 0, nil, errors.New("cannot count snapshot records")
			}
			counts[table] = value
		}
	}
	return version, counts, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func digestFile(ctx context.Context, path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", errors.New("cannot read snapshot")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxBackupBytes {
		return 0, "", errors.New("invalid snapshot size or type")
	}
	h := sha256.New()
	n, err := io.CopyBuffer(h, contextReader{ctx, io.LimitReader(f, maxBackupBytes+1)}, make([]byte, 128*1024))
	if err != nil || n != info.Size() {
		return 0, "", errors.New("snapshot hashing failed or file changed")
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func writePrivateJSON(path string, value any) error {
	f, err := security.CreatePrivateFile(path)
	if err != nil {
		return errors.New("cannot reserve private metadata file")
	}
	writeErr := json.NewEncoder(f).Encode(value)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("cannot persist private metadata")
	}
	return nil
}

// BackupSQLite uses a read-only connection, never normal startup/migrations.
// VACUUM INTO captures committed WAL state into a self-contained private file.
func BackupSQLite(ctx context.Context, dataDir, destination string) (BackupManifest, error) {
	var result BackupManifest
	db, err := readonlySQLite(ctx, filepath.Join(dataDir, "hiveops.db"), false)
	if err != nil {
		return result, err
	}
	defer db.Close()
	if err := security.CreatePrivateDirectory(destination); err != nil {
		return result, errors.New("backup destination must be new and its parent must exist")
	}
	path := filepath.Join(destination, "hiveops.db")
	complete := false
	defer func() {
		if !complete {
			for _, name := range []string{"manifest.json", "hiveops.db-journal", "hiveops.db-wal", "hiveops.db-shm", "hiveops.db"} {
				os.Remove(filepath.Join(destination, name))
			}
			os.Remove(destination)
		}
	}()
	f, err := security.CreatePrivateFile(path)
	if err != nil {
		return result, errors.New("cannot reserve private snapshot file")
	}
	if err := f.Close(); err != nil {
		return result, errors.New("cannot close snapshot reservation")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return result, errors.New("invalid backup destination")
	}
	_, snapshotErr := db.ExecContext(ctx, `VACUUM INTO ?`, abs)
	sourceCloseErr := db.Close()
	if snapshotErr != nil || sourceCloseErr != nil {
		return result, errors.New("SQLite snapshot failed; no completed backup created")
	}
	f, err = os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return result, errors.New("cannot sync snapshot")
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil || closeErr != nil {
		return result, errors.New("cannot sync snapshot")
	}
	version, counts, err := snapshotSummary(ctx, path)
	if err != nil {
		return result, err
	}
	size, hash, err := digestFile(ctx, path)
	if err != nil {
		return result, err
	}
	result = BackupManifest{Format: 1, Provider: "sqlite", Schema: version, CreatedAt: time.Now().Unix(), Bytes: size, SHA256: hash, Rows: counts}
	if err := writePrivateJSON(filepath.Join(destination, "manifest.json"), result); err != nil {
		return result, err
	}
	complete = true
	return result, nil
}

func VerifySQLiteBackup(ctx context.Context, bundle string) (BackupManifest, error) {
	var m BackupManifest
	info, err := os.Lstat(filepath.Join(bundle, "manifest.json"))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		return m, errors.New("missing or invalid backup manifest")
	}
	f, err := os.Open(filepath.Join(bundle, "manifest.json"))
	if err != nil {
		return m, errors.New("cannot open backup manifest")
	}
	d := json.NewDecoder(io.LimitReader(f, 65537))
	d.DisallowUnknownFields()
	err = d.Decode(&m)
	trailing := d.Decode(&struct{}{})
	f.Close()
	if err != nil || trailing != io.EOF || m.Format != 1 || m.Provider != "sqlite" || m.Schema < 1 || m.Schema > CurrentSchemaVersion || m.Bytes < 1 || m.Bytes > maxBackupBytes || len(m.SHA256) != 64 || m.CreatedAt <= 0 {
		return m, errors.New("invalid or unsupported backup manifest")
	}
	path := filepath.Join(bundle, "hiveops.db")
	version, counts, err := snapshotSummary(ctx, path)
	if err != nil {
		return m, err
	}
	size, hash, err := digestFile(ctx, path)
	if err != nil {
		return m, err
	}
	if size != m.Bytes || hash != m.SHA256 || version != m.Schema || !reflect.DeepEqual(counts, m.Rows) {
		return m, errors.New("backup checksum, schema or row counts do not match")
	}
	return m, nil
}

// RecoveryTables returns our static versioned table inventory, never input SQL.
func RecoveryTables(schema int) ([]string, error) {
	if schema < 1 || schema > CurrentSchemaVersion || schema >= len(backupTables) {
		return nil, errors.New("unsupported recovery schema")
	}
	var tables []string
	for version := 1; version <= schema; version++ {
		tables = append(tables, backupTables[version]...)
	}
	return tables, nil
}
