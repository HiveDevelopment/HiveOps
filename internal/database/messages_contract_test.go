package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider after the protection contract and reuses its rows.
func checkMessageContract(t *testing.T, s *Store) {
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
	// guard-mod moderates first and only views guard-b; guard-viewer views both.
	for range 2 {
		must(s.SaveMessageSettings(ctx, owner.ID, `{"text":"日本語"}`, []MessageServer{{ServerID: "first", Enabled: true, Messages: []string{"Hé\nsecond"}}}))
	}
	if err := s.SaveMessageSettings(ctx, "guard-admin", `{}`, nil); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("settings", err)
	}
	payload, servers, err := s.MessageSettings(ctx)
	if err != nil || payload != `{"text":"日本語"}` {
		t.Fatal(payload, err)
	}
	for _, v := range servers {
		if v.Enabled != (v.ServerID == "first") || v.Enabled && v.Messages[0] != "Hé\nsecond" {
			t.Fatal(v)
		}
	}
	// Offline messages.
	actor := RankedActor{PlayerID: boss, Name: "Boss 名", Required: RankModerator}
	must(s.AddOfflineMessage(ctx, actor, "first", target, "Target", "Hello 日本語", now))
	for text, player := range map[string]string{"": target, strings.Repeat("x", 1025): target, "two\nlines": target, "self": boss} {
		if err = s.AddOfflineMessage(ctx, actor, "first", player, "x", text, now); !errors.Is(err, ErrMessageInput) {
			t.Fatal(text, err)
		}
	}
	if err = s.AddOfflineMessage(ctx, RankedActor{PlayerID: target, Required: RankModerator}, "first", boss, "x", "x", now); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("no rank", err)
	}
	unread, err := s.OfflineMessages(ctx, target)
	if err != nil || len(unread) != 1 || unread[0].Message != "Hello 日本語" || unread[0].SenderName != "Boss 名" {
		t.Fatal(unread, err)
	}
	must(s.DeliverOfflineMessage(ctx, unread[0].ID, now))
	for range waitingMessages {
		must(s.AddOfflineMessage(ctx, actor, "first", target, "Target", "More", now))
	}
	if err = s.AddOfflineMessage(ctx, actor, "first", target, "Target", "One too many", now); !errors.Is(err, ErrMessageInput) {
		t.Fatal("inbox limit", err)
	}
	var leaked int
	must(s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE target_id LIKE '%Hello%' OR action LIKE '%Hello%'`).Scan(&leaked))
	if leaked != 0 {
		t.Fatal("message text in the audit log")
	}
	// Alerts follow current server access, and dismissing is personal.
	exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('alert-c','Alert C','alert.invalid',1,'iw4x',1)`)
	must(s.OpenAlert(ctx, "first", AlertLost, "No answer", now))
	must(s.OpenAlert(ctx, "alert-c", AlertLost, "No answer", now))
	standing, err := s.StandingAlerts(ctx)
	if err != nil || len(standing) != 2 {
		t.Fatal(standing, err)
	}
	must(s.ResolveAlert(ctx, standing[[2]string{"first", AlertLost}], AlertRestored, "Back", now+1))
	total := func(user string) int64 {
		t.Helper()
		list, err := s.Alerts(ctx, user)
		if err != nil || int64(len(list.Items)) != list.Total {
			t.Fatal(list, err)
		}
		return list.Total
	}
	if total(owner.ID) != 3 || total("guard-viewer") != 2 || total("nobody") != 0 {
		t.Fatal("alert scope")
	}
	must(s.DismissAlerts(ctx, "guard-viewer", standing[[2]string{"alert-c", AlertLost}].ID))
	must(s.DismissAlerts(ctx, owner.ID, standing[[2]string{"first", AlertLost}].ID))
	must(s.DismissAlerts(ctx, owner.ID, standing[[2]string{"first", AlertLost}].ID))
	if total(owner.ID) != 2 || total("guard-viewer") != 2 {
		t.Fatal("dismissal")
	}
	var foreign int
	must(s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM alert_dismissals WHERE user_id='guard-viewer'`).Scan(&foreign))
	if foreign != 0 {
		t.Fatal("dismissed an alert that was not visible")
	}
	must(s.DismissAlerts(ctx, "guard-viewer", ""))
	if total("guard-viewer") != 0 {
		t.Fatal("dismiss all")
	}
	must(s.PurgeAlerts(ctx, now+2))
	if total(owner.ID) != 1 {
		t.Fatal("an open alert was purged")
	}
	// Announcements.
	add := func(server, title string, active bool, starts, ends int64) {
		t.Helper()
		must(s.SaveAnnouncement(ctx, owner.ID, Announcement{ServerID: server, Title: title, Content: "Line\nトーナメント", Active: active, StartsAt: starts, EndsAt: ends}, now))
	}
	exec(`DELETE FROM server_publication`)
	exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES ('first',1,0,0,0,0),('guard-b',0,0,0,0,0)`)
	add("", "everywhere", true, 0, 0)
	add("first", "published", true, now-10, now+10)
	add("guard-b", "hidden server", true, 0, 0)
	add("", "draft", false, 0, 0)
	add("", "later", true, now+10, 0)
	add("", "over", true, 0, now-10)
	drafts, err := s.Announcements(ctx)
	must(err)
	for _, v := range drafts {
		if v.Published != (v.ServerID != "guard-b") {
			t.Fatal(v)
		}
	}
	public, err := s.PublicAnnouncements(ctx, now)
	names := map[string]bool{}
	for _, v := range public {
		names[v.Title] = true
	}
	if err != nil || len(public) != 2 || !names["everywhere"] || !names["published"] {
		t.Fatal(public, err)
	}
	if err = s.SaveAnnouncement(ctx, "guard-admin", Announcement{Title: "x", Content: "x"}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("admin announcement", err)
	}
	for _, bad := range []Announcement{{Content: "x"}, {Title: "x"}, {Title: "a\nb", Content: "x"}, {Title: "x", Content: "x", StartsAt: 5, EndsAt: 5}, {Title: "x", Content: "x", ServerID: "gone"}} {
		if err = s.SaveAnnouncement(ctx, owner.ID, bad, now); !errors.Is(err, ErrMessageInput) {
			t.Fatal(bad, err)
		}
	}
	edited := public[0]
	edited.Active = false
	must(s.SaveAnnouncement(ctx, owner.ID, edited, now))
	must(s.SaveAnnouncement(ctx, owner.ID, edited, now))
	must(s.DeleteAnnouncement(ctx, owner.ID, public[1].ID))
	if err = s.DeleteAnnouncement(ctx, owner.ID, public[1].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("deleted twice", err)
	}
	if public, err = s.PublicAnnouncements(ctx, now); err != nil || len(public) != 0 {
		t.Fatal(public, err)
	}
	// Discord channels.
	must(s.AddDiscordChannel(ctx, owner.ID, DiscordChannel{ID: "channel", ServerID: "first", Name: "Staff", Topics: []string{TopicServers, TopicReports, TopicReports}, Credential: "sealed"}, now))
	if err = s.AddDiscordChannel(ctx, owner.ID, DiscordChannel{ID: "x", Name: "Staff", Topics: []string{"everything"}}, now); !errors.Is(err, ErrMessageInput) {
		t.Fatal("topic", err)
	}
	if err = s.AddDiscordChannel(ctx, "guard-admin", DiscordChannel{ID: "x", Name: "Staff", Topics: []string{TopicServers}}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("admin channel", err)
	}
	channels, err := s.DiscordChannels(ctx)
	if err != nil || len(channels) != 1 || len(channels[0].Topics) != 2 || channels[0].Credential != "sealed" {
		t.Fatal(channels, err)
	}
	must(s.DeleteDiscordChannel(ctx, owner.ID, "channel"))
	// The staff board.
	exec(`INSERT INTO ingestion_sources(id,server_id,position,anchor) VALUES ('board-source','guard-b',0,'')`)
	exec(`INSERT INTO log_streams(id,server_id,source_id,file_identity,generation) VALUES ('board','guard-b','board-source','x',1)`)
	for player, name := range map[string]string{boss: "Boss", target: "Target"} {
		exec(`INSERT INTO player_sessions(id,server_id,source_id,player_id,guid,name,slot,start_kind,started_at,last_observed_at,ended_at,end_reason,duration_seconds) VALUES (?,'guard-b','board-source',?,'x',?,?,'join',1,1,0,'',0)`, "board-"+name, player, name, name)
	}
	exec(`DELETE FROM player_ranks WHERE player_id=?`, boss)
	exec(`INSERT INTO player_ranks(player_id,server_id,rank_level,guid,name,masked,updated_by,updated_name,updated_at) VALUES (?,'guard-b',?,'x','Boss',1,'x','x',1)`, boss, RankAdmin)
	_, _, err = s.CreatePenalty(ctx, owner, PenaltyRequest{PlayerID: target, ServerID: "guard-b", Kind: PenaltyFlag, Reason: "Board flag", Confirm: true}, now)
	must(err)
	board := func(id, role string) StaffBoard {
		t.Helper()
		v, err := s.StaffBoard(ctx, User{ID: id, Role: role}, now+1)
		must(err)
		return v
	}
	if v := board(owner.ID, "owner"); len(v.Staff) != 1 || !v.Staff[0].Hidden || v.Staff[0].RankName != RankNames[RankAdmin] || len(v.Flagged) != 1 || v.Flagged[0].Reason != "Board flag" {
		t.Fatal(v)
	}
	if v := board("guard-viewer", "viewer"); len(v.Staff) != 0 || len(v.Flagged) != 1 {
		t.Fatal("hidden staff shown", v)
	}
	if v := board("nobody", "owner"); len(v.Staff)+len(v.Flagged) != 0 {
		t.Fatal(v)
	}
	if n, err := s.Visits(ctx, "guard-b", target); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	exec(`UPDATE player_sessions SET end_reason='quit' WHERE id='board-Target'`)
	if n, err := s.Visits(ctx, "guard-b", target); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := s.KnownPlayers(ctx, "guard-b"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if at, err := s.LastActivity(ctx, "guard-b"); err != nil || at == 0 {
		t.Fatal(at, err)
	}
}
