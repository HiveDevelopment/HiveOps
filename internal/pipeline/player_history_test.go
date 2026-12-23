package pipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

func TestScopedPlayerHistoryBackfillResumeAndIsolation(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir()}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.DB.Close() }()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := New(s, log)
	for _, role := range []string{"owner", "viewer"} {
		if _, err := s.DB.Exec(`INSERT INTO users VALUES (?,?,?, ?,1)`, role, role, "unused", role); err != nil {
			t.Fatal(err)
		}
	}
	for i, server := range []string{"a", "b"} {
		if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,?,?,'iw4x',1)`, server, "Server "+server, "localhost", 28960+i); err != nil {
			t.Fatal(err)
		}
	}
	appendEvent := func(id, server, guid, name string, at int64) {
		t.Helper()
		cp, err := s.Source(ctx, "source-"+server, server)
		if err != nil {
			t.Fatal(err)
		}
		next := cp
		next.Position++
		next.Anchor = "anchor"
		kind := "PlayerConnected"
		if guid == "" {
			kind = "Unparsed"
		}
		body, _ := json.Marshal(map[string]any{"fields": map[string]string{"guid": guid, "name": name}, "raw_base64": "cmF3IHNvdXJjZQ=="})
		if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: id, ServerID: server, SourceID: cp.SourceID, Position: cp.Position, Kind: kind, Payload: string(body), IngestedAt: at}}); err != nil {
			t.Fatal(err)
		}
	}
	appendEvent("a1", "a", "shared", "Visible Old", 10)
	appendEvent("a2", "a", "shared", "Visible_Name%_!", 20)
	appendEvent("b1", "b", "shared", "SECRET_B_ALIAS", 30)
	appendEvent("b2", "b", "hidden", "HIDDEN_ONLY", 40)
	appendEvent("a3", "a", "shared", "Older collected record", 5)
	appendEvent("a4", "a", "shared", "Visible Tied", 20)
	for i := 0; i < 260; i++ {
		appendEvent(fmt.Sprint("noise", i), "b", "", "", int64(i+100))
	}
	for {
		n, err := p.ProcessBatch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "a"}}); err != nil {
		t.Fatal(err)
	}
	initial, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: ""}, 1, 100)
	if err != nil || len(initial.Items) != 1 || initial.Items[0].Name != "Visible Tied" {
		t.Fatal("hidden newer name or tie ordering", initial, err)
	}
	var originalPayload string
	if err := s.DB.QueryRow(`SELECT payload FROM events WHERE id='a1'`).Scan(&originalPayload); err != nil {
		t.Fatal(err)
	}
	// Emulate schema 8 with already processed history and global aliases retained.
	for _, query := range []string{`DROP TABLE server_publication`, `DROP TABLE player_observations`, `DROP TABLE player_history_progress`, `DELETE FROM schema_migrations WHERE version>=9`} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	s.DB.Close()
	s, err = database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	p = New(s, log)
	if _, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: ""}, 1, 100); !errors.Is(err, database.ErrPlayerHistoryPending) {
		t.Fatal("partial history exposed", err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_history BEFORE INSERT ON player_observations BEGIN SELECT RAISE(ABORT,'fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.BackfillPlayerHistory(ctx); err == nil {
		t.Fatal("failed insertion accepted")
	}
	var cursor int64
	if err := s.DB.QueryRow(`SELECT cursor_sequence FROM player_history_progress`).Scan(&cursor); err != nil || cursor != 0 {
		t.Fatal("failed batch advanced cursor", cursor, err)
	}
	if _, err := s.DB.Exec(`DROP TRIGGER reject_history`); err != nil {
		t.Fatal(err)
	}
	if n, done, err := s.BackfillPlayerHistory(ctx); err != nil || n != 128 || done {
		t.Fatal("unbounded/incorrect backfill", n, done, err)
	}
	if err := s.DB.QueryRow(`SELECT cursor_sequence FROM player_history_progress`).Scan(&cursor); err != nil {
		t.Fatal(err)
	}
	s.DB.Close()
	s, err = database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	p = New(s, log)
	var resumed int64
	s.DB.QueryRow(`SELECT cursor_sequence FROM player_history_progress`).Scan(&resumed)
	if resumed != cursor {
		t.Fatal("restart lost backfill progress")
	}
	// Live processing can continue while legacy history is still being attributed.
	appendEvent("live", "a", "shared", "Visible Current", 50)
	if n, err := p.ProcessBatch(ctx); err != nil || n != 1 {
		t.Fatal("live projection blocked", n, err)
	}
	before, err := s.PipelineSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, done, err := s.BackfillPlayerHistory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	after, err := s.PipelineSummary(ctx)
	if err != nil || after != before {
		t.Fatal("backfill changed global counters", before, after, err)
	}
	for i := 0; i < 2; i++ {
		if n, done, err := s.BackfillPlayerHistory(ctx); err != nil || n != 0 || !done {
			t.Fatal("backfill replay", n, done, err)
		}
	}
	players, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: ""}, 1, 100)
	if err != nil || len(players.Items) != 1 || players.Items[0].Name != "Visible Current" || players.Items[0].Observations != 5 || players.Items[0].ServerCount != 1 {
		t.Fatal("scoped summary", players, err)
	}
	if found, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: "SECRET_B"}, 1, 100); err != nil || len(found.Items) != 0 {
		t.Fatal("hidden alias matched", found, err)
	}
	if found, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: "Visible Old"}, 1, 100); err != nil || len(found.Items) != 1 || found.Items[0].Name != "Visible Current" {
		t.Fatal("visible alias search/current name", found, err)
	}
	id := identity.ID("iw4x", "shared")
	profile, err := s.ScopedPlayerProfile(ctx, "viewer", "", id)
	if err != nil || len(profile.Aliases) != 5 || len(profile.Servers) != 1 || profile.Player.FirstObservedAt != 5 || profile.Player.LastObservedAt != 50 {
		t.Fatal("scoped profile", profile, err)
	}
	for _, alias := range profile.Aliases {
		if alias.Name == "SECRET_B_ALIAS" {
			t.Fatal("hidden alias in profile")
		}
	}
	owner, err := s.ScopedPlayerProfile(ctx, "owner", "", id)
	if err != nil || owner.Player.Observations != 6 || len(owner.Servers) != 2 {
		t.Fatal("owner union", owner, err)
	}
	filtered, err := s.ScopedPlayerProfile(ctx, "owner", "b", id)
	if err != nil || filtered.Player.Name != "SECRET_B_ALIAS" || filtered.Player.Observations != 1 {
		t.Fatal("per-server name", filtered, err)
	}
	if _, err := s.ScopedPlayerProfile(ctx, "viewer", "", identity.ID("iw4x", "hidden")); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("guessed hidden identity exposed", err)
	}
	var payload string
	if err := s.DB.QueryRow(`SELECT payload FROM events WHERE id='a1'`).Scan(&payload); err != nil || payload != originalPayload {
		t.Fatal("raw event damaged")
	}
	for i := 0; i < 101; i++ {
		appendEvent(fmt.Sprint("alias", i), "a", "shared", fmt.Sprint("Alias ", i), int64(2000+i))
	}
	if n, err := p.ProcessBatch(ctx); err != nil || n != 101 {
		t.Fatal("alias projection", n, err)
	}
	limited, err := s.ScopedPlayerProfile(ctx, "viewer", "", id)
	if err != nil || len(limited.Aliases) != 100 || !limited.AliasesLimited || limited.Player.Name != "Alias 100" {
		t.Fatal("alias bound/current name", limited, err)
	}
	if found, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: "Visible Old"}, 1, 100); err != nil || len(found.Items) != 1 {
		t.Fatal("older alias became unsearchable after display cap", err)
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScopedPlayerProfile(ctx, "viewer", "", id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("revoked profile remained visible", err)
	}
}

func TestHistoricalPreparationFailureDoesNotStopLiveProcessing(t *testing.T) {
	s, p := setup(t)
	ctx := context.Background()
	cp, err := s.Source(ctx, "source", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 2
	next.Anchor = "anchor"
	if err := s.AppendEvents(ctx, cp, next, []database.Event{
		{ID: "legacy-corrupt", ServerID: "server", SourceID: cp.SourceID, Position: 0, Kind: "PlayerConnected", Payload: "invalid retained payload", IngestedAt: 1},
		{ID: "live-valid", ServerID: "server", SourceID: cp.SourceID, Position: 1, Kind: "PlayerConnected", Payload: `{"fields":{"guid":"live-player","name":"Live Player"}}`, IngestedAt: 2},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE event_outbox SET processed=1 WHERE event_id='legacy-corrupt'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE player_history_progress SET through_sequence=1,cursor_sequence=0`); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); p.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("processor workers did not stop")
		}
	})
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var count int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM player_observations WHERE event_id='live-valid'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 && p.Health().PlayerHistoryError != "" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("history failure blocked live processing")
		case <-tick.C:
		}
	}
	if p.Health().Error != "" {
		t.Fatal("independent history failure marked live processor failed")
	}
	if ready, err := s.PlayerHistoryReady(ctx); err != nil || ready {
		t.Fatal("corrupt history was published as complete", err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not join both workers")
	}
}
