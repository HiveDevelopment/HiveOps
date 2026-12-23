package monitor

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func TestMonitorShutdownAndSnapshots(t *testing.T) {
	s, err := database.Open(context.Background(), config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	m := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor failed to shut down")
	}
	m.states["example"] = State{Status: "online"}
	snapshot := m.Snapshot()
	snapshot["example"] = State{Status: "changed"}
	if m.Snapshot()["example"].Status != "online" {
		t.Fatal("snapshot map aliases mutable monitor state")
	}
}

func TestMaxClientsNeedsARecentAnswer(t *testing.T) {
	m := New(nil, nil)
	now := time.Now().Unix()
	info := map[string]string{"sv_maxclients": "18"}
	m.states["fresh"] = State{Status: "online", CheckedAt: now, Info: info}
	m.states["old"] = State{Status: "online", CheckedAt: now - 600, Info: info}
	m.states["odd"] = State{Status: "online", CheckedAt: now, Info: map[string]string{"sv_maxclients": "many"}}
	if m.MaxClients("fresh") != 18 || m.MaxClients("old") != 0 || m.MaxClients("odd") != 0 || m.MaxClients("missing") != 0 {
		t.Fatal("slot count")
	}
}
