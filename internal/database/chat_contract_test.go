package database

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider after the penalty contract and reuses its owner, server
// and player.
func checkChatContract(t *testing.T, s *Store) {
	t.Helper()
	ctx, now := context.Background(), time.Now().UnixMilli()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := User{ID: "penalty-owner", Username: "penalty-owner", Role: "owner"}
	target, boss := identity.ID("iw4x", "session-player"), identity.ID("iw4x", "chat-boss")
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) SELECT 'session-contract-2',?,'first','iw4x','chat-boss','Boss_100% café',?,2 WHERE NOT EXISTS(SELECT 1 FROM player_observations WHERE event_id='session-contract-2')`), boss, now)
	must(err)
	// Settings survive a rewrite and keep Unicode rules.
	for range 2 {
		must(s.SaveChatSettings(ctx, owner.ID, `{"prefix":"!"}`, []ChatServer{{ServerID: "first", Enabled: true, Rules: []string{"Sé amable 日本語"}}}))
	}
	payload, servers, err := s.ChatSettings(ctx)
	if err != nil || payload != `{"prefix":"!"}` || len(servers) == 0 {
		t.Fatal("settings contract", payload, servers, err)
	}
	for _, v := range servers {
		if v.ServerID == "first" && (!v.Enabled || v.Rules[0] != "Sé amable 日本語") {
			t.Fatal("server settings contract", v)
		}
	}
	// Ranks: the higher of both scopes counts, and only owners change them here.
	must(s.SetRank(ctx, owner.ID, RankRequest{PlayerID: boss, AllServers: true, Rank: RankOwner}, now))
	must(s.SetRank(ctx, owner.ID, RankRequest{PlayerID: target, ServerID: "first", Rank: RankModerator}, now))
	if held, err := s.PlayerRank(ctx, "first", target); err != nil || held.Level != RankModerator {
		t.Fatal("rank contract", held, err)
	}
	if held, err := s.PlayerRank(ctx, "elsewhere", target); err != nil || held.Level != 0 {
		t.Fatal("server rank leaked", held, err)
	}
	if err = s.SetRank(ctx, "nobody", RankRequest{PlayerID: boss, AllServers: true, Rank: RankTrusted}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatal("rank set without an owner", err)
	}
	actor := RankedActor{PlayerID: boss, Name: "Boss", Required: RankModerator}
	if ok, err := s.Outranks(ctx, actor, "first", target); err != nil || !ok {
		t.Fatal("outranks contract", ok, err)
	}
	if ok, err := s.Outranks(ctx, RankedActor{PlayerID: target, Required: RankModerator}, "first", boss); err != nil || ok {
		t.Fatal("lower rank acted upwards", ok, err)
	}
	all, err := s.SetRankInGame(ctx, actor, "first", target, RankUser, now)
	if err != nil || !all {
		t.Fatal("in-game demotion", all, err)
	}
	if ranks, err := s.ServerRanks(ctx, "first"); err != nil || len(ranks) != 1 || ranks[boss].Level != RankOwner {
		t.Fatal("server ranks contract", ranks, err)
	}
	if masked, err := s.ToggleMask(ctx, "first", boss); err != nil || !masked {
		t.Fatal("mask contract", err)
	}
	must(s.SetRank(ctx, owner.ID, RankRequest{PlayerID: target, ServerID: "first", Rank: RankTrusted}, 1))
	_, err = s.DB.ExecContext(ctx, s.Bind(`UPDATE player_observations SET observed_at=1 WHERE player_id=?`), target)
	must(err)
	if n, err := s.PruneRanks(ctx, actor, "first", 30, now); err != nil || n != 1 {
		t.Fatal("prune contract", n, err)
	}
	must(s.LinkAccount(ctx, owner.ID, owner.ID, boss, now))
	if u, err := s.LinkedUser(ctx, boss); err != nil || u.ID != owner.ID {
		t.Fatal("link contract", u, err)
	}
	ranks, links, err := s.Ranks(ctx)
	if err != nil || len(ranks) != 1 || !ranks[0].Masked || len(links) != 1 || links[0].Name != "Boss_100% café" {
		t.Fatal("rank list contract", ranks, links, err)
	}
	if found, err := s.FindPlayers(ctx, "first", "s_100%", 5); err != nil || len(found) != 1 || found[0].PlayerID != boss {
		t.Fatal("find contract", found, err)
	}
	if found, err := s.FindPlayers(ctx, "first", "sx100%", 5); err != nil || len(found) != 0 {
		t.Fatal("wildcard not escaped", found, err)
	}
	if names, err := s.Aliases(ctx, "first", boss, 5); err != nil || len(names) != 1 {
		t.Fatal("alias contract", names, err)
	}
	// Reports.
	report := Report{ServerID: "first", ReporterID: boss, ReporterName: "Boss", TargetID: target, TargetName: "Target", Reason: "aim 日本語"}
	if n, err := s.AddReport(ctx, report, 0, now); err != nil || n != 1 {
		t.Fatal("report contract", n, err)
	}
	if _, err = s.AddReport(ctx, report, 0, now); !errors.Is(err, ErrReportRefused) {
		t.Fatal("repeated report accepted", err)
	}
	page, err := s.Reports(ctx, owner, "first", true, 1, 10)
	if err != nil || page.Total != 1 || page.Items[0].Reason != "aim 日本語" {
		t.Fatal("report list contract", page, err)
	}
	must(s.ClearReport(ctx, owner, page.Items[0].ID, now))
	if err = s.ClearReport(ctx, owner, page.Items[0].ID, now); !errors.Is(err, ErrPenaltyConflict) {
		t.Fatal("report cleared twice", err)
	}
	// Commands are claimed once and never replayed.
	command := ChatCommand{EventID: "chat-contract", ServerID: "first", PlayerID: boss, Name: "Boss", Command: "whoami", State: "running", CreatedAt: now}
	if ok, err := s.ClaimChatCommand(ctx, command); err != nil || !ok {
		t.Fatal("claim contract", ok, err)
	}
	if ok, err := s.ClaimChatCommand(ctx, command); err != nil || ok {
		t.Fatal("command claimed twice", ok, err)
	}
	must(s.RecoverChatCommands(ctx))
	must(s.FinishChatCommand(ctx, command.EventID, "done", "", now))
	if log, err := s.ChatCommands(ctx, owner, "first", 1, 10); err != nil || log.Total != 1 || log.Items[0].State != "uncertain" {
		t.Fatal("command history contract", log, err)
	}
	// Mutes are delivered once per connection and undone after they end.
	for _, q := range []string{`UPDATE player_sessions SET end_reason='' WHERE player_id='` + target + `'`, `UPDATE player_session_sources SET last_observed_at=9000000000000 WHERE server_id='first'`} {
		_, err = s.DB.ExecContext(ctx, q)
		must(err)
	}
	mute, actions, err := s.CreateRankedPenalty(ctx, actor, PenaltyRequest{PlayerID: target, ServerID: "first", Kind: PenaltyTempMute, DurationMinutes: 5, Reason: "Contract", Confirm: true}, now)
	if err != nil || len(actions) != 1 || mute.ActorName != "Boss" {
		t.Fatal("ranked mute contract", mute, actions, err)
	}
	must(s.FinishDelivery(ctx, actions[0], "failed", "fixture", now))
	if claimed, err := s.ClaimMutedSessions(ctx, now+60000, 5); err != nil || len(claimed) != 1 {
		t.Fatal("mute claim contract", claimed, err)
	}
	must(s.FinishDelivery(ctx, actions[0], "sent", "", now+60000))
	if claimed, err := s.ClaimMutedSessions(ctx, now+120000, 5); err != nil || len(claimed) != 0 {
		t.Fatal("answered mute repeated", claimed, err)
	}
	if ended, err := s.ClaimMuteReleases(ctx, now+120000, 5); err != nil || len(ended) != 0 {
		t.Fatal("standing mute released", ended, err)
	}
	if n, err := s.LiftRankedPenalties(ctx, actor, "first", target, "Over", now+130000, PenaltyMute, PenaltyTempMute); err != nil || n != 1 {
		t.Fatal("ranked lift contract", n, err)
	}
	ended, err := s.ClaimMuteReleases(ctx, now+140000, 5)
	if err != nil || len(ended) != 1 {
		t.Fatal("release contract", ended, err)
	}
	must(s.FinishMuteRelease(ctx, ended[0], true, now+140000, time.Minute))
	if history, err := s.Penalties(ctx, owner, "first", target, PenaltyTempMute, false, 1, 10, now+140000); err != nil || history.Total != 1 || history.Items[0].Delivery.State != "released" || history.Items[0].LiftedName != "Boss" {
		t.Fatal("mute history contract", history, err)
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE player_sessions SET end_reason='quit' WHERE end_reason=''`)
	must(err)
	_, err = s.DB.ExecContext(ctx, `DELETE FROM account_players`)
	must(err)
}
