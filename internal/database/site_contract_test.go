package database

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

// Runs on every provider after the message contract and reuses its rows.
func checkSiteContract(t *testing.T, s *Store) {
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
	owner := User{ID: "site-owner", Username: "site-owner", Role: "owner"}
	exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES ('site-owner','site-owner','x','owner',1)`)
	for _, id := range []string{"site-a", "site-b"} {
		exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,1,'iw4x',1)`, id, "Name "+id, id+".invalid")
	}
	staff := map[string]User{}
	for _, role := range []string{"admin", "moderator", "viewer"} {
		id := "site-" + role
		exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,'x',?,1)`, id, id, role)
		must(s.ReplaceServerAccess(ctx, owner.ID, id, []ServerAccess{{ServerID: "site-a", Moderate: role != "viewer", RCONRead: role == "admin", RCONExecute: role == "admin"}}))
		staff[role] = User{ID: id, Username: id, Role: role}
	}
	position := int64(910000)
	see := func(event, server, guid, name string, at int64) string {
		t.Helper()
		position++
		exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) SELECT ?,?,MIN(id),?,'ChatMessage','{}',? FROM ingestion_sources`, event, server, position, at)
		id := identity.ID("iw4x", guid)
		exec(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) VALUES (?,?,?,'iw4x',?,?,?,?)`, event, id, server, guid, name, at, position)
		return id
	}
	say := func(event, server, player, name, text string, at int64) {
		t.Helper()
		exec(`INSERT INTO community_activity(id,server_id,kind,player_id,name,message,observed_at) VALUES (?,?,'chat',?,?,?,?)`, event, server, player, name, text, at)
	}
	ann := see("site-1", "site-a", "site-ann", "Ann 日本語", 100)
	see("site-2", "site-b", "site-ann", "Secret Ann", 200)
	ben := see("site-3", "site-b", "site-ben", "Ben", 150)
	bot := see("site-4", "site-a", "bot7", "Robot", 120)
	see("site-5", "site-a", "site-ann", "Ann 日本語", 100)
	say("site-1", "site-a", ann, "Ann", "first Hello 100% there", 100)
	say("site-5", "site-a", ann, "Ann", "second message", 100)
	say("site-3", "site-b", ben, "Ben", "hello from the hidden server", 150)

	find := func(u User, f PlayerFilter) []ScopedPlayer {
		t.Helper()
		page, err := s.SearchPlayers(ctx, u, f, 1, 50)
		must(err)
		if page.Total != int64(len(page.Items)) {
			t.Fatal("total", page)
		}
		return page.Items
	}
	if got := find(staff["viewer"], PlayerFilter{ServerID: "site-a"}); len(got) != 2 || got[1].Name != "Ann 日本語" {
		t.Fatal(got)
	}
	if len(find(staff["viewer"], PlayerFilter{Text: "secret"})) != 0 || len(find(owner, PlayerFilter{Text: "secret ann"})) != 1 {
		t.Fatal("hidden name searched")
	}
	if got := find(staff["viewer"], PlayerFilter{From: 99, To: 110, Game: "iw4x"}); len(got) != 1 || got[0].ID != ann {
		t.Fatal("dates", got)
	}
	if len(find(staff["viewer"], PlayerFilter{From: 121})) != 0 || len(find(owner, PlayerFilter{Text: "site-ann", Game: "other"})) != 0 {
		t.Fatal("empty filters")
	}
	if page, err := s.SearchPlayers(ctx, staff["viewer"], PlayerFilter{}, 5, 1); err != nil || page.Total != 2 || len(page.Items) != 0 {
		t.Fatal("late page", page, err)
	}

	// Addresses need the ban capability on the server that saw them.
	must(s.RecordAddresses(ctx, "site-a", map[string]netip.Addr{ann: netip.MustParseAddr("192.0.2.77")}, now))
	must(s.RecordAddresses(ctx, "site-b", map[string]netip.Addr{ben: netip.MustParseAddr("192.0.2.78")}, now))
	if got := find(staff["admin"], PlayerFilter{Address: "192.0.2."}); len(got) != 1 || got[0].ID != ann {
		t.Fatal("address", got)
	}
	for _, role := range []string{"moderator", "viewer"} {
		if _, err := s.SearchPlayers(ctx, staff[role], PlayerFilter{Address: "192.0.2.77"}, 1, 10); !errors.Is(err, ErrAccessDenied) {
			t.Fatal(role, err)
		}
	}

	// Tags.
	must(s.AddTag(ctx, owner.ID, " Clan   member "))
	if err := s.AddTag(ctx, owner.ID, "clan MEMBER"); !errors.Is(err, ErrTagInput) {
		t.Fatal("duplicate tag", err)
	}
	if err := s.AddTag(ctx, staff["admin"].ID, "x"); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("tag by admin", err)
	}
	tags, err := s.Tags(ctx, true)
	if err != nil || len(tags) != 1 || tags[0].Name != "Clan member" {
		t.Fatal(tags, err)
	}
	if err = s.TagPlayer(ctx, staff["moderator"], ann, tags[0].ID, true); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("tagging is off by default", err)
	}
	s.SetRules(Rules{Policy: security.Policy{"moderator": {"players.tag": true}}})
	for range 2 {
		must(s.TagPlayer(ctx, staff["moderator"], ann, tags[0].ID, true))
	}
	if err = s.TagPlayer(ctx, staff["moderator"], ben, tags[0].ID, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("tagged a hidden player", err)
	}
	if got := find(staff["viewer"], PlayerFilter{Tag: tags[0].ID}); len(got) != 1 || got[0].ID != ann {
		t.Fatal("tag filter", got)
	}
	must(s.TagPlayer(ctx, owner, ann, tags[0].ID, false))
	if got, err := s.PlayerTags(ctx, ann); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	must(s.TagPlayer(ctx, owner, ann, tags[0].ID, true))
	must(s.DeleteTag(ctx, owner.ID, tags[0].ID))
	if got, err := s.PlayerTags(ctx, ann); err != nil || len(got) != 0 {
		t.Fatal("tag survived", got, err)
	}

	// Ranks: hidden staff and other servers stay out of sight.
	must(s.SetRank(ctx, owner.ID, RankRequest{PlayerID: ann, ServerID: "site-a", Rank: RankAdmin}, now))
	must(s.SetRank(ctx, owner.ID, RankRequest{PlayerID: ann, ServerID: "site-b", Rank: RankSeniorAdmin}, now))
	must(s.SetRank(ctx, owner.ID, RankRequest{PlayerID: ben, AllServers: true, Rank: RankModerator}, now))
	named := func(list []StaffMember, err error) map[string]StaffMember {
		t.Helper()
		must(err)
		result := map[string]StaffMember{}
		for _, v := range list {
			result[v.Name] = v
		}
		return result
	}
	list := named(s.StaffList(ctx, staff["viewer"]))
	if v := list["Ann 日本語"]; v.RankName != "Administrator" || len(v.Servers) != 1 || v.LastSeenAt != 100 {
		t.Fatal(list)
	}
	if _, ok := list["Ben"]; ok {
		t.Fatal("named somebody from a hidden server", list)
	}
	if list = named(s.StaffList(ctx, owner)); list["Secret Ann"].RankName != "Senior Admin" || !list["Ben"].AllServers {
		t.Fatal(list)
	}
	if got := find(staff["viewer"], PlayerFilter{Rank: RankAdmin}); len(got) != 1 || len(find(staff["viewer"], PlayerFilter{Rank: RankSeniorAdmin})) != 0 {
		t.Fatal("rank filter", got)
	}
	must(s.ReplacePublication(ctx, owner.ID, "site-a", Publication{Published: true}))
	if list = named(s.PublicStaff(ctx)); list["Ann 日本語"].RankName != "Administrator" || list["Ann 日本語"].PlayerID != "" || list["Ben"].Name != "" || list["Secret Ann"].Name != "" {
		t.Fatal(list)
	}
	if hidden, err := s.ToggleMask(ctx, "site-a", ann); err != nil || !hidden {
		t.Fatal(hidden, err)
	}
	if name, err := s.PlayerRankName(ctx, staff["viewer"].ID, ann); err != nil || name != "" {
		t.Fatal("hidden rank shown", name, err)
	}
	if name, err := s.PlayerRankName(ctx, staff["moderator"].ID, ann); err != nil || name != "Administrator" {
		t.Fatal(name, err)
	}
	if list = named(s.PublicStaff(ctx)); list["Ann 日本語"].Name != "" {
		t.Fatal("hidden staff published", list)
	}

	// Chat.
	chat := func(u User, f ChatFilter) DirectoryPage[ChatMessage] {
		t.Helper()
		page, err := s.SearchChat(ctx, u.ID, f, 1, 20)
		must(err)
		return page
	}
	if v := chat(staff["viewer"], ChatFilter{Text: "HELLO"}); v.Total != 1 || v.Items[0].ID != "site-1" {
		t.Fatal(v)
	}
	if v := chat(owner, ChatFilter{Text: "hello", From: 101}); v.Total != 1 || v.Items[0].ServerName != "Name site-b" {
		t.Fatal(v)
	}
	if chat(owner, ChatFilter{Text: "there 100%"}).Total != 1 || chat(owner, ChatFilter{Text: "1%0"}).Total != 0 || chat(owner, ChatFilter{PlayerID: ann, ServerID: "site-a", To: 100}).Total != 2 {
		t.Fatal("chat filters")
	}
	around, err := s.ChatAroundMessage(ctx, staff["viewer"].ID, "site-1")
	if err != nil || len(around.Messages) != 2 || around.Messages[0].ID != "site-1" {
		t.Fatal(around, err)
	}
	if _, err = s.ChatAroundMessage(ctx, staff["viewer"].ID, "site-3"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("hidden chat", err)
	}
	warning, _, err := s.CreatePenalty(ctx, owner, PenaltyRequest{PlayerID: ben, ServerID: "site-b", Kind: PenaltyWarn, Reason: "Contract", Confirm: true}, now)
	must(err)
	if around, err = s.ChatAroundPenalty(ctx, owner.ID, warning.ID); err != nil || around.ServerID != "site-b" || len(around.Messages) != 1 {
		t.Fatal(around, err)
	}
	if _, err = s.ChatAroundPenalty(ctx, staff["viewer"].ID, warning.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("hidden penalty", err)
	}

	// Bots disappear from every view, and come back untouched.
	s.SetRules(Rules{HideBots: true})
	if got := find(owner, PlayerFilter{Text: "robot"}); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err = s.ScopedPlayerProfile(ctx, owner.ID, "", bot); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if _, err = s.CommunityActivity(ctx, "site-a", true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublicPlayers(ctx, ""); err != nil {
		t.Fatal(err)
	}
	s.SetRules(Rules{})
	if got := find(owner, PlayerFilter{Text: "robot"}); len(got) != 1 {
		t.Fatal(got)
	}

	// Audit.
	audit := func(u User, f AuditFilter) DirectoryPage[AuditRecord] {
		t.Helper()
		page, err := s.SearchAudit(ctx, u, f, 1, 50)
		must(err)
		return page
	}
	if v := audit(owner, AuditFilter{Actor: "SITE-owner", Action: "moderation.", Target: "site-b"}); v.Total != 1 || v.Items[0].TargetName != "Name site-b" {
		t.Fatal(v)
	}
	if v := audit(owner, AuditFilter{Actor: "site-owner", Action: "moderation.", Target: "NAME site-b"}); v.Total != 1 {
		t.Fatal("target by name", v)
	}
	if v := audit(staff["admin"], AuditFilter{Target: "name site-b"}); v.Total != 0 {
		t.Fatal("hidden server audited by name", v)
	}
	if v := audit(staff["admin"], AuditFilter{Target: "site-b"}); v.Total != 0 {
		t.Fatal("hidden server audited", v)
	}
	if audit(owner, AuditFilter{Actor: "site-owner", To: 5}).Total != 0 {
		t.Fatal("audit dates")
	}
	if _, err = s.SearchAudit(ctx, staff["viewer"], AuditFilter{}, 1, 10); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}

	// Permissions follow the owner's choices, and still need the server's grant.
	if ok, err := s.ServerAllowed(ctx, staff["admin"].ID, "site-a", "rcon.console"); err != nil || ok {
		t.Fatal("console is off by default", ok, err)
	}
	s.SetRules(Rules{Policy: security.Policy{"admin": {"rcon.console": true}}})
	if ok, err := s.ServerAllowed(ctx, staff["admin"].ID, "site-a", "rcon.console"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := s.ServerAllowed(ctx, staff["admin"].ID, "site-b", "rcon.console"); err != nil || ok {
		t.Fatal("console without a grant", ok, err)
	}
	s.SetRules(Rules{})

	// Settings, pictures and keys.
	for range 2 {
		must(s.SaveSiteSettings(ctx, owner.ID, `{"name":"日本語"}`))
	}
	if err = s.SaveSiteSettings(ctx, staff["admin"].ID, `{}`); !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	if payload, err := s.SiteSettings(ctx); err != nil || payload != `{"name":"日本語"}` {
		t.Fatal(payload, err)
	}
	for _, hash := range []string{"aa", "bb"} {
		must(s.SetPicture(ctx, ann, hash, now))
		if got, err := s.Picture(ctx, ann); err != nil || got != hash {
			t.Fatal(got, err)
		}
	}
	must(s.SetPicture(ctx, ann, "", now))
	if got, err := s.Picture(ctx, ann); err != nil || got != "" {
		t.Fatal(got, err)
	}
	if ok, err := s.Recorded(ctx, staff["viewer"].ID, ben); err != nil || ok {
		t.Fatal(ok, err)
	}
	if ok, err := s.Recorded(ctx, staff["viewer"].ID, ann); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := s.Recorded(ctx, "", ann); err != nil || ok {
		t.Fatal("profile is not public", ok, err)
	}
	for i := range 10 {
		must(s.AddAPIKey(ctx, staff["viewer"].ID, "key", security.HashToken(string(rune('a'+i)))))
	}
	if err = s.AddAPIKey(ctx, staff["viewer"].ID, "key", "z"); !errors.Is(err, ErrKeyInput) {
		t.Fatal(err)
	}
	if u, err := s.KeyOwner(ctx, security.HashToken("a")); err != nil || u.ID != staff["viewer"].ID || u.Role != "viewer" {
		t.Fatal(u, err)
	}
	keys, err := s.APIKeys(ctx, staff["viewer"].ID)
	if err != nil || len(keys) != 10 {
		t.Fatal(keys, err)
	}
	if err = s.DeleteAPIKey(ctx, owner.ID, keys[0].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("removed somebody else's key", err)
	}
	must(s.DeleteAPIKey(ctx, staff["viewer"].ID, keys[0].ID))

	// Two-factor login.
	user := staff["viewer"].ID
	must(s.StartTwoFactor(ctx, user, "sealed-1"))
	must(s.StartTwoFactor(ctx, user, "sealed-2"))
	if v, err := s.TwoFactor(ctx, user); err != nil || v.On() || v.Secret != "sealed-2" {
		t.Fatal(v, err)
	}
	for _, token := range []string{"keep", "drop"} {
		exec(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,?)`, "site-"+token, user, now)
	}
	if err = s.ConfirmTwoFactor(ctx, user, "sealed-1", 5, nil, ""); !errors.Is(err, ErrTwoFactor) {
		t.Fatal("confirmed a replaced secret", err)
	}
	must(s.ConfirmTwoFactor(ctx, user, "sealed-2", 5, []string{"one", "two"}, "site-keep"))
	if _, err = s.Session(ctx, "site-drop"); err == nil {
		t.Fatal("other session survived")
	}
	if err = s.StartTwoFactor(ctx, user, "sealed-3"); !errors.Is(err, ErrTwoFactor) {
		t.Fatal("replaced a working secret", err)
	}
	for step, want := range map[int64]bool{5: false, 4: false} {
		if ok, err := s.SpendStep(ctx, user, step); err != nil || ok != want {
			t.Fatal(step, ok, err)
		}
	}
	for _, want := range []bool{true, false} {
		if ok, err := s.SpendStep(ctx, user, 6); err != nil || ok != want {
			t.Fatal("step reuse", ok, err)
		}
		if ok, err := s.SpendBackupCode(ctx, user, "one"); err != nil || ok != want {
			t.Fatal("backup code reuse", ok, err)
		}
	}
	if v, err := s.TwoFactor(ctx, user); err != nil || v.CodesLeft() != 1 {
		t.Fatal(v, err)
	}
	if on, err := s.TwoFactorAccounts(ctx); err != nil || !on[user] || on[owner.ID] {
		t.Fatal(on, err)
	}
	must(s.RemoveTwoFactor(ctx, owner.ID, user))
	if err = s.RemoveTwoFactor(ctx, owner.ID, user); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	must(s.ChangePassword(ctx, user, "x", "y", user, "auth.password.change"))
	if keys, err = s.APIKeys(ctx, user); err != nil || len(keys) != 0 {
		t.Fatal("keys survived a password change", keys, err)
	}

	// Larger than a plain MySQL TEXT column holds.
	logo := bytes.Repeat([]byte{0, 1, 254, 255}, 1<<18)
	if err = s.SaveSiteImage(ctx, staff["admin"].ID, "logo", logo); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("logo changed without permission", err)
	}
	for _, data := range [][]byte{{1}, logo} {
		must(s.SaveSiteImage(ctx, owner.ID, "logo", data))
		if v, err := s.SiteImages(ctx); err != nil || len(v) != 1 || !bytes.Equal(v["logo"], data) {
			t.Fatal("logo", len(v["logo"]), err)
		}
	}
	must(s.SaveSiteImage(ctx, owner.ID, "logo", nil))
	if v, err := s.SiteImages(ctx); err != nil || len(v) != 0 {
		t.Fatal("logo kept", err)
	}
}
