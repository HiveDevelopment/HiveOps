package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func publicObservation(t *testing.T, s *database.Store, event, server, guid, name string, at int64) string {
	t.Helper()
	cp, err := s.Source(context.Background(), "source-"+server, server)
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position++
	next.Anchor = "fixture"
	body, _ := json.Marshal(map[string]any{"fields": map[string]string{"guid": guid, "name": name}})
	if err := s.AppendEvents(context.Background(), cp, next, []database.Event{{ID: event, ServerID: server, SourceID: cp.SourceID, Position: cp.Position, Kind: "PlayerConnected", Payload: string(body), IngestedAt: at}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.New(s, slog.New(slog.NewTextHandler(io.Discard, nil))).ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	return identity.ID("iw4x", guid)
}

func TestPublicationControlsEveryPublicProjection(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, PublicChat: true, Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, role := range []string{"owner", "admin", "viewer"} {
		if _, err := s.DB.Exec(`INSERT INTO users VALUES (?,?,?, ?,1)`, role, role, "unused", role); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"a", "b"} {
		if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,?,?,'iw4x',1)`, id, "Server "+id, "private-"+id+".internal", 28960+i); err != nil {
			t.Fatal(err)
		}
	}
	id := publicObservation(t, s, "a1", "a", "shared", "Published Name", 1)
	publicObservation(t, s, "b1", "b", "shared", "Hidden Newest", 100)
	hiddenID := publicObservation(t, s, "b2", "b", "hidden", "Hidden Only", 101)
	if _, err := s.DB.Exec(`INSERT INTO community_activity VALUES ('chat','a','chat',?,'Published Name','Hello fixture',1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO community_activity VALUES ('join','a','joined',?,'Published Name','',2)`, id); err != nil {
		t.Fatal(err)
	}
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(actor, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-HiveOps-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		if actor != "" {
			r.Header.Set("Cookie", "hiveops_session="+actor)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	all := `{"published":true,"chat":true,"roster":true,"profiles":true,"join":true}`
	for _, actor := range []string{"", "admin", "viewer"} {
		want := 403
		if actor == "" {
			want = 401
		}
		request(actor, "PUT", "/api/servers/a/publication", all, want)
		request(actor, "GET", "/api/servers/a/publication", "", want)
	}
	request("owner", "PUT", "/api/servers/a/publication", `{"published":true}`, 400)
	request("owner", "PUT", "/api/servers/a/publication", strings.Replace(all, `"chat":true`, `"chat":null`, 1), 400)
	request("owner", "PUT", "/api/servers/a/publication", strings.TrimSuffix(all, "}")+`,"secret":"rejected"}`, 400)
	request("owner", "PUT", "/api/servers/missing/publication", all, 404)
	if body := request("", "GET", "/api/public/servers", "", 200); body != "[]\n" {
		t.Fatal("new servers implicitly public", body)
	}
	request("", "GET", "/api/public/servers/a", "", 404)
	request("", "GET", "/api/public/players/"+id, "", 404)
	request("owner", "PUT", "/api/servers/a/publication", all, 200)
	if body := request("", "GET", "/api/public/servers", "", 200); !strings.Contains(body, "private-a.internal") || strings.Contains(body, "Server b") {
		t.Fatal(body)
	}
	profile := request("", "GET", "/api/public/players/"+id, "", 200)
	if strings.Contains(profile, "Hidden") || !strings.Contains(profile, `"observations":1`) || !strings.Contains(profile, `"last_observed_at":1`) {
		t.Fatal("private facts influenced public profile", profile)
	}
	if body := request("", "GET", "/api/public/players?q=Hidden", "", 200); body != "[]\n" {
		t.Fatal("private name searchable", body)
	}
	request("", "GET", "/api/public/players/"+hiddenID, "", 404)
	if body := request("", "GET", "/api/public/servers/a", "", 200); !strings.Contains(body, "Hello fixture") || !strings.Contains(body, id) {
		t.Fatal("published activity missing", body)
	}
	unauthorized := httptest.NewRequest("PUT", "/api/servers/a/publication", strings.NewReader(all))
	unauthorized.Header.Set("Cookie", "hiveops_session=owner")
	unauthorized.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, unauthorized)
	if recorder.Code != 403 {
		t.Fatal("publication CSRF accepted", recorder.Code)
	}
	limited := `{"published":true,"chat":false,"roster":false,"profiles":false,"join":false}`
	request("owner", "PUT", "/api/servers/a/publication", limited, 200)
	if body := request("", "GET", "/api/public/servers", "", 200); strings.Contains(body, "private-a.internal") || strings.Contains(body, "iw4x://") {
		t.Fatal("join endpoint exposed", body)
	}
	details := request("", "GET", "/api/public/servers/a", "", 200)
	if strings.Contains(details, "Hello fixture") || strings.Contains(details, id) || !strings.Contains(details, `"chat_enabled":false`) || !strings.Contains(details, `"status":"disabled"`) || !strings.Contains(details, "Published Name") {
		t.Fatal("publication options not enforced", details)
	}
	request("", "GET", "/api/public/players/"+id, "", 404)
	request("owner", "PUT", "/api/servers/a/publication", strings.Replace(limited, `"published":true`, `"published":false`, 1), 200)
	request("", "GET", "/api/public/servers/a", "", 404)
	if body := request("owner", "GET", "/api/servers", "", 200); !strings.Contains(body, "Server a") || !strings.Contains(body, "Server b") {
		t.Fatal("private inventory changed", body)
	}
	if body := request("owner", "GET", "/api/players/"+id, "", 200); !strings.Contains(body, "Hidden Newest") {
		t.Fatal("staff data lost", body)
	}
	request("owner", "PUT", "/api/servers/a/publication", all, 200)
	request("owner", "PUT", "/api/servers/b/publication", all, 200)
	if body := request("", "GET", "/api/public/players/"+id, "", 200); !strings.Contains(body, "Hidden Newest") || !strings.Contains(body, `"observations":2`) {
		t.Fatal("explicit republishing failed", body)
	}
	cfg.PublicChat = false
	h = New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if body := request("", "GET", "/api/public/servers/a", "", 200); strings.Contains(body, "Hello fixture") || !strings.Contains(body, `"chat_enabled":false`) {
		t.Fatal("global chat policy bypassed", body)
	}
	if _, err := s.DB.Exec(`UPDATE player_history_progress SET through_sequence=999,cursor_sequence=0`); err != nil {
		t.Fatal(err)
	}
	request("", "GET", "/api/public/players", "", 503)
	request("", "GET", "/api/public/players/"+id, "", 503)
}
