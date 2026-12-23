package recoverytest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

const initialFrames = 32

// Two related records deliberately have an uncommitted gap between them. A
// valid backup must contain a complete prefix of transactions across tables.
func writeFrame(ctx context.Context, store *database.Store, sequence int64, pause bool) error {
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := fmt.Sprintf("frame-%06d", sequence)
	if _, err := tx.ExecContext(ctx, store.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`), id, fmt.Sprintf("Txn café 日本語 %06d", sequence), "127.0.0.1", 10000+sequence, "iw4x", sequence); err != nil {
		return err
	}
	if pause {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Millisecond):
		}
	}
	if _, err := tx.ExecContext(ctx, store.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), id, "fixture", "fixture.concurrent", id, sequence); err != nil {
		return err
	}
	return tx.Commit()
}

func assertFrames(t *testing.T, ctx context.Context, store *database.Store) int64 {
	t.Helper()
	rows, err := store.DB.QueryContext(ctx, `SELECT s.id,s.name,s.port,s.created_at,a.id,a.target_id,a.action,a.created_at FROM game_servers s LEFT JOIN audit_log a ON a.id=s.id ORDER BY s.created_at,s.id`)
	if err != nil {
		t.Fatal("cannot read restored transaction pairs")
	}
	var count int64
	for rows.Next() {
		count++
		var id, name string
		var port, sequence int64
		var auditID, target, action sql.NullString
		var auditSequence sql.NullInt64
		if err := rows.Scan(&id, &name, &port, &sequence, &auditID, &target, &action, &auditSequence); err != nil {
			rows.Close()
			t.Fatal("cannot scan restored transaction pairs")
		}
		if sequence != count || id != fmt.Sprintf("frame-%06d", count) || name != fmt.Sprintf("Txn café 日本語 %06d", count) || port != 10000+count || !auditID.Valid || auditID.String != id || target.String != id || action.String != "fixture.concurrent" || !auditSequence.Valid || auditSequence.Int64 != count {
			rows.Close()
			t.Fatal("backup contains a partial, missing, reordered or changed transaction")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal("transaction pair read failed")
	}
	var auditCount int64
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action='fixture.concurrent'`).Scan(&auditCount); err != nil || auditCount != count {
		t.Fatal("backup contains orphan transaction audit records")
	}
	if count < initialFrames {
		t.Fatal("backup lost the initial committed prefix")
	}
	return count
}

