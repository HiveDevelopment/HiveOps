package httpapi

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestSiteSearchFollowsPublicationRoleAndServerAccess(t *testing.T) {
	f := newSiteFixture(t, nil)
	player := identity.ID("iw4x", "abc12345")
	for i, id := range []string{"a", "b"} {
		f.exec(`INSERT INTO community_activity(id,server_id,kind,player_id,name,message,observed_at) VALUES (?,?,'chat',?,?,?,1)`, "event-"+id, id, player, "Alice on "+id, "Alice wrote on "+id)
		f.exec(`INSERT INTO player_penalties(id,server_id,player_id,guid,name,kind,reason,automatic,actor_id,actor_name,created_at,expires_at,lifted_at,lifted_by,lifted_name,lift_reason) VALUES (?,?,?,'abc12345',?,'warn',?,0,'x','x',?,0,0,'','','')`, "penalty-"+id, id, player, "Alice on "+id, "Penalty on "+id, i+1)
		if _, err := f.store.AddReport(t.Context(), database.Report{ServerID: id, ReporterID: "r", ReporterName: "Bob", TargetID: player, TargetName: "Alice on " + id, Reason: "Report on " + id}, 0, 1); err != nil {
			t.Fatal(err)
		}
	}
	find := func(session, path, text string) (map[string]json.RawMessage, string) {
		t.Helper()
		body := f.call(session, "GET", path+"?q="+url.QueryEscape(text), nil, 200)
		var v map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &v); err != nil || string(v["unavailable"]) != "[]" {
			t.Fatal(body, err)
		}
		return v, body
	}

	// Nothing is published yet, so a visitor finds nothing at all.
	for _, text := range []string{"alice", "server", "abc12345"} {
		if v, body := find("", "/api/public/search", text); string(v["players"]) != "[]" || string(v["servers"]) != "[]" {
			t.Fatal("private data found by a visitor", body)
		}
	}
	f.call("", "GET", "/api/search?q=alice", nil, 401)
	for _, query := range []string{"", "?q=", "?q=a", "?q=+a+", "?q=%ff%fe", "?q=ab&q=cd", "?q=" + strings.Repeat("a", 129)} {
		f.call("", "GET", "/api/public/search"+query, nil, 400)
		f.call("viewer", "GET", "/api/search"+query, nil, 400)
	}

	// Publishing b shows visitors that server's name for the player, and nothing else.
	f.call("owner", "PUT", "/api/servers/b/publication", obj{"published": true, "chat": true, "roster": true, "profiles": true, "join": true}, 200)
	v, body := find("", "/api/public/search", "alice")
	if strings.Contains(body, "on a") || strings.Contains(body, "abc12345") || !strings.Contains(string(v["players"]), "Alice on b") {
		t.Fatal(body)
	}
	for _, private := range []string{"chat", "penalties", "reports", "accounts"} {
		if _, ok := v[private]; ok {
			t.Fatal("private kind sent to a visitor", private, body)
		}
	}
	if v, body = find("", "/api/public/search", "server"); strings.Contains(body, "Server a") || !strings.Contains(string(v["servers"]), `"place":1`) {
		t.Fatal(body)
	}

	// Staff see their own servers' records. Server b adds only what is public there.
	for _, role := range []string{"admin", "moderator", "viewer"} {
		v, body = find(role, "/api/search", "alice")
		for _, hidden := range []string{"wrote on b", "Penalty on b", "Report on b", "Alice on b"} {
			if strings.Contains(body, hidden) {
				t.Fatal(role, "found hidden", hidden, body)
			}
		}
		for kind, text := range map[string]string{"players": "Alice on a", "chat": "wrote on a", "penalties": "Penalty on a", "reports": "Report on a"} {
			if !strings.Contains(string(v[kind]), text) {
				t.Fatal(role, kind, body)
			}
		}
		if _, body = find(role, "/api/search", "owner"); strings.Contains(body, "accounts") {
			t.Fatal(role, "found staff accounts", body)
		}
		if v, body = find(role, "/api/search", "alice on b"); !strings.Contains(string(v["players"]), `"public":true`) || strings.Contains(body, "Penalty") {
			t.Fatal(role, "published player missing", body)
		}
	}
	if _, body = find("owner", "/api/search", "alice"); !strings.Contains(body, "Penalty on a") || !strings.Contains(body, "Penalty on b") {
		t.Fatal(body)
	}
	if v, body = find("owner", "/api/search", "moder"); !strings.Contains(string(v["accounts"]), `"username":"moderator"`) || strings.Contains(strings.ToLower(body), "hash") {
		t.Fatal(body)
	}

	// Taking permissions from a role removes those kinds on the next search.
	f.store.SetRules(database.Rules{Policy: security.Policy{"viewer": {"players.read": false, "chat.read": false, "penalties.read": false, "reports.read": false}}})
	v, body = find("viewer", "/api/search", "alice")
	if len(v) != 5 || strings.Contains(body, "on a") || !strings.Contains(string(v["players"]), "Alice on b") {
		t.Fatal("role change ignored", body)
	}
	f.store.SetRules(database.Rules{})

	// Removing access to every server does the same.
	if err := f.store.ReplaceServerAccess(t.Context(), "owner", "viewer", nil); err != nil {
		t.Fatal(err)
	}
	f.session("viewer")
	if _, body = find("viewer", "/api/search", "alice"); strings.Contains(body, "on a") || strings.Contains(body, "Penalty") {
		t.Fatal("removed access ignored", body)
	}

	// Unpublishing hides the player from visitors again.
	f.call("owner", "PUT", "/api/servers/b/publication", obj{"published": true, "chat": true, "roster": true, "profiles": false, "join": true}, 200)
	if v, body = find("", "/api/public/search", "alice"); string(v["players"]) != "[]" {
		t.Fatal(body)
	}
}

