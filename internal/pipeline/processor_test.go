package pipeline

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func setup(t *testing.T) (*database.Store, *Processor) {
	t.Helper()
	s, err := database.Open(context.Background(), config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	if _, err := s.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('server','Test','localhost',28960,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	return s, New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
}
func TestAtomicIdentityProjectionAndReplay(t *testing.T) {
	s, p := setup(t)
	ctx := context.Background()
	cp, err := s.Source(ctx, "source", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 100
	next.Anchor = "anchor"
	events := []database.Event{
		{ID: "join", ServerID: "server", SourceID: "source", Position: 0, Kind: "PlayerConnected", Payload: `{"fields":{"guid":"player","name":"First name"}}`, IngestedAt: 1},
		{ID: "kill", ServerID: "server", SourceID: "source", Position: 30, Kind: "PlayerKill", Payload: `{"fields":{"attacker_guid":"player","attacker_name":"Second name","victim_guid":"bot1","victim_name":"Bot"}}`, IngestedAt: 2},
		{ID: "unknown", ServerID: "server", SourceID: "source", Position: 60, Kind: "Unparsed", Payload: `{}`, IngestedAt: 3},
	}
	if err := s.AppendEvents(ctx, cp, next, events); err != nil {
		t.Fatal(err)
	}
	if n, err := p.ProcessBatch(ctx); err != nil || n != 3 {
		t.Fatalf("process %d %v", n, err)
	}
	if n, err := p.ProcessBatch(ctx); err != nil || n != 0 {
		t.Fatalf("replay %d %v", n, err)
	}
	players, err := s.Players(ctx, "%")
	if err != nil || len(players) != 2 {
		t.Fatalf("players %v %v", players, err)
	}
	for _, v := range players {
		if v.GUID == "player" && (v.Name != "Second name" || v.Observations != 2 || v.Classification != "unverified") {
			t.Fatalf("player projection %+v", v)
		}
		if v.GUID == "bot1" && v.Classification != "bot-prefix" {
			t.Fatalf("bot prefix classification %+v", v)
		}
	}
	aliasesFound, err := s.Players(ctx, "%first name%")
	if err != nil || len(aliasesFound) != 1 || aliasesFound[0].GUID != "player" {
		t.Fatalf("historical alias search %+v %v", aliasesFound, err)
	}
	var aliases int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM player_aliases`).Scan(&aliases); err != nil || aliases != 3 {
		t.Fatalf("alias count %d %v", aliases, err)
	}
	summary, err := s.PipelineSummary(ctx)
	if err != nil || summary.Processed != 3 || summary.Players != 2 || summary.Pending != 0 {
		t.Fatalf("summary %+v %v", summary, err)
	}
	activity, err := s.Activity(ctx, 0)
	if err != nil || len(activity) != 3 || activity[0].ID != "unknown" || activity[2].ID != "join" {
		t.Fatalf("durable order %v %v", activity, err)
	}
}
func TestFailedProjectionRetainsWorkAndRollsBackAllChanges(t *testing.T) {
	s, p := setup(t)
	ctx := context.Background()
	cp, _ := s.Source(ctx, "source", "server")
	next := cp
	next.Position = 100
	next.Anchor = "anchor"
	events := []database.Event{{ID: "valid", ServerID: "server", SourceID: "source", Kind: "PlayerConnected", Payload: `{"fields":{"guid":"player","name":"Name"}}`, IngestedAt: 1}, {ID: "corrupt", ServerID: "server", SourceID: "source", Position: 50, Kind: "Unparsed", Payload: `not JSON`, IngestedAt: 2}}
	if err := s.AppendEvents(ctx, cp, next, events); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ProcessBatch(ctx); err == nil {
		t.Fatal("corrupt durable record silently acknowledged")
	}
	summary, err := s.PipelineSummary(ctx)
	if err != nil || summary.Pending != 2 || summary.Processed != 0 || summary.Players != 0 {
		t.Fatalf("transaction did not roll back %+v %v", summary, err)
	}
	players, err := s.Players(ctx, "%")
	if err != nil || len(players) != 0 {
		t.Fatal("partial identity changes persisted")
	}
}
