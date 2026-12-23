package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/protection"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestProtectionEndpointsEnforceAccess(t *testing.T) {
	ctx, now := context.Background(), time.Now().UnixMilli()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, Shadow: true, SessionTTL: time.Hour}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	player := identity.ID("iw4x", "abc12345")
	for i, id := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, 28960+i)
		if _, err = s.Source(ctx, "source-"+id, id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?,?,?,0,'PlayerConnected','{}',1)`, "event-"+id, id, "source-"+id)
		exec(`INSERT INTO player_observations VALUES (?,?,?,'iw4x','abc12345',?,1,?)`, "event-"+id, player, id, "Alice on "+id, i)
	}
	for _, role := range []string{"owner", "admin", "moderator", "viewer"} {
		exec(`INSERT INTO users VALUES (?,?,'unused',?,1)`, role, role, role)
		if role != "owner" {
			if err = s.ReplaceServerAccess(ctx, "owner", role, []database.ServerAccess{{ServerID: "a", Moderate: role != "viewer"}}); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
	}
	for id, address := range map[string]string{"a": "203.0.113.5", "b": "198.51.100.9"} {
		if err = s.RecordAddresses(ctx, id, map[string]netip.Addr{player: netip.MustParseAddr(address)}, now); err != nil {
			t.Fatal(err)
		}
		if _, err = s.AddProtectionEvent(ctx, database.ProtectionEvent{ServerID: id, PlayerID: player, Name: "Alice on " + id, Rule: "name", State: "shadow", CreatedAt: now}); err != nil {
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
	guard, err := protection.New(ctx, s, true, log)
	if err != nil {
		t.Fatal(err)
	}
	guard.Attach(engine, manager, protection.Options{})
	commands, err := chat.New(ctx, s, true, log)
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithWorkers(s, cfg, log, Workers{RCON: engine, Moderation: manager, Chat: commands, Protection: guard})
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
	type m = map[string]any
	base := "/api/players/" + player
	for _, path := range []string{base + "/notes", base + "/connections", "/api/address-bans", "/api/exemptions", "/api/protection/events", "/api/protection/settings", "/api/penalty-reasons"} {
		call("", "GET", path, nil, 401)
		call("viewer", "GET", path, nil, 403)
	}
	// Addresses are for admins, and only from their own servers.
	call("moderator", "GET", base+"/connections", nil, 403)
	if body := call("admin", "GET", base+"/connections", nil, 200); !strings.Contains(body, "203.0.113.5") || strings.Contains(body, "198.51.100.9") {
		t.Fatal(body)
	}
	if body := call("owner", "GET", base+"/connections", nil, 200); !strings.Contains(body, "198.51.100.9") || !strings.Contains(body, `"recording":false`) {
		t.Fatal(body)
	}
	if body := call("moderator", "GET", "/api/protection/events", nil, 200); !strings.Contains(body, "Alice on a") || strings.Contains(body, "Alice on b") {
		t.Fatal(body)
	}
	call("moderator", "GET", "/api/protection/events?server_id=b", nil, 403)
	// Notes.
	call("moderator", "POST", base+"/notes", m{"server_id": "a", "note": "Watch"}, 204)
	call("moderator", "POST", base+"/notes", m{"server_id": "b", "note": "Watch"}, 403)
	call("moderator", "POST", base+"/notes", m{"note": "Watch"}, 400)
	var notes []database.PlayerNote
	if err = json.Unmarshal([]byte(call("moderator", "GET", base+"/notes", nil, 200)), &notes); err != nil || len(notes) != 1 {
		t.Fatal(notes, err)
	}
	call("viewer", "DELETE", "/api/notes/"+notes[0].ID, nil, 403)
	call("moderator", "DELETE", "/api/notes/"+notes[0].ID, nil, 204)
	call("moderator", "DELETE", "/api/notes/"+notes[0].ID, nil, 404)
	// Range bans and exemptions need an explicit scope.
	call("admin", "POST", "/api/address-bans", m{"network": "192.0.2.0/24", "reason": "x"}, 400)
	call("admin", "POST", "/api/address-bans", m{"all_servers": true, "network": "192.0.2.0/24", "reason": "x"}, 403)
	call("admin", "POST", "/api/address-bans", m{"server_id": "a", "network": "nonsense", "reason": "x"}, 400)
	call("moderator", "POST", "/api/address-bans", m{"server_id": "a", "network": "192.0.2.0/24", "reason": "x"}, 403)
	call("admin", "POST", "/api/address-bans", m{"server_id": "a", "network": "192.0.2.0/24", "reason": "x"}, 204)
	call("admin", "POST", "/api/address-bans", m{"server_id": "a", "network": "192.0.2.0/24", "reason": "x"}, 409)
	var bans []database.AddressBan
	if err = json.Unmarshal([]byte(call("admin", "GET", "/api/address-bans", nil, 200)), &bans); err != nil || len(bans) != 1 {
		t.Fatal(bans, err)
	}
	call("admin", "POST", "/api/address-bans/"+bans[0].ID+"/lift", nil, 204)
	call("admin", "PUT", base+"/exemptions", m{"server_id": "a", "kind": "vpn", "exempt": true}, 204)
	call("admin", "PUT", base+"/exemptions", m{"server_id": "a", "kind": "other", "exempt": true}, 400)
	call("admin", "PUT", base+"/exemptions", m{"all_servers": true, "kind": "vpn", "exempt": true}, 403)
	// Settings belong to owners and start off.
	call("admin", "GET", "/api/protection/settings", nil, 403)
	call("admin", "PUT", "/api/protection/settings", m{}, 403)
	var overview protection.Overview
	if err = json.Unmarshal([]byte(call("owner", "GET", "/api/protection/settings", nil, 200)), &overview); err != nil || overview.Settings.Addresses.Record || overview.Settings.VPN != "off" || len(overview.Settings.Servers) != 2 {
		t.Fatal(overview, err)
	}
	overview.Settings.VPN = "list"
	call("owner", "PUT", "/api/protection/settings", overview.Settings, 400)
	overview.Settings.VPN, overview.Settings.Addresses.Record = "off", true
	call("owner", "PUT", "/api/protection/settings", overview.Settings, 204)
	// Website penalties use the presets too.
	call("moderator", "POST", "/api/penalties", database.PenaltyRequest{PlayerID: player, ServerID: "a", Kind: "warn", Reason: "afk", Confirm: true}, 201)
	if body := call("moderator", "GET", "/api/penalties", nil, 200); !strings.Contains(body, "Away from keyboard") {
		t.Fatal(body)
	}
	if body := call("owner", "GET", "/api/audit-log", nil, 200); strings.Contains(body, "192.0.2.") || strings.Contains(body, "203.0.113") {
		t.Fatal("address in the audit log", body)
	}
}
