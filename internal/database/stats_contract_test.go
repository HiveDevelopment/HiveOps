package database

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

type statFeed struct {
	t  *testing.T
	s  *Store
	n  int
	at int64
}

// add stores raw lines the way ingestion does, without the parsed fields that
// the projector must not depend on.
func (f *statFeed) add(server, source string, lines ...string) {
	f.t.Helper()
	ctx := context.Background()
	cp, err := f.s.Source(ctx, source, server)
	if err != nil {
		f.t.Fatal(err)
	}
	next, rows := cp, []Event{}
	for _, line := range lines {
		f.n++
		f.at += 1000
		kind := "Unparsed"
		_, body, _ := strings.Cut(line, " ")
		for prefix, k := range map[string]string{"K;": "PlayerKill", "HIVEOPS;": "ScriptReport", "InitGame": "MatchStarted", "ExitLevel": "MatchEnded"} {
			if strings.HasPrefix(body, prefix) {
				kind = k
			}
		}
		rows = append(rows, Event{ID: fmt.Sprintf("stats-%s-%d", source, f.n), ServerID: server, SourceID: source, Position: next.Position, Kind: kind, Payload: `{"raw_base64":"` + base64.StdEncoding.EncodeToString([]byte(line)) + `"}`, IngestedAt: f.at})
		next.Position++
	}
	if err := f.s.AppendEvents(ctx, cp, next, rows); err != nil {
		f.t.Fatal(err)
	}
}

func (f *statFeed) project() {
	f.t.Helper()
	for {
		n, err := f.s.ProjectStats(context.Background())
		if err != nil {
			f.t.Fatal("statistics projection", err)
		}
		if n == 0 {
			return
		}
	}
}

func fight(kind, victim, attacker, weapon, damage, means, location string) string {
	team := map[string]string{"stat-a": "allies", "stat-c": "allies", "stat-b": "axis", "": "world"}
	return fmt.Sprintf("1:00 %s;%s;1;%s;Name %s;%s;2;%s;Name %s;%s;%s;%s;%s", kind, victim, team[victim], victim, attacker, team[attacker], attacker, weapon, damage, means, location)
}

