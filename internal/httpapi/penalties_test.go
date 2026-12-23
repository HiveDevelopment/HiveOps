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
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestPenaltyEndpoints(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, role := range []string{"owner", "moderator", "viewer"} {
		if _, err = s.DB.Exec(`INSERT INTO users VALUES (?,?,'unused',?,1)`, role, role, role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.DB.Exec(`INSERT INTO game_servers VALUES ('a','Server a','127.0.0.1',28960,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	cp, err := s.Source(ctx, "source", "a")
	if err != nil {
		t.Fatal(err)
	}
	r := ingestion.Parse([]byte("0:01 J;abc12345;0;Alice"))
	next := cp
	next.Position++
	if err = s.AppendEvents(ctx, cp, next, []database.Event{{ID: "join", ServerID: "a", SourceID: cp.SourceID, Kind: r.Kind, Payload: r.JSON(), IngestedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	player := identity.ID("iw4x", "abc12345")
	if _, err = s.DB.Exec(`INSERT INTO player_observations VALUES ('join',?,'a','iw4x','abc12345','Alice',1,1)`, player); err != nil {
		t.Fatal(err)
	}
	for role, grant := range map[string]database.ServerAccess{"moderator": {ServerID: "a", Moderate: true}, "viewer": {ServerID: "a"}} {
		if err = s.ReplaceServerAccess(ctx, "owner", role, []database.ServerAccess{grant}); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"owner", "moderator", "viewer"} {
		if _, err = s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := rcon.New(ctx, s, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	manager, err := moderation.New(ctx, s, engine, true, log)
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithWorkers(s, cfg, log, Workers{RCON: engine, Moderation: manager})
	call := func(role, method, path string, body any, want int) string {
		t.Helper()
		encoded, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(encoded)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-HiveOps-Request", "1")
		if role != "" {
			r.Header.Set("Cookie", "hiveops_session="+role)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %q: status=%d want=%d body=%s", method, path, role, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	input := func(kind string, change ...func(*database.PenaltyRequest)) database.PenaltyRequest {
		v := database.PenaltyRequest{PlayerID: player, ServerID: "a", Kind: kind, Reason: "Fixture", Confirm: true}
		for _, f := range change {
			f(&v)
		}
		return v
	}
	call("", "GET", "/api/penalties", nil, 401)
	call("", "POST", "/api/penalties", input("kick"), 401)
	call("viewer", "POST", "/api/penalties", input("warn"), 403)
	call("moderator", "POST", "/api/penalties", input("ban"), 403)
	call("owner", "POST", "/api/penalties", input("ban", func(v *database.PenaltyRequest) { v.Confirm = false }), 400)
	call("owner", "POST", "/api/penalties", input("ban", func(v *database.PenaltyRequest) { v.Reason = "two\nlines" }), 400)
	call("owner", "POST", "/api/penalties", input("tempban", func(v *database.PenaltyRequest) { v.DurationMinutes = 30*24*60 + 1 }), 400)
	call("owner", "POST", "/api/penalties", input("kick", func(v *database.PenaltyRequest) { v.ServerID = ""; v.AllServers = true }), 400)
	call("owner", "POST", "/api/penalties", input("ban", func(v *database.PenaltyRequest) { v.PlayerID = strings.Repeat("0", 64) }), 404)
	call("moderator", "POST", "/api/penalties", input("warn"), 201)
	call("owner", "POST", "/api/penalties", input("ban"), 201)
	call("owner", "POST", "/api/penalties", input("ban"), 409)
	var page struct {
		Items  []database.Penalty `json:"items"`
		Total  int                `json:"total"`
		Shadow bool               `json:"shadow_mode"`
	}
	if err = json.Unmarshal([]byte(call("moderator", "GET", "/api/penalties?server_id=a&active=true", nil, 200)), &page); err != nil || page.Total != 1 || !page.Shadow || page.Items[0].Delivery.State != "shadow" || page.Items[0].CanLift {
		t.Fatal(page, err)
	}
	lift := "/api/penalties/" + page.Items[0].ID + "/lift"
	call("moderator", "POST", lift, map[string]string{"reason": "Appeal"}, 403)
	call("owner", "POST", lift, map[string]string{"reason": " "}, 400)
	call("owner", "POST", lift, map[string]string{"reason": "Appeal"}, 204)
	call("owner", "POST", lift, map[string]string{"reason": "Appeal"}, 409)
	call("owner", "GET", "/api/penalties?active=false", nil, 400)
	call("viewer", "GET", "/api/penalties?server_id=b", nil, 403)
	if body := call("viewer", "GET", "/api/penalties", nil, 200); !strings.Contains(body, "Appeal") || strings.Contains(body, `"can_lift":true`) {
		t.Fatal("viewer history", body)
	}
	if body := call("owner", "GET", "/api/audit-log", nil, 200); !strings.Contains(body, "moderation.unban") || !strings.Contains(body, "moderation.warn") {
		t.Fatal("audit", body)
	}
}
