package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestPlayerProfilesRespectServerNamesAliasesAndFilters(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, role := range []string{"owner", "viewer"} {
		if _, err := s.DB.Exec(`INSERT INTO users VALUES (?,?,?, ?,1)`, role, role, "unused", role); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"a", "b"} {
		if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,?,?,'iw4x',1)`, id, "Server "+id, "localhost", 28960+i); err != nil {
			t.Fatal(err)
		}
	}
	for i, v := range []struct{ id, server, guid, name string }{{"a1", "a", "shared", "Visible %_! Alias"}, {"a2", "a", "shared", "Visible Current"}, {"b1", "b", "shared", "Hidden Newest"}, {"b2", "b", "hidden-only", "Hidden Identity"}} {
		cp, err := s.Source(ctx, "source-"+v.server, v.server)
		if err != nil {
			t.Fatal(err)
		}
		next := cp
		next.Position++
		next.Anchor = "anchor"
		body, _ := json.Marshal(map[string]any{"fields": map[string]string{"guid": v.guid, "name": v.name}})
		if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: v.id, ServerID: v.server, SourceID: cp.SourceID, Position: cp.Position, Kind: "PlayerConnected", Payload: string(body), IngestedAt: int64(i + 1)}}); err != nil {
			t.Fatal(err)
		}
	}
	p := pipeline.New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := p.ProcessBatch(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "a"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken("viewer-token"), "viewer", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Cookie", "hiveops_session=viewer-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s want %d got %d: %s", path, want, w.Code, w.Body.String())
		}
		return w
	}
	w := request("/api/players", 200)
	if strings.Contains(w.Body.String(), "Hidden") || !strings.Contains(w.Body.String(), "Visible Current") {
		t.Fatal("cross-server current name leaked", w.Body.String())
	}
	var list []database.ScopedPlayer
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].Observations != 2 || list[0].ServerCount != 1 {
		t.Fatal("scoped list", list, err)
	}
	if w := request("/api/players?q="+url.QueryEscape("%_!"), 200); !strings.Contains(w.Body.String(), "Visible Current") {
		t.Fatal("literal alias search failed")
	}
	if w := request("/api/players?q=Hidden", 200); w.Body.String() != "[]\n" {
		t.Fatal("hidden alias matched")
	}
	id := identity.ID("iw4x", "shared")
	w = request("/api/players/"+id+"?server_id=a", 200)
	if strings.Contains(w.Body.String(), "Hidden") || strings.Contains(w.Body.String(), "Server b") {
		t.Fatal("private profile leaked", w.Body.String())
	}
	request("/api/players?server_id=b", 403)
	request("/api/players/"+id+"?server_id=b", 403)
	request("/api/players/"+identity.ID("iw4x", "hidden-only"), 404)
	request("/api/players/invalid", 404)
	if w := request("/api/overview", 200); !strings.Contains(w.Body.String(), `"players":1`) {
		t.Fatal("scoped total", w.Body.String())
	}
	if _, err := s.DB.Exec(`UPDATE player_history_progress SET through_sequence=100,cursor_sequence=0`); err != nil {
		t.Fatal(err)
	}
	if w := request("/api/players", 503); w.Header().Get("Retry-After") != "5" {
		t.Fatal("pending history missing retry guidance")
	}
	request("/api/players/"+id, 503)
	if w := request("/api/overview", 200); !strings.Contains(w.Body.String(), `"players":null`) {
		t.Fatal("partial history total published")
	}
	if _, err := s.DB.Exec(`UPDATE player_history_progress SET cursor_sequence=100`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", nil); err != nil {
		t.Fatal(err)
	}
	request("/api/players/"+id, 401)
}