func TestSiteSearchReportsWhatCouldNotBeRead(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = false })
	f.call("", "GET", "/api/public/search?q=alice", nil, 404)
	if body := f.call("viewer", "GET", "/api/search?q=alice", nil, 200); !strings.Contains(body, "Alice on a") {
		t.Fatal(body)
	}
	f.exec(`DROP TABLE player_reports`)
	body := f.call("viewer", "GET", "/api/search?q=alice", nil, 200)
	if !strings.Contains(body, `"unavailable":["reports"]`) || !strings.Contains(body, "Alice on a") {
		t.Fatal(body)
	}
}

func TestSiteSearchRequiresTwoFactorAndRefusesAPIKeys(t *testing.T) {
	f := newSiteFixture(t, nil)
	settings := f.site.Settings()
	settings.RequireTwoFactor = true
	key := keyPrefix + strings.Repeat("k", 40)
	f.exec(`INSERT INTO api_keys(id,user_id,name,key_hash,created_at,last_used_at) VALUES ('k','admin','k',?,?,0)`, security.HashToken(key), time.Now().UnixMilli())
	f.header.Set("Authorization", "Bearer "+key)
	f.call("", "GET", "/api/search?q=alice", nil, 403)
	f.header.Del("Authorization")
	if err := f.site.Save(t.Context(), "owner", settings); err != nil {
		t.Fatal(err)
	}
	f.call("viewer", "GET", "/api/search?q=alice", nil, 403)
}

func TestMatchCommandsPutsNamesFirst(t *testing.T) {
	help := chat.Help{Prefix: "!", Commands: []chat.CommandInfo{{Name: "tell", Description: "Report nothing"}, {Name: "clearreports"}, {Name: "reports"}, {Name: "report", Alias: "rep"}, {Name: "x", Description: "report"}, {Name: "y", Description: "report"}}}
	names := func(text string) string {
		list := []string{}
		for _, v := range matchCommands(help, text) {
			list = append(list, v.Name)
		}
		return strings.Join(list, " ")
	}
	for text, want := range map[string]string{"!Report": "!report !reports !clearreports", "report": "!report !reports !clearreports !tell", "rep": "!report !reports !clearreports !tell", "nope": ""} {
		if got := names(text); got != want {
			t.Fatalf("%s: %q, want %q", text, got, want)
		}
	}
	if got := matchCommands(chat.Help{}, "report"); len(got) != 0 {
		t.Fatal(got)
	}
}
