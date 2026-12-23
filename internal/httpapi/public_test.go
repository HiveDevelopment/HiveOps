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
	"github.com/HiveSoftware/HiveOps/internal/monitor"
)

func TestPublicViewsAreIndependentOfStaffData(t *testing.T) {
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, Shadow: true}
	store, err := database.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.DB.Close()
	id := ""
	if _, err = store.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`, "server", "Public server", "private.internal", 28960, "iw4x", 1); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(`INSERT INTO server_publication VALUES ('server',1,1,1,1,1)`); err != nil {
		t.Fatal(err)
	}
	id = publicObservation(t, store, "observation", "server", "private-guid", "Fixture <script>", 1)
	if _, err = store.DB.Exec(`INSERT INTO player_aliases(player_id,name,first_observed_at,last_observed_at) VALUES (?,?,?,?)`, id, "private-old-alias", 1, 1); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := New(store, cfg, log)
	request := func(path string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("public API caching unexpectedly enabled")
		}
		return w.Body.String()
	}
	serverBody := request("/api/public/servers", 200)
	for _, secret := range []string{"\"address\"", "\"port\"", "credential"} {
		if strings.Contains(serverBody, secret) {
			t.Fatal("server projection leaked", secret)
		}
	}
	if !strings.Contains(serverBody, "iw4x://private.internal:28960") {
		t.Fatal("verified join protocol missing")
	}
	body := request("/api/public/players", 200)
	for _, secret := range []string{"private-guid", "guid", "classification", "private-old-alias"} {
		if strings.Contains(body, secret) {
			t.Fatal("profile projection leaked", secret)
		}
	}
	var players []database.PublicPlayer
	if err = json.Unmarshal([]byte(body), &players); err != nil || len(players) != 1 {
		t.Fatal(body, err)
	}
	request("/api/public/players/"+id, 200)
	for _, query := range []string{"private-guid", "private-old-alias", "%25", "%27%20OR%201=1"} {
		if body = request("/api/public/players?q="+query, 200); strings.TrimSpace(body) != "[]" {
			t.Fatal("search crossed public boundary", body)
		}
	}
	request("/api/public/players/invalid", 404)
	for _, route := range []string{"/api/servers", "/api/players", "/api/rcon", "/api/audit-log", "/api/activity", "/api/log-sources", "/api/diagnostics"} {
		request(route, 401)
	}
	cfg.PublicWeb = false
	handler = New(store, cfg, log)
	request("/api/public/servers", 404)
	request("/api/public/players/"+id, 404)
}

func TestPublicCachedStateDoesNotFabricatePopulation(t *testing.T) {
	now := time.Now()
	state := monitor.State{Status: "online", CheckedAt: now.Unix(), Info: map[string]string{"clients": "12", "sv_maxclients": "18", "mapname": "mp_rust"}}
	view := publicServerState("s", "Server", "iw4x", state, now)
	if view.Status != "online" || view.Clients == nil || *view.Clients != 12 {
		t.Fatal(view)
	}
	state.CheckedAt = now.Add(-2 * time.Minute).Unix()
	view = publicServerState("s", "Server", "iw4x", state, now)
	if view.Status != "stale" || view.Clients != nil || view.Map != "" {
		t.Fatal("stale data presented as current", view)
	}
	state.CheckedAt = now.Unix()
	state.Info["clients"] = "999999"
	view = publicServerState("s", "Server", "iw4x", state, now)
	if view.Clients != nil {
		t.Fatal("invalid population accepted")
	}
	state.Status = "unreachable"
	view = publicServerState("s", "Server", "iw4x", state, now)
	if view.Clients != nil {
		t.Fatal("failed query exposed population")
	}
}
