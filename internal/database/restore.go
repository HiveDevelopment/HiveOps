package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

type RestoreReport struct {
	Format          int    `json:"format"`
	Schema          int    `json:"schema"`
	SourceSHA256    string `json:"source_sha256"`
	RestoredAt      int64  `json:"restored_at"`
	SessionsRevoked int64  `json:"sessions_revoked"`
	QueuedCancelled int64  `json:"queued_cancelled"`
	RunningUnknown  int64  `json:"running_unknown"`
}

// RestoreSQLite never opens the configured live installation. It creates only
// a new directory, validates the copied bytes, then invalidates operational
// sessions/commands on that new copy without migrating source records.
func RestoreSQLite(ctx context.Context, bundle, destination string) (RestoreReport, error) {
	var report RestoreReport
	m, err := VerifySQLiteBackup(ctx, bundle)
	if err != nil {
		return report, err
	}
	if err := security.CreatePrivateDirectory(destination); err != nil {
		return report, errors.New("restore destination must be new and its parent must exist")
	}
	complete := false
	path := filepath.Join(destination, "hiveops.db")
	defer func() {
		if !complete {
			for _, name := range []string{"restore-report.json", "hiveops-restore.json", "hiveops.db-journal", "hiveops.db-wal", "hiveops.db-shm", "hiveops.db"} {
				os.Remove(filepath.Join(destination, name))
			}
			os.Remove(destination)
		}
	}()
	source, err := os.Open(filepath.Join(bundle, "hiveops.db"))
	if err != nil {
		return report, errors.New("cannot read backup snapshot")
	}
	defer source.Close()
	target, err := security.CreatePrivateFile(path)
	if err != nil {
		return report, errors.New("cannot reserve restore file")
	}
	h := sha256.New()
	n, copyErr := io.CopyBuffer(io.MultiWriter(target, h), contextReader{ctx, io.LimitReader(source, m.Bytes+1)}, make([]byte, 128*1024))
	syncErr := target.Sync()
	closeErr := target.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || n != m.Bytes || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return report, errors.New("restore copy failed or backup changed during copying")
	}
	version, counts, err := snapshotSummary(ctx, path)
	if err != nil || version != m.Schema || !reflect.DeepEqual(counts, m.Rows) {
		return report, errors.New("restored copy validation failed")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return report, errors.New("invalid restore path")
	}
	uriPath := filepath.ToSlash(abs)
	if filepath.VolumeName(abs) != "" {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	q := u.Query()
	q.Set("mode", "rw")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return report, errors.New("cannot prepare restored database")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode=DELETE`); err != nil {
		return report, errors.New("cannot prepare restored journal mode")
	}
	report, err = (&Store{DB: db, Provider: "sqlite"}).ReconcileRestoredCopy(ctx, m.Schema, m.SHA256)
	if err != nil {
		return report, err
	}
	if err := db.Close(); err != nil {
		return report, errors.New("cannot close restored database")
	}
	if _, _, err := snapshotSummary(ctx, path); err != nil {
		return report, err
	}
	// No sources, key, monitoring or public output are enabled in this template.
	settings := map[string]any{"data_dir": ".", "listen": "127.0.0.1:8080", "database_provider": "sqlite", "shadow": true, "monitoring": false, "public_web": false, "public_chat": false, "log_sources_file": "", "credential_key_file": ""}
	if err := writePrivateJSON(filepath.Join(destination, "hiveops-restore.json"), settings); err != nil {
		return report, err
	}
	if err := writePrivateJSON(filepath.Join(destination, "restore-report.json"), report); err != nil {
		return report, err
	}
	complete = true
	return report, nil
}

// ReconcileRestoredCopy is an internal maintenance transaction, not an HTTP or
// general restore endpoint. Call only on a validated, separately restored copy.
func (s *Store) ReconcileRestoredCopy(ctx context.Context, schema int, sourceSHA256 string) (RestoreReport, error) {
	var report RestoreReport
	if schema < 1 || schema > CurrentSchemaVersion || len(sourceSHA256) != 64 {
		return report, errors.New("invalid restore validation metadata")
	}
	switch s.Provider {
	case "sqlite", "postgresql", "mysql", "mariadb":
	default:
		return report, errors.New("unsupported restore provider")
	}
	var actual int
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&actual); err != nil || actual != schema {
		return report, errors.New("restore schema changed before reconciliation")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return report, errors.New("cannot prepare restore safety transaction")
	}
	defer tx.Rollback()
	report = RestoreReport{Format: 1, Schema: schema, SourceSHA256: sourceSHA256, RestoredAt: time.Now().Unix()}
	result, err := tx.ExecContext(ctx, `DELETE FROM sessions`)
	if err != nil {
		return report, errors.New("cannot revoke restored sessions")
	}
	report.SessionsRevoked, err = result.RowsAffected()
	if err != nil {
		return report, errors.New("cannot confirm session revocation")
	}
	if schema >= 4 {
		result, err = tx.ExecContext(ctx, s.Bind(`UPDATE rcon_commands SET state='cancelled',detail='Restored backup: queued work cancelled; never replayed',finished_at=? WHERE state='queued'`), time.Now().UnixMilli())
		if err != nil {
			return report, errors.New("cannot cancel restored queued commands")
		}
		report.QueuedCancelled, err = result.RowsAffected()
		if err != nil {
			return report, errors.New("cannot confirm queued-command cancellation")
		}
		result, err = tx.ExecContext(ctx, s.Bind(`UPDATE rcon_commands SET state='unknown',detail='Restored backup: prior dispatch uncertain; never replayed',finished_at=? WHERE state='running'`), time.Now().UnixMilli())
		if err != nil {
			return report, errors.New("cannot reconcile restored running commands")
		}
		report.RunningUnknown, err = result.RowsAffected()
		if err != nil {
			return report, errors.New("cannot confirm uncertain-command reconciliation")
		}
	}
	if schema >= 11 {
		if _, err := tx.ExecContext(ctx, `UPDATE player_sessions SET ended_at=last_observed_at,end_reason='restore' WHERE end_reason=''`); err != nil {
			return report, errors.New("cannot invalidate restored connection presence")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE player_session_sources SET clock_seconds=-1,match_active=0`); err != nil {
			return report, errors.New("cannot invalidate restored match presence")
		}
	}
	if schema >= 12 {
		if _, err := tx.ExecContext(ctx, `UPDATE penalty_deliveries SET state='uncertain',detail='Restored backup: outcome unknown and never replayed' WHERE state='pending'`); err != nil {
			return report, errors.New("cannot reconcile restored penalty deliveries")
		}
	}
	if schema >= 13 {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_commands SET state='uncertain',detail='Restored backup: outcome unknown and never replayed' WHERE state='running'`); err != nil {
			return report, errors.New("cannot reconcile restored chat commands")
		}
	}
	if schema >= 14 {
		if _, err := tx.ExecContext(ctx, `UPDATE protection_events SET state='uncertain' WHERE state='pending'`); err != nil {
			return report, errors.New("cannot reconcile restored protection records")
		}
	}
	if schema >= 15 {
		// A restored copy must not post to the original's Discord channels, and its
		// open alerts describe servers it has not looked at yet.
		if _, err := tx.ExecContext(ctx, `DELETE FROM discord_channels`); err != nil {
			return report, errors.New("cannot disconnect restored Discord channels")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE server_alerts SET resolved_at=created_at WHERE resolved_at=0`); err != nil {
			return report, errors.New("cannot reconcile restored alerts")
		}
	}
	if schema >= 16 {
		// Keys are signed-in access just like the sessions removed above.
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_keys`); err != nil {
			return report, errors.New("cannot revoke restored API keys")
		}
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), "local-console", "database.restore", s.Provider, time.Now().Unix()); err != nil {
		return report, errors.New("cannot audit restore")
	}
	if err := tx.Commit(); err != nil {
		return report, errors.New("cannot commit restore safety changes")
	}
	return report, nil
}
