package database

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider after the protection contract and reuses its accounts.
func checkScriptContract(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, admin := User{ID: "penalty-owner", Role: "owner"}, User{ID: "guard-admin", Role: "admin"}
	moderator, viewer := User{ID: "guard-mod", Role: "moderator"}, User{ID: "guard-viewer", Role: "viewer"}
	player := identity.ID("iw4x", "session-player")
	for range 2 {
		must(s.SaveScriptSettings(ctx, owner.ID, `{"action":"record 日本語"}`, []ScriptServer{{ServerID: "first", Enabled: true, Detection: true}}))
	}
	if err := s.SaveScriptSettings(ctx, admin.ID, `{}`, nil); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	payload, servers, err := s.ScriptSettings(ctx)
	if err != nil || payload != `{"action":"record 日本語"}` {
		t.Fatal(payload, err)
	}
	for _, v := range servers {
		if on := v.ServerID == "first"; v.Enabled != on || v.Detection != on || v.Name == "" {
			t.Fatal(v)
		}
	}
	for i, server := range []string{"first", "first", "guard-b"} {
		must(s.AddDetection(ctx, Detection{ServerID: server, PlayerID: player, Name: "Älice", Check: "bone", Verdict: "ban", Value: 0.875, Hits: 40 + i, Location: "head", Evidence: json.RawMessage(`[{"weapon":"ak47_mp"}]`), State: "recorded", CreatedAt: int64(1000 + i)}))
	}
	for _, v := range []struct {
		user   User
		server string
		want   int64
	}{{owner, "", 3}, {owner, "guard-b", 1}, {moderator, "", 2}, {admin, "", 2}, {moderator, "guard-b", 0}, {viewer, "", 0}} {
		page, err := s.Detections(ctx, v.user, v.server, 1, 1)
		if err != nil || int64(page.Total) != v.want || page.HasNext != (v.want > 1) {
			t.Fatal(v, page, err)
		}
	}
	page, err := s.Detections(ctx, moderator, "", 1, 25)
	if err != nil || len(page.Items) != 2 || page.Items[0].Hits != 41 || page.Items[0].Value != 0.875 || page.Items[0].Name != "Älice" || string(page.Items[0].Evidence) != `[{"weapon":"ak47_mp"}]` {
		t.Fatal(page, err)
	}
	// An exemption from the checks follows the same rules as the others.
	must(s.SetExemption(ctx, admin, "first", player, ExemptCheat, true, 1))
	for server, want := range map[string]bool{"first": true, "guard-b": false} {
		if on, err := s.Exempt(ctx, server, player, ExemptCheat); err != nil || on != want {
			t.Fatal(server, on, err)
		}
	}
	if err = s.SetExemption(ctx, moderator, "first", player, ExemptCheat, false, 1); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	must(s.SetExemption(ctx, admin, "first", player, ExemptCheat, false, 1))
	// Script reports stay in the journal but never fill the activity lists.
	_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) SELECT 'script-event','first',MIN(id),900002,'ScriptReport','{}',9000000000000 FROM ingestion_sources`))
	must(err)
	events, err := s.Events(ctx, "first")
	must(err)
	for _, v := range events {
		if v.Kind == "ScriptReport" {
			t.Fatal("script report listed")
		}
	}
}