func concurrentDrill(t *testing.T, provider string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var d *disposableDB
	settings := config.Config{Provider: provider, Shadow: true, Monitoring: false, PublicWeb: false}
	if provider == "sqlite" {
		settings.DataDir = t.TempDir()
	} else {
		d = newDisposable(t, ctx, provider)
		settings.DSN = d.dsn("hiveops_source")
	}
	source, err := database.Open(ctx, settings)
	if err != nil {
		t.Fatal("cannot initialize disposable concurrent-write source")
	}
	defer source.DB.Close()
	for sequence := int64(1); sequence <= initialFrames; sequence++ {
		if err := writeFrame(ctx, source, sequence, false); err != nil {
			t.Fatal("cannot seed transaction prefix")
		}
	}
	// Bounded, immutable journal padding makes this a multi-page snapshot. It
	// contains no real log data and fits all providers' TEXT column limits.
	payload := `{"raw_base64":"` + strings.Repeat("A", 16<<10) + `"}`
	padding, err := source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal("cannot prepare journal padding")
	}
	defer padding.Rollback()
	if _, err := padding.ExecContext(ctx, source.Bind(`INSERT INTO ingestion_sources(id,server_id,position,anchor) VALUES (?,?,?,?)`), "fixture-source", "frame-000001", 256, "fixture"); err != nil {
		t.Fatal("cannot seed journal source")
	}
	for index := 0; index < 256; index++ {
		if _, err := padding.ExecContext(ctx, source.Bind(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?,?,?,?,?,?,?)`), fmt.Sprintf("padding-%03d", index), "frame-000001", "fixture-source", index, "Unparsed", payload, index); err != nil {
			t.Fatal("cannot seed bounded journal padding")
		}
	}
	if err := padding.Commit(); err != nil {
		t.Fatal("cannot commit journal padding")
	}
	staticBefore := fingerprint(t, ctx, source)
	writerCtx, stopWriter := context.WithCancel(ctx)
	var committed atomic.Int64
	committed.Store(initialFrames)
	done := make(chan error, 1)
	go func() {
		for sequence := int64(initialFrames + 1); sequence <= 4096; sequence++ {
			if err := writeFrame(writerCtx, source, sequence, true); err != nil {
				done <- err
				return
			}
			committed.Store(sequence)
			select {
			case <-writerCtx.Done():
				done <- nil
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
		<-writerCtx.Done()
		done <- nil
	}()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopWriter()
		writerErr := <-done
		stopped = true
		if writerErr != nil && !errors.Is(writerErr, context.Canceled) {
			t.Error("bounded fixture writer failed")
		}
	}
	defer stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for committed.Load() < initialFrames+2 {
		select {
		case <-deadline.C:
			t.Fatal("fixture writer did not start")
		case <-time.After(time.Millisecond):
		}
	}
	before := committed.Load()
	var bundle string
	if provider == "sqlite" {
		bundle = filepath.Join(t.TempDir(), "live-backup")
		if _, err := database.BackupSQLite(ctx, settings.DataDir, bundle); err != nil {
			t.Fatal("SQLite backup with concurrent fixture writer failed")
		}
	} else {
		d.nativeDump()
	}
	after := committed.Load()
	stop()
	if t.Failed() {
		return
	}
	if after <= before {
		t.Fatal("no commits observed during backup command window")
	}
	sourceCount := assertFrames(t, ctx, source)
	// A deliberate post-snapshot commit must stay in the original only.
	if err := writeFrame(ctx, source, sourceCount+1, false); err != nil {
		t.Fatal("source did not remain writable after snapshot")
	}
	var restored *database.Store
	if provider == "sqlite" {
		destination := filepath.Join(t.TempDir(), "restored")
		if _, err := database.RestoreSQLite(ctx, bundle, destination); err != nil {
			t.Fatal("concurrent SQLite snapshot restoration failed")
		}
		restored, err = database.Open(ctx, config.Config{Provider: "sqlite", DataDir: destination, Shadow: true})
		if err != nil {
			t.Fatal("cannot open restored SQLite fixture")
		}
		defer restored.DB.Close()
	} else {
		restored = rawConnection(t, ctx, d, "hiveops_restored")
		var tables int
		query := `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()`
		if provider == "postgresql" {
			query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='public'`
		}
		if err := restored.DB.QueryRowContext(ctx, query).Scan(&tables); err != nil || tables != 0 {
			t.Fatal("concurrent restore target is not new and empty")
		}
		d.nativeRestore()
	}
	snapshotCount := assertFrames(t, ctx, restored)
	if snapshotCount < before || snapshotCount > sourceCount {
		t.Fatal("restored snapshot is outside the observed committed prefix")
	}
	var events int
	if err := restored.DB.QueryRowContext(ctx, restored.Bind(`SELECT COUNT(*) FROM events WHERE payload=?`), payload).Scan(&events); err != nil || events != 256 {
		t.Fatal("snapshot changed immutable journal payloads")
	}
	if assertFrames(t, ctx, source) != sourceCount+1 {
		t.Fatal("restore altered the original committed transactions")
	}
	staticSource := fingerprint(t, ctx, source)
	staticRestored := fingerprint(t, ctx, restored)
	for table, proof := range staticBefore {
		if table != "game_servers" && table != "audit_log" && (staticSource[table] != proof || staticRestored[table] != proof) {
			t.Fatal("backup/restore changed immutable fixture table", table)
		}
	}
	if provider == "sqlite" {
		if _, err := database.VerifySQLiteBackup(ctx, bundle); err != nil {
			t.Fatal("restore changed the original backup bundle")
		}
	}
	versionQuery := "SELECT VERSION()"
	if provider == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	if err := source.DB.QueryRowContext(ctx, versionQuery).Scan(&version); err != nil {
		t.Fatal("cannot record concurrent backup provider version")
	}
	t.Logf("PASS %s %s: commits during backup window=%d, restored complete transactions=%d, original transactions=%d; fixture only, shadow unchanged", provider, version, after-before, snapshotCount, sourceCount+1)
}

func TestSQLiteConcurrentBackup(t *testing.T) { concurrentDrill(t, "sqlite") }

func TestExternalConcurrentBackup(t *testing.T) {
	selection := os.Getenv("HIVEOPS_CONCURRENT_BACKUP_TEST")
	if selection == "" {
		t.Skip("opt-in Docker-owned concurrent backup drill; no external DSNs accepted")
	}
	if selection != "all" && selection != "postgresql" && selection != "mysql" && selection != "mariadb" {
		t.Fatal("select all/postgresql/mysql/mariadb")
	}
	for _, provider := range []string{"postgresql", "mysql", "mariadb"} {
		if selection == "all" || selection == provider {
			t.Run(provider, func(t *testing.T) { concurrentDrill(t, provider) })
		}
	}
}