func checkStatsContract(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"stats-one", "stats-two"} {
		_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,28960,'iw4x',1)`), id, "Stats "+id, id)
		must(err)
	}
	log := Stream{ID: "stats-log", ServerID: "stats-one", SourceID: streamSource("stats-log", 1), FileIdentity: "a", Generation: 1}
	must(s.AdvanceStream(ctx, Stream{}, log, nil))
	feed := &statFeed{t: t, s: s, at: 5_000_000}
	bullet, a, b, c := "MOD_RIFLE_BULLET", identity.ID("iw4x", "stat-a"), identity.ID("iw4x", "stat-b"), identity.ID("iw4x", "stat-c")
	feed.add("stats-one", log.SourceID,
		`0:00 InitGame: \g_gametype\sd\mapname\mp_rust`,
		"0:01 HIVEOPS;S;1;M;token1;mp_rust;sd",
		fight("D", "stat-b", "stat-a", "ak47_reflex_mp", "40", bullet, "torso_upper"),
		fight("K", "stat-b", "stat-a", "ak47_reflex_mp", "60", "MOD_HEAD_SHOT", "head"),
		// A second round of the same match keeps the streak going.
		`0:00 InitGame: \g_gametype\sd\mapname\mp_rust`,
		"0:01 HIVEOPS;S;1;M;token1;mp_rust;sd",
		fight("K", "stat-b", "stat-a", "ak47_reflex_mp", "100", "MOD_MELEE", "none"),
		fight("K", "stat-c", "stat-a", "ak47_reflex_mp", "100", bullet, "head"), // a teammate
		fight("K", "stat-a", "stat-a", "frag_grenade_mp", "100", "MOD_SUICIDE", "none"),
		fight("K", "stat-a", "", "none", "100", "MOD_FALLING", "none"),
		fight("K", "stat-a", "stat-b", "nuke_mp", "999999", "MOD_EXPLOSIVE", "none"),
		"1:01 K;too;few;fields",
		"1:02 HIVEOPS;S;1;F;stat-a;ak47_reflex_mp;150;60",
		"1:02 HIVEOPS;S;1;U;stat-a;uav",
		"1:03 HIVEOPS;S;1;R;stat-a;win", "1:03 HIVEOPS;S;1;R;stat-a;win", "1:03 HIVEOPS;S;1;R;stat-b;loss", "1:03 HIVEOPS;S;1;R;stat-c;nonsense",
		"1:04 ExitLevel: executed",
		`0:00 InitGame: \g_gametype\sd\mapname\mp_rust`,
	)
	// Imports are never counted.
	feed.add("stats-one", "stats-import", fight("K", "stat-b", "stat-a", "ak47_mp", "100", bullet, "head"))
	feed.project()
	// The next generation of the file continues the match.
	rotated := log
	rotated.SourceID, rotated.Generation = streamSource("stats-log", 2), 2
	must(s.AdvanceStream(ctx, log, rotated, &Event{ID: "stats-boundary", ServerID: "stats-one", SourceID: rotated.SourceID, Position: -1, Kind: "LogStreamReset", Payload: `{"previous_source_id":"` + log.SourceID + `"}`, IngestedAt: feed.at}))
	feed.add("stats-one", rotated.SourceID, fight("K", "stat-b", "stat-a", "ak47_reflex_mp", "100", bullet, "head"))
	feed.project()

	owner := StatScope{Actor: "test-owner", ServerID: "stats-one"}
	v, err := s.PlayerStats(ctx, owner, a)
	must(err)
	if !v.Found || v.Kills != 3 || v.Deaths != 3 || v.Suicides != 2 || v.BestStreak != 2 || v.Headshots != 1 || v.Melee != 1 || v.Hits != 4 || v.Damage != 300 || v.Matches != 2 || v.KD != 1 {
		t.Fatalf("totals %+v", v)
	}
	if v.Wins == nil || *v.Wins != 1 || *v.Losses != 0 || v.Accuracy == nil || *v.Accuracy != 40 || *v.Shots != 150 {
		t.Fatalf("results %+v", v)
	}
	if len(v.Weapons) != 1 || v.Weapons[0].Weapon != "ak47_reflex_mp" || v.Weapons[0].Kills != 3 || v.Weapons[0].Hits != 4 || len(v.Locations) != 2 || v.Locations[0].Location != "head" || v.Locations[0].Hits != 2 || len(v.Killstreaks) != 1 || v.Killstreaks[0].Used != 1 {
		// The nuke that killed this player is listed with what killed them.
		if len(v.Weapons) != 2 || v.Weapons[1].Weapon != "nuke_mp" || v.Weapons[1].KilledBy != 1 {
			t.Fatalf("details %+v", v)
		}
	}
	if len(v.Recent) != 2 || v.Recent[0].Kills != 2 || v.Recent[0].Result != "win" || v.Recent[1].Kills != 1 || v.Recent[1].Map != "mp_rust" || v.Recent[1].GameType != "sd" {
		t.Fatalf("matches %+v", v.Recent)
	}
	if len(v.Maps) != 1 || v.Maps[0].BestKills != 2 || v.Maps[0].BestStreak != 2 || v.Maps[0].Matches != 2 || v.Maps[0].Wins != 1 || !v.Maps[0].KillsRecord || !v.Maps[0].StreakRecord {
		t.Fatalf("bests %+v", v.Maps)
	}
	other, err := s.PlayerStats(ctx, owner, b)
	must(err)
	for _, seen := range []PlayerStats{v, other} {
		if len(seen.Ranks) == 0 {
			t.Fatalf("no ranks %+v", seen)
		}
		for _, rank := range seen.Ranks {
			board, err := s.Leaderboard(ctx, owner, rank.Sort, false, "", 1, 100)
			must(err)
			if row := board.Items[rank.Rank-1]; board.Total != seen.Players || row.Kills != seen.Kills || row.Deaths != seen.Deaths || !row.Qualified {
				t.Fatalf("rank %+v of %d is not the leaderboard's %+v", rank, seen.Players, row)
			}
		}
	}
	if other.Damage != 0 || other.Kills != 1 || other.Deaths != 3 || other.Wins == nil || *other.Losses != 1 || other.Accuracy != nil || other.Shots != nil || other.Maps[0].KillsRecord {
		t.Fatalf("missing accuracy must stay empty %+v", other)
	}

	// The statistics file replaces the kills of the same server's game log.
	file := Stream{ID: "stats-file", ServerID: "stats-two", SourceID: streamSource("stats-file", 1), FileIdentity: "b", Generation: 1, Stats: true}
	second := Stream{ID: "stats-log-two", ServerID: "stats-two", SourceID: streamSource("stats-log-two", 1), FileIdentity: "c", Generation: 1}
	must(s.AdvanceStream(ctx, Stream{}, file, nil))
	must(s.AdvanceStream(ctx, Stream{}, second, nil))
	kill := fight("K", "stat-b", "stat-a", "m4_mp", "50", bullet, "neck")
	feed.add("stats-two", file.SourceID, "0:01 HIVEOPS;S;1;M;t;mp_afghan;dm", "0:02 HIVEOPS;S;1;"+strings.TrimPrefix(kill, "1:00 "), kill)
	feed.add("stats-two", second.SourceID, `0:00 InitGame`, kill)
	feed.project()
	v, err = s.PlayerStats(ctx, StatScope{Actor: "test-owner", ServerID: "stats-two"}, a)
	must(err)
	if v.Kills != 1 || len(v.Servers) != 2 || v.Wins != nil || v.Recent[0].Map != "mp_afghan" {
		t.Fatalf("statistics file %+v", v)
	}
	// Long after the script stopped writing, the game log counts again.
	feed.at += 2 * statsFileFresh
	feed.add("stats-two", second.SourceID, kill)
	feed.project()
	if n, err := s.ProjectStats(ctx); err != nil || n != 0 {
		t.Fatal("replay", n, err)
	}

	order := func(sort string, ascending bool) string {
		t.Helper()
		page, err := s.Leaderboard(ctx, StatScope{Actor: "test-owner"}, sort, ascending, "name stat-", 1, 10)
		must(err)
		ids := ""
		for _, r := range page.Items {
			ids += map[string]string{a: "a", b: "b", c: "c"}[r.ID]
		}
		return ids
	}
	for _, v := range []struct {
		sort      string
		ascending bool
		want      string
	}{{"kills", false, "abc"}, {"kills", true, "cba"}, {"deaths", false, "bac"}, {"streak", false, "abc"}, {"kd", false, "abc"}, {"wins", false, "abc"}, {"losses", false, "bac"}, {"accuracy", false, "abc"}, {"accuracy", true, "abc"}} {
		if got := order(v.sort, v.ascending); got != v.want {
			t.Fatal(v, got)
		}
	}
	page, err := s.Leaderboard(ctx, owner, "deaths", false, "STAT-B", 1, 10)
	must(err)
	if page.Total != 1 || page.Items[0].Kills != 1 || page.Items[0].Rank != 2 {
		t.Fatalf("search keeps the rank %+v", page)
	}
	if page, err = s.Leaderboard(ctx, owner, "kills", false, "", 9, 10); err != nil || page.Total != 3 || len(page.Items) != 0 {
		t.Fatal("empty page", page, err)
	}
	if _, err = s.Leaderboard(ctx, owner, "guid", false, "", 1, 10); err == nil {
		t.Fatal("unknown order accepted")
	}

	// Visitors see published servers only, and staff the servers they may view.
	if page, err = s.Leaderboard(ctx, StatScope{}, "kills", false, "name stat-", 1, 10); err != nil || page.Total != 0 {
		t.Fatal("private statistics published", page, err)
	}
	if page, err = s.Leaderboard(ctx, StatScope{Actor: "scoped-staff"}, "kills", false, "name stat-", 1, 10); err != nil || page.Total != 0 {
		t.Fatal("statistics shown without access", page, err)
	}
	must(s.ReplacePublication(ctx, "test-owner", "stats-two", Publication{Published: true, Profiles: true}))
	v, err = s.PlayerStats(ctx, StatScope{}, a)
	must(err)
	if v.Kills != 2 || len(v.Servers) != 1 || len(v.Maps) != 1 {
		t.Fatalf("published statistics %+v", v)
	}
	if v, err = s.PlayerStats(ctx, StatScope{ServerID: "stats-one"}, a); err != nil || v.Found || len(v.Maps)+len(v.Weapons)+len(v.Recent) != 0 {
		t.Fatal("private server leaked", v, err)
	}
	must(s.ReplacePublication(ctx, "test-owner", "stats-two", Publication{Published: true}))
	if v, err = s.PlayerStats(ctx, StatScope{}, a); err != nil || v.Found || len(v.Servers) != 0 {
		t.Fatal("hidden profiles leaked", v, err)
	}
}
