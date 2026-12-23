package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// Runs on every provider after the other contracts and reuses their owner and server.
func checkImportContract(t *testing.T, s *Store) {
	t.Helper()
	ctx, now := context.Background(), time.Now().UnixMilli()
	const guid = "00000000feedbeef"
	player := identity.ID("iw4x", guid)
	plan := ImportPlan{
		Players:   []ImportedPlayer{{GUID: guid, Name: "Importé 日本", Rank: RankModerator, FirstAt: 1000, LastAt: 2000, Names: []ImportedName{{"first", "Before", 1000}, {"first", "Importé 日本", 2000}}}},
		Penalties: []ImportedPenalty{{ID: "import-contract-ban", GUID: guid, Name: "Importé 日本", Kind: PenaltyBan, Reason: "café", ActorID: ImportActor, ActorName: "IW4MAdmin", CreatedAt: 1500}},
		Servers:   []ImportedServer{{ID: ImportedServerPrefix + "7", Name: "Elsewhere"}, {ID: ImportedServerPrefix + "8", Name: "Old name", PairedWith: "first"}},
		Chat: []ImportedChat{
			{ID: "import-contract-chat-1", GUID: guid, ServerID: "first", Message: "héllo wörld", At: 1600, Position: 1},
			{ID: "import-contract-chat-2", GUID: guid, ServerID: ImportedServerPrefix + "7", Message: "hello elsewhere", At: 1700, Position: 2},
			{ID: "import-contract-chat-3", GUID: guid, ServerID: ImportedServerPrefix + "7", Message: "hello again", At: 1700, Position: 3},
			{ID: "import-contract-chat-4", GUID: guid, ServerID: "first", Message: "read twice", At: 1_000_000, Position: 4},
		},
		Notes: []ImportedNote{{ID: "import-contract-note", GUID: guid, Note: "careful", AuthorID: ImportActor, AuthorName: "IW4MAdmin", CreatedAt: 1500}},
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO community_activity(id,server_id,kind,player_id,name,message,observed_at) VALUES (?,?,'chat',?,?,?,?)`), "import-contract-read", "first", player, "Importé 日本", "read twice", 1_020_000); err != nil {
		t.Fatal(err)
	}
	plan.Stats = []ImportedStats{{GUID: guid, ServerID: "first", Name: "Importé 日本", Kills: 5000, Deaths: 10, Hits: 9000, Damage: 3_000_000_000, FirstAt: 1000, LastAt: 2000, Weapons: []ImportedWeapon{{Weapon: "ak47_mp", Kills: 4000}}, Locations: []ImportedHit{{Location: "head", Hits: 7}}}}
	plan.StatServers = []ImportedStatServer{{ServerID: "first", Sources: "8", CopiedAt: now}}
	preview, err := s.ImportIW4MAdmin(ctx, plan, false, now)
	if err != nil || preview.Names != 2 || len(preview.Standing) != 1 || len(preview.Ranks) != 1 || preview.Notes != 1 || preview.Chat != 3 || preview.ChatRead != 1 {
		t.Fatal("import preview contract", preview, err)
	}
	if held, err := s.PlayerRank(ctx, "first", player); err != nil || held.Level != 0 {
		t.Fatal("import preview wrote a rank", held, err)
	}
	if report, err := s.ImportIW4MAdmin(ctx, plan, true, now); err != nil || !report.Changes() {
		t.Fatal("import contract", report, err)
	}
	if report, err := s.ImportIW4MAdmin(ctx, plan, true, now); err != nil || report.Changes() {
		t.Fatal("import repeat contract", report, err)
	}
	if held, err := s.PlayerRank(ctx, "first", player); err != nil || held.Level != RankModerator {
		t.Fatal("imported rank contract", held, err)
	}
	if p, found, err := s.StandingPenalty(ctx, "first", player, PenaltyBan, now); err != nil || !found || p.Reason != "café" {
		t.Fatal("imported ban contract", p, found, err)
	}
	owner := User{ID: "penalty-owner", Username: "penalty-owner", Role: "owner"}
	if notes, err := s.PlayerNotes(ctx, owner, player); err != nil || len(notes) != 1 {
		t.Fatal("an owner sees notes before the player joins", notes, err)
	}
	chat := func(actor string, f ChatFilter) (list []string) {
		t.Helper()
		page, err := s.SearchChat(ctx, actor, f, 1, 25)
		if err != nil || int(page.Total) != len(page.Items) {
			t.Fatal("chat search", page.Total, len(page.Items), err)
		}
		for _, m := range page.Items {
			if !m.Imported || m.PlayerID != player || m.Name != "Importé 日本" {
				t.Fatal("imported message", m)
			}
			list = append(list, m.ServerName+"/"+m.ServerID+": "+m.Message)
		}
		return list
	}
	first, err := s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name := first[slices.IndexFunc(first, func(v Server) bool { return v.ID == "first" })].Name
	if got := chat(owner.ID, ChatFilter{PlayerID: player, To: 5000}); !slices.Equal(got, []string{"Elsewhere/: hello again", "Elsewhere/: hello elsewhere", name + "/first: héllo wörld"}) {
		t.Fatal("imported chat contract", got)
	}
	if got := chat(owner.ID, ChatFilter{PlayerID: player, ServerID: "first", Text: "WORLD", To: 5000}); len(got) > 1 {
		t.Fatal("chat filter contract", got)
	}
	if got := chat("scoped-staff", ChatFilter{PlayerID: player, To: 5000}); len(got) != 1 {
		t.Fatal("chat without a server shown before the player was seen", got)
	}
	if around, err := s.ChatAroundMessage(ctx, owner.ID, "import-contract-chat-2"); err != nil || around.ServerID != "" || around.ServerName != "Elsewhere" || len(around.Messages) != 2 || around.Messages[1].Message != "hello again" {
		t.Fatal("chat around contract", around, err)
	}
	if profile, err := s.ScopedPlayerProfile(ctx, owner.ID, "", player); err != nil || profile.Player.GUID != guid || len(profile.Aliases) != 1 || len(profile.Servers) != 0 {
		t.Fatal("imported profile contract", profile, err)
	}
	if _, err := s.ScopedPlayerProfile(ctx, "scoped-staff", "", player); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("imported profile shown to other staff", err)
	}
	var event string
	var sequence int64
	if err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT e.id,o.sequence FROM events e JOIN event_outbox o ON o.event_id=e.id WHERE e.kind=? AND e.ingested_at=2000`), ImportedNameEvent).Scan(&event, &sequence); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = s.RecordPlayerObservations(ctx, tx, event, "first", "iw4x", ImportedNameEvent, map[string]string{"guid": guid, "name": "Importé 日本"}, 2000, sequence); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.PlayerNotes(ctx, owner, player); err != nil || len(notes) != 1 || notes[0].ServerID != "" {
		t.Fatal("imported note contract", notes, err)
	}
	if notes, err := s.PlayerNotes(ctx, User{ID: "scoped-staff"}, player); err != nil || len(notes) != 0 {
		t.Fatal("imported note shown to staff who cannot moderate", notes, err)
	}
	if got := chat("scoped-staff", ChatFilter{PlayerID: player, To: 5000}); len(got) != 3 {
		t.Fatal("chat without a server after the player was seen", got)
	}
	if v, err := s.PlayerStats(ctx, StatScope{Actor: owner.ID}, player); err != nil || !v.Found || v.Kills != 5000 || v.Damage != 3_000_000_000 || v.ImportedUntil != now || len(v.Weapons) != 1 || len(v.Locations) != 1 || len(v.Servers) != 1 {
		t.Fatal("imported statistics contract", v, err)
	}
	// The public page of somebody known only from the import follows the publication.
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, s.Bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO imported_player_stats(server_id,player_id,guid,name,kills,deaths,suicides,headshots,melee,damage,hits,first_at,last_at,payload) VALUES (?,?,?,?,1,0,0,0,0,0,0,1000,2000,?)`, "first", "only-imported", "abc", "Importé", "{}")
	if _, err := s.PublicPlayer(ctx, "only-imported"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("an unpublished server shows imported players", err)
	}
	exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES (?,1,0,0,1,0)`, "first")
	if p, err := s.PublicPlayer(ctx, "only-imported"); err != nil || p != (PublicPlayer{"only-imported", "iw4x", "Importé", 1000, 2000, 0}) {
		t.Fatal("imported player is not public", p, err)
	}
	exec(`DELETE FROM server_publication WHERE server_id=?`, "first")
	exec(`DELETE FROM imported_player_stats WHERE player_id=?`, "only-imported")
	if v, err := s.Leaderboard(ctx, StatScope{Actor: owner.ID}, "kills", false, "", 1, 10); err != nil || len(v.Items) == 0 || v.Items[0].ID != player || v.Items[0].Kills != 5000 {
		t.Fatal("imported leaderboard contract", v, err)
	}
	// Pairing the other server later moves its chat there.
	plan.Servers[0].PairedWith = "first"
	plan.Chat[1].ServerID, plan.Chat[2].ServerID = "first", "first"
	if report, err := s.ImportIW4MAdmin(ctx, plan, true, now); err != nil || report.ChatMoved != 2 || report.Chat != 0 {
		t.Fatal("late pairing contract", report, err)
	}
	if got := chat(owner.ID, ChatFilter{ServerID: "first", PlayerID: player, To: 5000}); len(got) != 3 {
		t.Fatal("moved chat", got)
	}
	if err = s.RemoveNote(ctx, owner, "import-contract-note", now); err != nil {
		t.Fatal("remove imported note", err)
	}
	if err = s.LiftPenalty(ctx, owner, "import-contract-ban", "contract", now); err != nil {
		t.Fatal("lift imported ban", err)
	}
	if report, err := s.ImportIW4MAdmin(ctx, plan, true, now); err != nil || report.Changes() || report.KeptLifted != 1 {
		t.Fatal("import undid a decision", report, err)
	}
}
