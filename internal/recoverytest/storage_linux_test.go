package recoverytest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"golang.org/x/sys/unix"
)

// Cancel deterministically after the restore has copied its first bytes. Before
// target creation, verification runs normally. No production fault hooks exist.
type cancelAfterCopy struct {
	context.Context
	path   string
	cancel context.CancelFunc
	once   sync.Once
	bytes  atomic.Int64
}

func (c *cancelAfterCopy) Err() error {
	if info, err := os.Stat(c.path); err == nil && info.Size() > 0 {
		c.once.Do(func() { c.bytes.Store(info.Size()); c.cancel() })
	}
	return c.Context.Err()
}

func TestSQLiteStorageFailures(t *testing.T) {
	if os.Getenv("HIVEOPS_STORAGE_FAILURE_TEST") != "1" {
		t.Skip("opt-in isolated Linux tmpfs exhaustion/cancellation drill")
	}
	var fs unix.Statfs_t
	if err := unix.Statfs("/failure", &fs); err != nil || fs.Type != unix.TMPFS_MAGIC {
		t.Fatal("requires a dedicated /failure tmpfs; refusing to fill another filesystem")
	}
	capacity := uint64(fs.Bsize) * fs.Blocks
	if capacity < 512<<10 || capacity > 2<<20 {
		t.Fatal("requires a bounded 512 KiB–2 MiB tmpfs")
	}
	entries, err := os.ReadDir("/failure")
	if err != nil || len(entries) != 0 {
		t.Fatal("requires a fresh empty failure mount; refusing to share existing storage")
	}
	failureRoot, err := os.MkdirTemp("/failure", "hiveops-storage-")
	if err != nil {
		t.Fatal("cannot reserve isolated failure fixture")
	}
	defer os.RemoveAll(failureRoot) // Only the directory just created on this tmpfs.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sourceDir := t.TempDir()
	source, err := database.Open(ctx, config.Config{Provider: "sqlite", DataDir: sourceDir, Shadow: true})
	if err != nil {
		t.Fatal("cannot create storage-failure source fixture")
	}
	defer source.DB.Close()
	if err := writeFrame(ctx, source, 1, false); err != nil {
		t.Fatal("cannot seed storage-failure source")
	}
	tx, err := source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal("cannot prepare journal fixture")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO ingestion_sources VALUES ('fixture-source','frame-000001',64,'fixture')`); err != nil {
		t.Fatal("cannot seed source checkpoint")
	}
	payload := `{"raw_base64":"` + strings.Repeat("A", 64<<10) + `"}`
	for index := 0; index < 64; index++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?, 'frame-000001', 'fixture-source', ?, 'Unparsed', ?, ?)`, fmt.Sprintf("storage-event-%03d", index), index, payload, index); err != nil {
			t.Fatal("cannot seed bounded raw journal fixture")
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal("cannot commit source fixture")
	}
	before := fingerprint(t, ctx, source)
	bundle := filepath.Join(t.TempDir(), "known-good")
	manifest, err := database.BackupSQLite(ctx, sourceDir, bundle)
	if err != nil || manifest.Bytes <= int64(capacity)*2 {
		t.Fatal("source must have a verified snapshot larger than failure filesystem")
	}
	assertSource := func() {
		t.Helper()
		current := fingerprint(t, ctx, source)
		for table, proof := range before {
			if current[table] != proof {
				t.Fatal("failed operation changed original source", table)
			}
		}
		verified, err := database.VerifySQLiteBackup(ctx, bundle)
		if err != nil || verified.SHA256 != manifest.SHA256 {
			t.Fatal("failed operation changed known-good backup")
		}
	}
	assertAbsent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("failed operation left a destination/completion artifact")
		}
	}
	// Prove that this mount actually reports ENOSPC, with a hard write bound.
	probe := filepath.Join(failureRoot, "capacity-probe")
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("cannot create capacity probe")
	}
	buffer := make([]byte, 32<<10)
	var writeErr error
	for total := uint64(0); total <= capacity*2; total += uint64(len(buffer)) {
		if _, writeErr = f.Write(buffer); writeErr != nil {
			break
		}
	}
	f.Close()
	if !errors.Is(writeErr, unix.ENOSPC) {
		t.Fatal("bounded fixture did not report actual ENOSPC")
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal("cannot release capacity probe")
	}
	failedBackup := filepath.Join(failureRoot, "full-backup")
	if _, err := database.BackupSQLite(ctx, sourceDir, failedBackup); err == nil {
		t.Fatal("backup unexpectedly fit on exhausted-capacity fixture")
	}
	assertAbsent(failedBackup)
	if _, err := database.VerifySQLiteBackup(ctx, failedBackup); err == nil {
		t.Fatal("incomplete failed backup verified")
	}
	assertSource()
	failedRestore := filepath.Join(failureRoot, "full-restore")
	if _, err := database.RestoreSQLite(ctx, bundle, failedRestore); err == nil {
		t.Fatal("restore unexpectedly fit on bounded failure filesystem")
	}
	assertAbsent(failedRestore)
	assertSource()
	// The wrapper supplies a real executable as well as this test binary. Never
	// forward inherited installation configuration/secrets into maintenance modes.
	if executable := os.Getenv("HIVEOPS_STORAGE_TEST_BINARY"); executable != "" {
		for _, operation := range []struct {
			name string
			args []string
		}{{"cli-full-backup", []string{"--backup-sqlite"}}, {"cli-full-restore", []string{"--restore-sqlite", bundle, "--restore-dir"}}} {
			destination := filepath.Join(failureRoot, operation.name)
			cmd := exec.CommandContext(ctx, executable, append(operation.args, destination)...)
			for _, value := range os.Environ() {
				if !strings.HasPrefix(strings.ToUpper(value), "HIVEOPS_") {
					cmd.Env = append(cmd.Env, value)
				}
			}
			cmd.Env = append(cmd.Env, "HIVEOPS_DATA_DIR="+sourceDir)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || strings.Contains(string(output), "backup created and verified") || strings.Contains(string(output), "restore validated in new directory") {
				t.Fatal("maintenance CLI did not report storage failure safely")
			}
			assertAbsent(destination)
			assertSource()
		}
		t.Log("PASS real maintenance CLI: backup/restore ENOSPC return exit 1 without success or completion artifacts")
	}
	// Exercise cancellation after copying began, rather than only pre-cancellation.
	cancelledRestore := filepath.Join(t.TempDir(), "cancelled-copy")
	copyCtx, cancelCopy := context.WithCancel(ctx)
	defer cancelCopy()
	interrupted := &cancelAfterCopy{Context: copyCtx, path: filepath.Join(cancelledRestore, "hiveops.db"), cancel: cancelCopy}
	if _, err := database.RestoreSQLite(interrupted, bundle, cancelledRestore); err == nil || interrupted.bytes.Load() == 0 || interrupted.bytes.Load() >= manifest.Bytes {
		t.Fatal("did not cancel an actually partial restore copy")
	}
	assertAbsent(cancelledRestore)
	assertSource()
	// A cleaned cancellation path can be reused. Retry on sufficient capacity;
	// the deliberately small tmpfs still cannot hold this database.
	if _, err := database.BackupSQLite(ctx, sourceDir, cancelledRestore); err != nil {
		t.Fatal("retry backup after cancellation failed")
	}
	retry := filepath.Join(t.TempDir(), "retry-restore")
	if _, err := database.RestoreSQLite(ctx, cancelledRestore, retry); err != nil {
		t.Fatal("restore retry after storage failure failed")
	}
	var rehearsal struct {
		Shadow     bool `json:"shadow"`
		Monitoring bool `json:"monitoring"`
		PublicWeb  bool `json:"public_web"`
		PublicChat bool `json:"public_chat"`
	}
	settings, err := os.ReadFile(filepath.Join(retry, "hiveops-restore.json"))
	if err != nil || json.Unmarshal(settings, &rehearsal) != nil || !rehearsal.Shadow || rehearsal.Monitoring || rehearsal.PublicWeb || rehearsal.PublicChat {
		t.Fatal("successful retry did not preserve disabled shadow rehearsal settings")
	}
	assertSource()
	if err := writeFrame(ctx, source, 2, false); err != nil {
		t.Fatal("original source is not writable after storage failures")
	}
	t.Log("PASS SQLite: actual bounded tmpfs ENOSPC, failed backup/restore cleanup, mid-copy cancellation, unchanged source/bundle, successful retry; shadow defaults unchanged")
}
