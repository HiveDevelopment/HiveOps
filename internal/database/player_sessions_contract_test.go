package database

import (
	"context"
	"fmt"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

func checkSessionContract(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	cp, err := s.Source(ctx, "generation-2", "first")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	rows := []Event{}
	for i, body := range []struct{ kind, payload string }{
		{"MatchStarted", `{"game_seconds":0,"fields":{"map":"mp_rust"}}`},
		{"PlayerConnected", `{"game_seconds":10,"fields":{"guid":"session-player","slot":"0","name":"Session café 日本語"}}`},
		{"PlayerTeamChanged", `{"game_seconds":15,"fields":{"guid":"session-player","slot":"0","name":"Session café 日本語","team":"allies"}}`},
		{"PlayerDisconnected", `{"game_seconds":30,"fields":{"guid":"session-player","slot":"0","name":"Session café 日本語"}}`},
	} {
		rows = append(rows, Event{ID: fmt.Sprintf("session-contract-%d", i), ServerID: "first", SourceID: cp.SourceID, Position: next.Position, Kind: body.kind, Payload: body.payload, IngestedAt: int64(10 + i)})
		next.Position++
	}
	if err := s.AppendEvents(ctx, cp, next, rows); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := s.ProjectPlayerSessions(ctx)
		if err != nil {
			t.Fatal("session projection contract", err)
		}
		if n == 0 {
			break
		}
	}
	player := identity.ID("iw4x", "session-player")
	page, err := s.PlayerSessions(ctx, "scoped-staff", "first", player, false, 1, 1, 100)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].DurationSeconds != 20 || page.Items[0].Name != "Session café 日本語" || len(page.Servers) != 1 || page.Servers[0].Seconds == nil || *page.Servers[0].Seconds != 20 {
		t.Fatal("session query contract", page, err)
	}
	matches, limited, err := s.SessionMatches(ctx, "scoped-staff", page.Items[0].ID)
	if err != nil || limited || len(matches) != 1 || matches[0].DurationSeconds != 20 || matches[0].Team != "allies" {
		t.Fatal("match presence contract", matches, err)
	}
	page, err = s.PlayerSessions(ctx, "scoped-staff", "first", player, false, 2, 1, 100)
	if err != nil || page.Total != 1 || len(page.Items) != 0 {
		t.Fatal("empty session page", page, err)
	}
	if n, err := s.ProjectPlayerSessions(ctx); err != nil || n != 0 {
		t.Fatal("session projection replay", n, err)
	}
	// A player known only from the server's player list.
	source := SilentSource{"first", cp.SourceID}
	if _, err := s.SilentSources(ctx); err != nil {
		t.Fatal("silent sources", err)
	}
	seen := []SeenPlayer{{GUID: "listed-player", Name: "Listed café", Slot: 5}}
	for _, now := range []int64{4000, 5000} {
		if err := s.SyncConnections(ctx, source, seen, nil, now); err != nil {
			t.Fatal("player list contract", err)
		}
	}
	cp, err = s.Source(ctx, "generation-2", "first")
	if err != nil {
		t.Fatal(err)
	}
	next = cp
	next.Position++
	if err := s.AppendEvents(ctx, cp, next, []Event{{ID: "session-contract-listed", ServerID: "first", SourceID: cp.SourceID, Position: cp.Position, Kind: "Unparsed", Payload: `{"game_seconds":90}`, IngestedAt: 7000}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProjectPlayerSessions(ctx); err != nil {
		t.Fatal("listed session projection", err)
	}
	if err := s.SyncConnections(ctx, source, nil, []string{"LISTED-PLAYER"}, 8000); err != nil {
		t.Fatal("absence contract", err)
	}
	page, err = s.PlayerSessions(ctx, "scoped-staff", "first", identity.ID("iw4x", "listed-player"), false, 1, 5, 8000)
	if err != nil || page.Total != 1 || page.Items[0].DurationSeconds != 3 || page.Items[0].EndReason != "left" || page.Items[0].Name != "Listed café" {
		t.Fatal("listed session contract", page, err)
	}
}
