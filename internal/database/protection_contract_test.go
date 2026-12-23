package database

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider after the chat contract and reuses its rows.
func checkProtectionContract(t *testing.T, s *Store) {
	t.Helper()
	ctx, now := context.Background(), time.Now().UnixMilli()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := s.DB.ExecContext(ctx, s.Bind(query), args...)
		must(err)
	}
	owner := User{ID: "penalty-owner", Username: "penalty-owner", Role: "owner"}
	target, boss := identity.ID("iw4x", "session-player"), identity.ID("iw4x", "chat-boss")
	exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('guard-b','Guard B','guard.invalid',1,'iw4x',1)`)
	exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) SELECT 'guard-event','guard-b',MIN(id),900001,'PlayerConnected','{}',1 FROM ingestion_sources`)
	exec(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) VALUES ('guard-event',?,'guard-b','iw4x','session-player','Secret name',1,900001)`, target)
	staff := map[string]User{}
	for name, role := range map[string]string{"guard-admin": "admin", "guard-mod": "moderator", "guard-viewer": "viewer"} {
		exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,'x',?,1)`, name, name, role)
		must(s.ReplaceServerAccess(ctx, owner.ID, name, []ServerAccess{{ServerID: "first", Moderate: role != "viewer"}, {ServerID: "guard-b"}}))
		staff[role] = User{ID: name, Username: name, Role: role}
	}
	denied := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrAccessDenied) {
			t.Fatal(what, err)
		}
	}
	for range 2 {
		must(s.SaveProtectionSettings(ctx, owner.ID, `{"vpn":"off 日本語"}`, []ProtectionServer{{ServerID: "first", Enabled: true, ReservedSlots: 2}}))
	}
	denied("settings", s.SaveProtectionSettings(ctx, staff["admin"].ID, `{}`, nil))
	payload, servers, err := s.ProtectionSettings(ctx)
	if err != nil || payload != `{"vpn":"off 日本語"}` || len(servers) < 2 {
		t.Fatal(payload, servers, err)
	}
	// Notes stay with their server.
	must(s.AddNote(ctx, staff["moderator"], "first", target, "Watch 日本語\nsecond line", now))
	must(s.AddNote(ctx, owner, "guard-b", target, "Hidden from others", now+1))
	denied("note without moderation", s.AddNote(ctx, staff["moderator"], "guard-b", target, "x", now))
	denied("viewer note", s.AddNote(ctx, staff["viewer"], "first", target, "x", now))
	if err = s.AddNote(ctx, owner, "first", target, strings.Repeat("x", 501), now); !errors.Is(err, ErrPenaltyInput) {
		t.Fatal("long note", err)
	}
	for role, want := range map[string]int{"admin": 1, "moderator": 1, "viewer": 0} {
		notes, err := s.PlayerNotes(ctx, staff[role], target)
		if err != nil || len(notes) != want {
			t.Fatal(role, notes, err)
		}
	}
	notes, err := s.PlayerNotes(ctx, owner, target)
	if err != nil || len(notes) != 2 {
		t.Fatal(notes, err)
	}
	if err = s.RemoveNote(ctx, staff["admin"], notes[0].ID, now); err == nil {
		t.Fatal("removed a note of another server")
	}
	must(s.RemoveNote(ctx, staff["admin"], notes[1].ID, now))
	// Addresses, retention and what each role can see.
	at := netip.MustParseAddr("203.0.113.5")
	for range 2 {
		must(s.RecordAddresses(ctx, "first", map[string]netip.Addr{target: at, boss: at}, now))
	}
	must(s.RecordAddresses(ctx, "guard-b", map[string]netip.Addr{target: netip.MustParseAddr("198.51.100.1")}, now))
	must(s.RecordAddresses(ctx, "first", map[string]netip.Addr{boss: netip.MustParseAddr("198.51.100.1")}, now-1000))
	v, err := s.PlayerConnections(ctx, staff["admin"], target, now)
	if err != nil || len(v.Addresses) != 1 || v.Addresses[0].Address != "203.0.113.5" || len(v.Related) != 1 || v.Related[0].PlayerID != boss {
		t.Fatal(v, err)
	}
	if v, err = s.PlayerConnections(ctx, staff["admin"], boss, now); err != nil || len(v.Related) != 1 || v.Related[0].Name == "Secret name" {
		t.Fatal("another server leaked", v, err)
	}
	for _, role := range []string{"moderator", "viewer"} {
		_, err = s.PlayerConnections(ctx, staff[role], target, now)
		denied(role+" addresses", err)
	}
	// Evasion, links and exemptions.
	ban, _, err := s.CreatePenalty(ctx, owner, PenaltyRequest{PlayerID: target, ServerID: "first", Kind: PenaltyBan, Reason: "Contract", Confirm: true}, now)
	must(err)
	if got, ok, err := s.EvadedBan(ctx, "first", boss, "203.0.113.5", now-1000, now); err != nil || !ok || got.ID != ban.ID {
		t.Fatal("shared address", got, ok, err)
	}
	for what, c := range map[string][2]string{"other server": {"guard-b", "203.0.113.5"}, "other address": {"first", "203.0.113.6"}, "no address": {"first", ""}} {
		if _, ok, err := s.EvadedBan(ctx, c[0], boss, c[1], now-1000, now); err != nil || ok {
			t.Fatal(what, ok, err)
		}
	}
	if _, ok, err := s.EvadedBan(ctx, "first", boss, "203.0.113.5", now+1, now); err != nil || ok {
		t.Fatal("old address matched", err)
	}
	for range 2 {
		must(s.LinkToBan(ctx, ban.ID, boss, now))
	}
	if _, ok, err := s.EvadedBan(ctx, "first", boss, "", now, now); err != nil || !ok {
		t.Fatal("link ignored", err)
	}
	if v, err = s.PlayerConnections(ctx, staff["admin"], boss, now); err != nil || len(v.Bans) != 1 {
		t.Fatal(v, err)
	}
	denied("moderator unlink", s.SetExemption(ctx, staff["moderator"], "first", boss, ExemptLink, true, now))
	denied("admin unlink everywhere", s.SetExemption(ctx, staff["admin"], "", boss, ExemptLink, true, now))
	for range 2 {
		must(s.SetExemption(ctx, staff["admin"], "first", boss, ExemptLink, true, now))
	}
	if _, ok, err := s.EvadedBan(ctx, "first", boss, "", now, now); err != nil || ok {
		t.Fatal("link kept", err)
	}
	must(s.SetExemption(ctx, owner, "", target, ExemptVPN, true, now))
	if ok, err := s.Exempt(ctx, "guard-b", target, ExemptVPN); err != nil || !ok {
		t.Fatal("exemption", err)
	}
	if list, err := s.Exemptions(ctx, staff["admin"]); err != nil || len(list) != 2 || strings.Contains(list[0].Name+list[1].Name, "Secret") {
		t.Fatal(list, err)
	}
	if list, err := s.Exemptions(ctx, staff["moderator"]); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	must(s.SetExemption(ctx, staff["admin"], "first", boss, ExemptLink, false, now))
	// Ranges.
	must(s.AddAddressBan(ctx, staff["admin"], "first", "198.51.100.9/24", "Contract", now))
	must(s.AddAddressBan(ctx, owner, "", "192.0.2.4", "Everywhere", now+1))
	if err = s.AddAddressBan(ctx, owner, "first", "198.51.100.0/24", "Again", now); !errors.Is(err, ErrPenaltyConflict) {
		t.Fatal("range twice", err)
	}
	for _, bad := range []string{"", "0.0.0.0/8", "10.0.0.0/7", "2001:db8::/32", "1.2.3", "1.2.3.4/33"} {
		if err = s.AddAddressBan(ctx, owner, "first", bad, "x", now); !errors.Is(err, ErrPenaltyInput) {
			t.Fatal(bad, err)
		}
	}
	denied("moderator range", s.AddAddressBan(ctx, staff["moderator"], "first", "192.0.2.0/24", "x", now))
	denied("other server range", s.AddAddressBan(ctx, staff["admin"], "guard-b", "192.0.2.0/24", "x", now))
	bans, err := s.AddressBans(ctx, staff["admin"])
	if err != nil || len(bans) != 2 || bans[0].Network != "192.0.2.4/32" || bans[0].CanLift || !bans[1].CanLift || bans[1].Network != "198.51.100.0/24" {
		t.Fatal(bans, err)
	}
	denied("admin lifts everywhere", s.LiftAddressBan(ctx, staff["admin"], bans[0].ID, now))
	if here, err := s.StandingAddressBans(ctx, "guard-b"); err != nil || len(here) != 1 {
		t.Fatal(here, err)
	}
	must(s.LiftAddressBan(ctx, staff["admin"], bans[1].ID, now))
	if ok, err := s.AddressBanStands(ctx, bans[1].ID); err != nil || ok {
		t.Fatal("lifted range stands", err)
	}
	actor := RankedActor{PlayerID: boss, Name: "Boss", Required: RankSeniorAdmin}
	must(s.AddRankedAddressBan(ctx, actor, "first", "198.51.100.0/24", "In game", now))
	if ok, err := s.LiftRankedAddressBan(ctx, actor, "first", "198.51.100.7/24", now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	must(s.AddRankedNote(ctx, actor, "first", target, "In game", now))
	denied("no rank", s.AddRankedNote(ctx, RankedActor{PlayerID: target, Required: RankModerator}, "first", boss, "x", now))
	// Records.
	for _, server := range []string{"first", "guard-b"} {
		_, err = s.AddProtectionEvent(ctx, ProtectionEvent{ServerID: server, PlayerID: target, Name: "名前", Rule: "name", Detail: "x", State: "pending", CreatedAt: now})
		must(err)
	}
	must(s.RecoverProtectionEvents(ctx))
	for role, want := range map[string]int64{"admin": 1, "moderator": 1, "viewer": 0} {
		page, err := s.ProtectionEvents(ctx, staff[role], "", 1, 10)
		if err != nil || page.Total != want || want == 1 && page.Items[0].State != "uncertain" {
			t.Fatal(role, page, err)
		}
	}
	must(s.PurgeAddresses(ctx, now+1))
	if v, err = s.PlayerConnections(ctx, owner, target, now); err != nil || len(v.Addresses) != 0 {
		t.Fatal("retention", v, err)
	}
}
