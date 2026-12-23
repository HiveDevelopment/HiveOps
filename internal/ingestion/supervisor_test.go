package ingestion

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

// The statistics file must reach the journal before the same server's game log,
// or a kill that both contain is counted twice.
func TestStatisticsFileIsReadBeforeTheGameLog(t *testing.T) {
	for i := 0; i < 10; i++ {
		s, dir := testStore(t), t.TempDir()
		log, stats := filepath.Join(dir, "games.log"), filepath.Join(dir, "stats.log")
		for path, text := range map[string]string{log: "0:01 K;a;1;axis;A;b;2;allies;B;ak47_mp;40;MOD_HEAD_SHOT;head\n", stats: "0:01 HIVEOPS;S;1;M;tok;mp_rust;dm\n"} {
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		runSupervisor(t, []config.LogSource{{ServerID: "server", Path: log}, {ServerID: "server", Path: stats, Stats: true}}, s, func() bool {
			kinds := ""
			rows, err := s.DB.Query(`SELECT e.kind FROM event_outbox o JOIN events e ON e.id=o.event_id ORDER BY o.sequence`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var kind string
				if err := rows.Scan(&kind); err != nil {
					t.Fatal(err)
				}
				kinds += kind + " "
			}
			if kinds != "" && kinds != "ScriptReport " && kinds != "ScriptReport PlayerKill " {
				t.Fatal("wrong order: ", kinds)
			}
			return kinds == "ScriptReport PlayerKill "
		})
	}
}

func TestMissingStatisticsFileDoesNotStopTheGameLog(t *testing.T) {
	s, dir := testStore(t), t.TempDir()
	log := filepath.Join(dir, "games.log")
	if err := os.WriteFile(log, []byte("0:00 InitGame\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runSupervisor(t, []config.LogSource{{ServerID: "server", Path: filepath.Join(dir, "missing.log"), Stats: true}, {ServerID: "server", Path: log}}, s, func() bool {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	})
}

func runSupervisor(t *testing.T, sources []config.LogSource, s *database.Store, done func() bool) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		NewSupervisor(s, sources, slog.New(slog.NewTextHandler(io.Discard, nil))).Run(ctx)
	}()
	defer func() {
		stop()
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Error("log readers did not stop")
		}
	}()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("log lines did not arrive")
		}
	}
}
