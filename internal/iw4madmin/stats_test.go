package iw4madmin

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// statFixture gives "Reformed" (client 4) figures on both servers. Every hit is
// booked once in each kind of row, as IW4MAdmin does.
func statFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	exec(`CREATE TABLE EFClientStatistics(ClientId INTEGER,ServerId INTEGER,Kills INTEGER,Deaths INTEGER,UpdatedAt TEXT)`)
	exec(`CREATE TABLE EFClientHitStatistics(ClientId INTEGER,ServerId INTEGER,HitLocationId INTEGER,MeansOfDeathId INTEGER,WeaponId INTEGER,WeaponAttachmentComboId INTEGER,HitCount INTEGER,KillCount INTEGER,DeathCount INTEGER,DamageInflicted INTEGER,CreatedDateTime TEXT)`)
	exec(`CREATE TABLE EFHitLocations(HitLocationId INTEGER,Name TEXT)`)
	exec(`CREATE TABLE EFMeansOfDeath(MeansOfDeathId INTEGER,Name TEXT)`)
	exec(`CREATE TABLE EFWeapons(WeaponId INTEGER,Name TEXT)`)
	exec(`CREATE TABLE EFWeaponAttachments(WeaponAttachmentId INTEGER,Name TEXT)`)
	exec(`CREATE TABLE EFWeaponAttachmentCombos(WeaponAttachmentComboId INTEGER,Attachment1Id INTEGER,Attachment2Id INTEGER,Attachment3Id INTEGER)`)
	exec(`INSERT INTO EFHitLocations VALUES(1,'none'),(2,'head')`)
	exec(`INSERT INTO EFMeansOfDeath VALUES(1,'MOD_FALLING'),(2,'MOD_HEAD_SHOT'),(3,'MOD_MELEE'),(4,'MOD_RIFLE_BULLET')`)
	exec(`INSERT INTO EFWeapons VALUES(1,'none'),(2,'ak47'),(3,'destructible')`)
	exec(`INSERT INTO EFWeaponAttachments VALUES(1,'fmj'),(2,'silencer'),(3,'car')`)
	exec(`INSERT INTO EFWeaponAttachmentCombos VALUES(1,1,2,NULL),(2,3,NULL,NULL)`)
	exec(`INSERT INTO EFClientStatistics VALUES(4,10,10,6,?),(4,20,3,1,NULL),(7,10,5,5,NULL),(5,10,0,0,NULL)`, stamp(day))
	hit := func(server, location, cause, weapon, combo any, hits, kills, deaths, damage int) {
		exec(`INSERT INTO EFClientHitStatistics VALUES(4,?,?,?,?,?,?,?,?,?,?)`, server, location, cause, weapon, combo, hits, kills, deaths, damage, stamp(50*day))
	}
	hit(nil, nil, nil, nil, nil, 99, 99, 99, 9999) // all servers together
	hit(10, nil, nil, nil, nil, 25, 11, 6, 1100)
	hit(10, 1, nil, nil, nil, 5, 1, 0, 100)
	hit(10, 2, nil, nil, nil, 20, 10, 6, 1000)
	hit(10, nil, 1, nil, nil, 5, 1, 0, 100)
	hit(10, nil, 2, nil, nil, 6, 4, 0, 400)
	hit(10, nil, 3, nil, nil, 2, 2, 0, 200)
	hit(10, nil, 4, nil, nil, 12, 4, 6, 400)
	hit(10, nil, nil, 1, nil, 5, 1, 0, 100)
	hit(10, nil, nil, 2, nil, 19, 9, 6, 900)
	hit(10, nil, nil, 2, 1, 12, 5, 6, 500)
	hit(10, nil, nil, 3, nil, 1, 1, 0, 100)
	hit(10, nil, nil, 3, 2, 1, 1, 0, 100)
}

func TestStatisticsKeepIW4MAdminTotals(t *testing.T) {
	db, path := fixture(t)
	statFixture(t, db)
	s := destination(t)
	plan, left := load(t, s, path, nil)
	if len(plan.Stats) != 1 || left.StatsNoServer != 1 || left.StatsSkipped != 1 || left.StatsEmpty != 1 {
		t.Fatal(plan.Stats, left)
	}
	v := plan.Stats[0]
	if got := fmt.Sprint(v.Kills, v.Deaths, v.Suicides, v.Headshots, v.Melee, v.Hits, v.Damage); got != "10 6 1 4 2 20 1000" || v.FirstAt != now.Add(-50*day).UnixMilli() || v.LastAt != now.Add(-day).UnixMilli() {
		t.Fatal(got, v)
	}
	if got := fmt.Sprint(v.Weapons, v.Locations); got != "[{ak47_fmj_silencer_mp 5 6 12 500} {destructible_car 1 0 1 100} {ak47_mp 4 0 7 400}] [{head 20 1000}]" {
		t.Fatal(got)
	}
	// Two IW4MAdmin entries of one server add up.
	plan, _ = load(t, s, path, Mapping{20: "one"})
	if len(plan.Stats) != 1 || plan.Stats[0].Kills != 13 || plan.StatServers[0].Sources != "10 20" {
		t.Fatal(plan.Stats, plan.StatServers)
	}
}

