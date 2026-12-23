package moderation

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (f *fixture) run(t *testing.T) {
	t.Helper()
	f.poll, f.presence = 5*time.Millisecond, 10*time.Millisecond
	f.Follow(func(server string) bool { return server == "a" })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !check(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting until " + what)
		}
	}
}

func (f *fixture) open(t *testing.T, guid string) bool {
	t.Helper()
	open, err := f.store.OpenConnections(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	return open[guid].SessionID != ""
}

func (f *fixture) kicks() (n int) {
	for _, command := range f.peer.commands() {
		if strings.HasPrefix(command, "clientkick") {
			n++
		}
	}
	return n
}

// The real server logged chat, but no joins or quits.
func TestBannedPlayerIsRemovedWithoutALoggedJoin(t *testing.T) {
	f := setup(t, false)
	f.play(t, "a", "  0:00 InitGame", "0:01 say;abc12345;0;Alice;hello")
	f.peer.set(map[int]string{0: "abc12345"})
	f.issue(t, "ban", "abc12345", "a")
	f.settled(t, "abc12345", "confirmed")
	f.run(t)
	eventually(t, "the kicked player's connection is closed", func() bool { return !f.open(t, "abc12345") })
	f.play(t, "a", "0:20 ShutdownGame:", "  0:20 InitGame")
	f.peer.set(map[int]string{3: "abc12345"})
	eventually(t, "the silent player is removed", func() bool { return f.kicks() == 1 })
	if !slices.ContainsFunc(f.peer.commands(), func(v string) bool { return strings.HasPrefix(v, "clientkick 3 ") }) {
		t.Fatal("wrong slot", f.peer.commands())
	}
	var recorded int
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM rcon_commands WHERE action='players'`).Scan(&recorded); err != nil || recorded != 0 {
		t.Fatal("polling left command records", recorded, err)
	}
}

func TestPlayerListIsLeftAloneWhereJoinsAreLogged(t *testing.T) {
	f := setup(t, false)
	f.play(t, "a", "  0:00 InitGame", "0:01 J;abc12345;0;Alice")
	f.peer.set(map[int]string{1: "fff12345"})
	f.run(t)
	time.Sleep(100 * time.Millisecond)
	if f.open(t, "fff12345") || !f.open(t, "abc12345") || len(f.peer.commands()) != 0 {
		t.Fatal("polled although the log records joins", f.peer.commands())
	}
}

func TestListedConnectionsKeepTimeAndIgnoreBots(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	f.play(t, "a", "  0:00 InitGame", "0:10 say;abc12345;0;Alice;hello")
	source := database.SilentSource{ServerID: "a", SourceID: "source-a"}
	now := time.Now().UnixMilli()
	seen := []database.SeenPlayer{{GUID: "fff12345", Name: "Bob", Slot: 1}, {GUID: "0000000000000000", Name: "Bot", Slot: 2}, {GUID: "bot7", Name: "Bot", Slot: 3}}
	if err := f.store.SyncConnections(ctx, source, seen, nil, now-3000); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SyncConnections(ctx, source, seen, nil, now-2000); err != nil {
		t.Fatal(err)
	}
	// The log was silent for a minute, but Bob was there for three seconds.
	f.play(t, "a", "1:10 say;abc12345;0;Alice;hi")
	var count, bob, alice int
	if err := f.store.DB.QueryRow(`SELECT COUNT(*),SUM(CASE WHEN guid='fff12345' THEN duration_seconds ELSE 0 END),SUM(CASE WHEN guid='abc12345' THEN duration_seconds ELSE 0 END) FROM player_sessions`).Scan(&count, &bob, &alice); err != nil {
		t.Fatal(err)
	}
	if count != 2 || bob < 3 || bob > 5 || alice != 60 {
		t.Fatalf("%d connections, %d and %d seconds", count, bob, alice)
	}
	if err := f.store.SyncConnections(ctx, source, seen[:1], []string{"ABC12345"}, now); err != nil {
		t.Fatal(err)
	}
	if f.open(t, "abc12345") || !f.open(t, "fff12345") {
		t.Fatal("absence was not applied")
	}
}
