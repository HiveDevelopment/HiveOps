package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestSessionEndpointsScopePagesMatchesAndRevocation(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, role := range []string{"owner", "viewer"} {
		if _, err = s.DB.Exec(`INSERT INTO users VALUES (?,?,?, ?,1)`, role, role, "unused", role); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"a", "b"} {
		if _, err = s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,?,?,'iw4x',1)`, id, "Server "+id, "localhost", 28960+i); err != nil {
			t.Fatal(err)
		}
		cp, err := s.Source(ctx, "source-"+id, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec(`INSERT INTO log_streams VALUES (?,?,?,'fixture',1)`, id, id, cp.SourceID); err != nil {
			t.Fatal(err)
		}
		next := cp
		events := []database.Event{}
		for j, line := range []string{`0:00 InitGame: \mapname\mp_rust`, "0:10 J;shared;0;Name " + id, "0:20 JT;shared;0;allies;Name " + id, "0:30 Q;shared;0;Name " + id, "0:40 J;shared;0;Latest " + id} {
			r := ingestion.Parse([]byte(line))
			events = append(events, database.Event{ID: fmt.Sprintf("%s-%d", id, j), ServerID: id, SourceID: cp.SourceID, Position: int64(j), Kind: r.Kind, Payload: r.JSON(), IngestedAt: time.Now().UnixMilli() + int64(j)})
			next.Position++
		}
		if err = s.AppendEvents(ctx, cp, next, events); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "a"}}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"owner", "viewer"} {
		s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role+"-session"), role, time.Now().Add(time.Hour).Unix())
	}
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(role, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if role != "" {
			r.Header.Set("Cookie", "hiveops_session="+role+"-session")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status=%d want=%d body=%s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	request("", "/api/player-sessions", 401)
	request("viewer", "/api/player-sessions", 503)
	for {
		n, err := s.ProjectPlayerSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	var page database.SessionPage
	w := request("viewer", "/api/player-sessions?page_size=1", 200)
	if strings.Contains(w.Body.String(), "Name b") || strings.Contains(w.Body.String(), "Latest b") || strings.Contains(w.Body.String(), "Server b") {
		t.Fatal("hidden server session leaked")
	}
	if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Total != 2 || len(page.Items) != 1 || !page.HasNext || len(page.Servers) != 1 || page.Servers[0].Seconds == nil || *page.Servers[0].Seconds != 20 {
		t.Fatal("page/total/playtime", page, err)
	}
	if page.Items[0].State != "unconfirmed" || page.Items[0].CurrentMatchID != "" {
		t.Fatal("no collector must not claim current connection", page.Items[0])
	}
	request("viewer", "/api/player-sessions?page_size=1&page=2", 200)
	request("viewer", "/api/player-sessions?page=999", 200)
	request("viewer", "/api/player-sessions?server_id=b", 403)
	request("viewer", "/api/player-sessions?open=false", 400)
	request("viewer", "/api/player-sessions?page=1&page=2", 400)
	request("viewer", "/api/player-sessions?player_id="+identity.ID("iw4x", "hidden-only"), 404)
	request("viewer", "/api/player-sessions/a-1/matches", 200)
	request("viewer", "/api/player-sessions/b-1/matches", 404)
	owner := request("owner", "/api/player-sessions?player_id="+identity.ID("iw4x", "shared"), 200)
	if !strings.Contains(owner.Body.String(), "Server b") {
		t.Fatal("owner union missing")
	}
	if err = s.ReplaceServerAccess(ctx, "owner", "viewer", nil); err != nil {
		t.Fatal(err)
	}
	request("viewer", "/api/player-sessions", 401)
	s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken("viewer-session"), "viewer", time.Now().Add(time.Hour).Unix())
	if body := request("viewer", "/api/player-sessions", 200).Body.String(); strings.Contains(body, "Server a") || strings.Contains(body, "Name a") {
		t.Fatal("revoked history leaked")
	}
	request("viewer", "/api/player-sessions/a-1/matches", 404)
}