func TestStatisticsAreNeverCountedTwice(t *testing.T) {
	db, path := fixture(t)
	statFixture(t, db)
	ctx := context.Background()
	player := identity.ID("iw4x", "1122334455667704")
	var copied int64
	own := func(s *database.Store, kills int, first, last int64) {
		t.Helper()
		if _, err := s.DB.Exec(`INSERT INTO player_stats(server_id,player_id,guid,name,kills,deaths,best_streak,matches,first_at,last_at) VALUES('one',?,'1122334455667704','Reformed',?,1,2,1,?,?) ON CONFLICT(server_id,player_id) DO UPDATE SET kills=excluded.kills,last_at=excluded.last_at`, player, kills, first, last); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO player_weapon_stats(server_id,player_id,weapon,kills,headshots,hits) VALUES('one',?,'ak47_mp',?,1,?) ON CONFLICT DO UPDATE SET kills=excluded.kills`, player, kills, kills); err != nil {
			t.Fatal(err)
		}
	}
	run := func(s *database.Store) database.ImportReport {
		t.Helper()
		plan, _ := load(t, s, path, nil)
		copied = plan.StatServers[0].CopiedAt
		report, err := s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	shown := func(s *database.Store) database.PlayerStats {
		t.Helper()
		v, err := s.PlayerStats(ctx, database.StatScope{Actor: "boss"}, player)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	open := func() *database.Store {
		s := destination(t)
		if _, err := s.DB.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES('boss','boss','x','owner',1)`); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Nothing counted here yet: IW4MAdmin's totals, then HiveOps adds its own.
	s := open()
	if r := run(s); r.Stats != 1 || r.StatKills != 10 || len(r.StatsTakenOut)+len(r.StatsLeftOut) != 0 {
		t.Fatal(r)
	}
	if v := shown(s); !v.Found || v.Kills != 10 || v.BestStreak != 0 || v.ImportedUntil != copied || len(v.Servers) != 1 || v.Weapons[0].Headshots != nil || v.Locations[0].Hits != 20 {
		t.Fatal(v)
	}
	own(s, 7, copied+int64(day/time.Millisecond), copied+int64(2*day/time.Millisecond))
	if r := run(s); r.Stats != 0 || r.StatsKnown != 1 || r.Changes() {
		t.Fatal("the same copy again", r)
	}
	if v := shown(s); v.Kills != 17 || v.BestStreak != 2 || len(v.Servers) != 1 || v.Weapons[0].Weapon != "ak47_mp" || v.Weapons[0].Kills != 11 || v.Weapons[0].Headshots != nil {
		t.Fatal(v)
	}
	board, err := s.Leaderboard(ctx, database.StatScope{Actor: "boss"}, "kills", false, "", 1, 10)
	if err != nil || board.Total != 1 || board.Items[0].Kills != 17 {
		t.Fatal(board, err)
	}

	// Both followed the server: the sum is what IW4MAdmin shows, also with a newer copy.
	s = open()
	own(s, 3, copied-int64(2*day/time.Millisecond), copied+1000)
	if r := run(s); r.Stats != 1 || len(r.StatsTakenOut) != 1 {
		t.Fatal(r)
	}
	if v := shown(s); v.Kills != 10 || v.Weapons[1].Kills != 4 {
		t.Fatal(v.Kills, v.Weapons)
	}
	if _, err := db.Exec(`UPDATE EFClientStatistics SET Kills=14 WHERE ClientId=4 AND ServerId=10`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE EFClients SET LastConnection=? WHERE ClientId=4`, stamp(time.Hour)); err != nil {
		t.Fatal(err)
	}
	own(s, 5, 0, copied+2000)
	if r := run(s); r.Stats != 1 {
		t.Fatal(r)
	}
	if v := shown(s); v.Kills != 14 {
		t.Fatal(v.Kills)
	}

	// Kills that were read but not counted yet would come on top later.
	s = open()
	for _, query := range []string{
		`INSERT INTO ingestion_sources(id,server_id,position,anchor) VALUES('s','one',0,'')`,
		`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES('e','one','s',0,'PlayerKill','{}',1)`,
		`INSERT INTO event_outbox(event_id) VALUES('e')`,
	} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if r := run(s); r.Stats != 0 || len(r.StatsWaiting) != 1 {
		t.Fatal(r)
	}

	// HiveOps went on long after the copy, or started after it with an unknown log.
	for _, times := range [][2]int64{{copied - 1000, copied + int64(day/time.Millisecond)}, {copied + 1000, copied + 2000}} {
		s = open()
		own(s, 3, times[0], times[1])
		if r := run(s); r.Stats != 0 || len(r.StatsLeftOut) != 1 {
			t.Fatal(times, r)
		}
		if v := shown(s); v.Kills != 3 {
			t.Fatal(v.Kills)
		}
	}
}
