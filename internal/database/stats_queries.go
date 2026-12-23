package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
)

// StatScope says whose statistics may be seen. Without an account only servers
// that publish player profiles count, and with one only those it may view.
type StatScope struct {
	Actor    string
	ServerID string
}

func (s *Store) statWhere(scope StatScope, table string) (string, []any) {
	where, args := `EXISTS(SELECT 1 FROM server_publication pub WHERE pub.server_id=`+table+`.server_id AND pub.published=1 AND pub.profiles=1)`, []any{}
	if scope.Actor != "" {
		where, args = AccessPredicate(table+".server_id"), []any{scope.Actor}
	}
	if scope.ServerID != "" {
		where += " AND " + table + ".server_id=?"
		args = append(args, scope.ServerID)
	}
	return where, args
}

// StatTotals leaves out what no source has reported, so that a missing number is
// never shown as zero.
type StatTotals struct {
	Kills      int64    `json:"kills"`
	Deaths     int64    `json:"deaths"`
	KD         float64  `json:"kd"`
	BestStreak int64    `json:"best_streak"`
	Wins       *int64   `json:"wins"`
	Losses     *int64   `json:"losses"`
	Draws      *int64   `json:"draws"`
	Accuracy   *float64 `json:"accuracy"`
	Matches    int64    `json:"matches"`

	shots, shotHits int64
}

func (t *StatTotals) finish(wins, losses, draws int64) {
	t.KD = float64(t.Kills) / float64(max(t.Deaths, 1))
	if wins+losses+draws > 0 {
		t.Wins, t.Losses, t.Draws = &wins, &losses, &draws
	}
	t.Accuracy = accuracy(t.shots, t.shotHits)
}

func accuracy(shots, hits int64) *float64 {
	if shots <= 0 {
		return nil
	}
	v := min(float64(hits)/float64(shots)*100, 100)
	return &v
}

type LeaderboardRow struct {
	Rank int64  `json:"rank"`
	ID   string `json:"id"`
	Name string `json:"name"`
	StatTotals
	LastAt int64 `json:"last_at"`
	// Qualified is false below the minimum of a ratio.
	Qualified bool `json:"qualified"`
}

// With fewer than these, a ratio says little and is listed after the others.
const (
	LeaderboardMinKills = 10
	LeaderboardMinShots = 100
)

var leaderboardSorts = map[string][2]string{
	"kills":    {"0", "kills"},
	"deaths":   {"0", "deaths"},
	"kd":       {"CASE WHEN kills<10 THEN 1 ELSE 0 END", "kills*100000.0/CASE WHEN deaths>0 THEN deaths ELSE 1 END"},
	"streak":   {"0", "best_streak"},
	"wins":     {"CASE WHEN wins+losses+draws>0 THEN 0 ELSE 1 END", "wins"},
	"losses":   {"CASE WHEN wins+losses+draws>0 THEN 0 ELSE 1 END", "losses"},
	"accuracy": {"CASE WHEN shots>=100 THEN 0 WHEN shots>0 THEN 1 ELSE 2 END", "shot_hits*100000.0/CASE WHEN shots>0 THEN shots ELSE 1 END"},
}

func LeaderboardSort(v string) bool { _, ok := leaderboardSorts[v]; return ok }

const statSums = `SUM(t.kills) AS kills,SUM(t.deaths) AS deaths,MAX(t.best_streak) AS best_streak,SUM(t.wins) AS wins,SUM(t.losses) AS losses,SUM(t.draws) AS draws,SUM(t.matches) AS matches,SUM(t.shots) AS shots,SUM(t.shot_hits) AS shot_hits`

// Leaderboard ranks every visible player before searching, so a found player
// keeps the place they have in the whole list.
func (s *Store) Leaderboard(ctx context.Context, scope StatScope, sort string, ascending bool, search string, page, size int) (DirectoryPage[LeaderboardRow], error) {
	p, err := directoryPage[LeaderboardRow](page, size, 100)
	if err != nil {
		return p, err
	}
	order, ok := leaderboardSorts[sort]
	if !ok {
		return p, errors.New("invalid leaderboard order")
	}
	if err = s.statsReady(ctx); err != nil {
		return p, err
	}
	direction := " DESC"
	if ascending {
		direction = " ASC"
	}
	where, args := s.statWhere(scope, "t")
	match := ""
	search = strings.ToLower(strings.TrimSpace(search))
	if search != "" {
		match = ` WHERE LOWER(name) LIKE ? ESCAPE '!'`
		args = append(args, "%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)+"%")
	}
	args = append(args, size, (page-1)*size)
	rows, err := s.DB.QueryContext(ctx, s.Bind(`WITH visible AS (SELECT t.*,ROW_NUMBER() OVER (PARTITION BY t.player_id ORDER BY t.last_at DESC,t.server_id) AS newest FROM player_stats t WHERE `+where+s.withoutBots("t.guid")+`),`+
		`totals AS (SELECT t.player_id,MAX(CASE WHEN t.newest=1 THEN CASE WHEN t.name=t.guid THEN 'Unnamed player' ELSE t.name END END) AS name,`+statSums+`,MAX(t.last_at) AS last_at FROM visible t GROUP BY t.player_id),`+
		`ranked AS (SELECT totals.*,ROW_NUMBER() OVER (ORDER BY `+order[0]+`,`+order[1]+direction+`,kills DESC,deaths,player_id) AS place FROM totals),`+
		`found AS (SELECT * FROM ranked`+match+`),selected AS (SELECT * FROM found ORDER BY place LIMIT ? OFFSET ?) `+
		`SELECT c.n,x.place,x.player_id,x.name,x.kills,x.deaths,x.best_streak,x.wins,x.losses,x.draws,x.matches,x.shots,x.shot_hits,x.last_at FROM (SELECT COUNT(*) AS n FROM found) c LEFT JOIN selected x ON 1=1 ORDER BY x.place`), args...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name sql.NullString
		var n [11]sql.NullInt64
		if err := rows.Scan(&p.Total, &n[0], &id, &name, &n[1], &n[2], &n[3], &n[4], &n[5], &n[6], &n[7], &n[8], &n[9], &n[10]); err != nil {
			return p, err
		}
		if !id.Valid {
			continue
		}
		v := LeaderboardRow{Rank: n[0].Int64, ID: id.String, Name: name.String, LastAt: n[10].Int64, StatTotals: StatTotals{Kills: n[1].Int64, Deaths: n[2].Int64, BestStreak: n[3].Int64, Matches: n[7].Int64, shots: n[8].Int64, shotHits: n[9].Int64}}
		v.finish(n[4].Int64, n[5].Int64, n[6].Int64)
		v.Qualified = (sort != "kd" || v.Kills >= LeaderboardMinKills) && (sort != "accuracy" || v.shots >= LeaderboardMinShots)
		p.Items = append(p.Items, v)
	}
	return finishDirectoryPage(p), rows.Err()
}

// PlayerRank is a place on the leaderboard among everybody the viewer may see.
type PlayerRank struct {
	Sort string `json:"sort"`
	Rank int64  `json:"rank"`
}

var rankedSorts = []string{"kills", "kd", "streak", "wins", "accuracy"}

// ranks uses the order of the leaderboard, so both show the same place. Figures
// that are missing, zero or below the minimum have none.
func (s *Store) ranks(ctx context.Context, tx *sql.Tx, scope StatScope, player string, v *PlayerStats) error {
	where, args := s.statWhere(scope, "t")
	places := ""
	for i, sort := range rankedSorts {
		order := leaderboardSorts[sort]
		places += `,ROW_NUMBER() OVER (ORDER BY ` + order[0] + `,` + order[1] + ` DESC,kills DESC,deaths,player_id) AS place_` + rankedSorts[i]
	}
	var n [5]int64
	err := tx.QueryRowContext(ctx, s.Bind(`WITH totals AS (SELECT t.player_id,`+statSums+` FROM player_stats t WHERE `+where+s.withoutBots("t.guid")+` GROUP BY t.player_id),`+
		`ranked AS (SELECT player_id,COUNT(*) OVER () AS everybody`+places+` FROM totals) SELECT everybody,place_kills,place_kd,place_streak,place_wins,place_accuracy FROM ranked WHERE player_id=?`), append(args, player)...).
		Scan(&v.Players, &n[0], &n[1], &n[2], &n[3], &n[4])
	if err != nil {
		return err
	}
	shown := []bool{v.Kills > 0, v.Kills >= LeaderboardMinKills, v.BestStreak > 0, v.Wins != nil && *v.Wins > 0, v.shots >= LeaderboardMinShots && v.shotHits > 0}
	for i, sort := range rankedSorts {
		if shown[i] {
			v.Ranks = append(v.Ranks, PlayerRank{sort, n[i]})
		}
	}
	return nil
}

type WeaponStat struct {
	Weapon    string   `json:"weapon"`
	Kills     int64    `json:"kills"`
	KilledBy  int64    `json:"killed_by"`
	Headshots int64    `json:"headshots"`
	Hits      int64    `json:"hits"`
	Damage    int64    `json:"damage"`
	Shots     *int64   `json:"shots"`
	Accuracy  *float64 `json:"accuracy"`
}
type HitStat struct {
	Location string `json:"location"`
	Hits     int64  `json:"hits"`
	Damage   int64  `json:"damage"`
}
type KillstreakStat struct {
	Streak string `json:"streak"`
	Used   int64  `json:"used"`
}
type MatchStat struct {
	Map        string `json:"map"`
	GameType   string `json:"game_type"`
	Kills      int64  `json:"kills"`
	Deaths     int64  `json:"deaths"`
	BestStreak int64  `json:"best_streak"`
	Result     string `json:"result"`
	At         int64  `json:"at"`
}
type MapStat struct {
	Map          string `json:"map"`
	GameType     string `json:"game_type"`
	Matches      int64  `json:"matches"`
	Kills        int64  `json:"kills"`
	Deaths       int64  `json:"deaths"`
	BestKills    int64  `json:"best_kills"`
	BestStreak   int64  `json:"best_streak"`
	Wins         int64  `json:"wins"`
	Losses       int64  `json:"losses"`
	KillsRecord  bool   `json:"kills_record"`
	StreakRecord bool   `json:"streak_record"`
}
type StatServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PlayerStats is one player's statistics within a scope. Found is false when
// there are none, or none that may be seen.
type PlayerStats struct {
	Found bool `json:"found"`
	StatTotals
	Suicides    int64            `json:"suicides"`
	Headshots   int64            `json:"headshots"`
	Melee       int64            `json:"melee"`
	Damage      int64            `json:"damage"`
	Hits        int64            `json:"hits"`
	Shots       *int64           `json:"shots"`
	FirstAt     int64            `json:"first_at"`
	LastAt      int64            `json:"last_at"`
	Servers     []StatServer     `json:"servers"`
	Weapons     []WeaponStat     `json:"weapons"`
	Locations   []HitStat        `json:"locations"`
	Killstreaks []KillstreakStat `json:"killstreaks"`
	Maps        []MapStat        `json:"maps"`
	Recent      []MatchStat      `json:"recent"`
	Players     int64            `json:"players"`
	Ranks       []PlayerRank     `json:"ranks"`
}

func (s *Store) PlayerStats(ctx context.Context, scope StatScope, player string) (PlayerStats, error) {
	v := PlayerStats{Servers: []StatServer{}, Weapons: []WeaponStat{}, Locations: []HitStat{}, Killstreaks: []KillstreakStat{}, Maps: []MapStat{}, Recent: []MatchStat{}, Ranks: []PlayerRank{}}
	if err := s.statsReady(ctx); err != nil {
		return v, err
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	where, args := s.statWhere(scope, "t")
	args = append(args, player)
	where += " AND t.player_id=?"
	var n [16]sql.NullInt64
	into := []any{}
	for i := range n {
		into = append(into, &n[i])
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*),`+statSums+`,SUM(t.suicides),SUM(t.headshots),SUM(t.melee),SUM(t.damage),SUM(t.hits),MIN(t.first_at) FROM player_stats t WHERE `+where+s.withoutBots("t.guid")), args...).Scan(into...); err != nil {
		return v, err
	}
	// Every server with figures stays on offer while one of them is chosen.
	all := scope
	all.ServerID = ""
	allWhere, allArgs := s.statWhere(all, "t")
	err = statRows(ctx, tx, s.Bind(`SELECT g.id,g.name FROM player_stats t JOIN game_servers g ON g.id=t.server_id WHERE `+allWhere+s.withoutBots("t.guid")+` AND t.player_id=? ORDER BY g.name,g.id LIMIT 200`), append(allArgs, player), func(row rowScanner) error {
		var r StatServer
		defer func() { v.Servers = append(v.Servers, r) }()
		return row.Scan(&r.ID, &r.Name)
	})
	if err != nil || n[0].Int64 == 0 {
		return v, err
	}
	v.Found = true
	v.StatTotals = StatTotals{Kills: n[1].Int64, Deaths: n[2].Int64, BestStreak: n[3].Int64, Matches: n[7].Int64, shots: n[8].Int64, shotHits: n[9].Int64}
	v.finish(n[4].Int64, n[5].Int64, n[6].Int64)
	v.Suicides, v.Headshots, v.Melee, v.Damage, v.Hits, v.FirstAt = n[10].Int64, n[11].Int64, n[12].Int64, n[13].Int64, n[14].Int64, n[15].Int64
	if v.shots > 0 {
		v.Shots = &v.shots
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT MAX(t.last_at) FROM player_stats t WHERE `+where), args...).Scan(&v.LastAt); err != nil {
		return v, err
	}
	if err = s.ranks(ctx, tx, scope, player, &v); err != nil {
		return v, err
	}
	err = statRows(ctx, tx, s.Bind(`SELECT t.weapon,SUM(t.kills),SUM(t.killed_by),SUM(t.headshots),SUM(t.hits),SUM(t.damage),SUM(t.shots),SUM(t.shot_hits) FROM player_weapon_stats t WHERE `+where+` GROUP BY t.weapon ORDER BY SUM(t.kills) DESC,SUM(t.hits) DESC,t.weapon LIMIT 500`), args, func(row rowScanner) error {
		var r WeaponStat
		var shots, hits int64
		err := row.Scan(&r.Weapon, &r.Kills, &r.KilledBy, &r.Headshots, &r.Hits, &r.Damage, &shots, &hits)
		if shots > 0 {
			r.Shots = &shots
		}
		r.Accuracy = accuracy(shots, hits)
		v.Weapons = append(v.Weapons, r)
		return err
	})
	if err != nil {
		return v, err
	}
	err = statRows(ctx, tx, s.Bind(`SELECT t.location,SUM(t.hits),SUM(t.damage) FROM player_hit_stats t WHERE `+where+` GROUP BY t.location ORDER BY SUM(t.hits) DESC,t.location LIMIT 64`), args, func(row rowScanner) error {
		var r HitStat
		err := row.Scan(&r.Location, &r.Hits, &r.Damage)
		v.Locations = append(v.Locations, r)
		return err
	})
	if err != nil {
		return v, err
	}
	err = statRows(ctx, tx, s.Bind(`SELECT t.streak,SUM(t.used) FROM player_killstreak_stats t WHERE `+where+` GROUP BY t.streak ORDER BY SUM(t.used) DESC,t.streak LIMIT 64`), args, func(row rowScanner) error {
		var r KillstreakStat
		err := row.Scan(&r.Streak, &r.Used)
		v.Killstreaks = append(v.Killstreaks, r)
		return err
	})
	if err != nil {
		return v, err
	}
	err = statRows(ctx, tx, s.Bind(`SELECT t.map_name,t.game_type,t.kills,t.deaths,t.best_streak,t.result,t.last_at FROM player_match_stats t WHERE `+where+` ORDER BY t.first_sequence DESC LIMIT 30`), args, func(row rowScanner) error {
		var r MatchStat
		err := row.Scan(&r.Map, &r.GameType, &r.Kills, &r.Deaths, &r.BestStreak, &r.Result, &r.At)
		v.Recent = append(v.Recent, r)
		return err
	})
	if err != nil {
		return v, err
	}
	slices.Reverse(v.Recent)
	err = statRows(ctx, tx, s.Bind(`SELECT t.map_name,t.game_type,SUM(t.matches),SUM(t.kills),SUM(t.deaths),MAX(t.best_kills),MAX(t.best_streak),SUM(t.wins),SUM(t.losses) FROM player_map_stats t WHERE `+where+` GROUP BY t.map_name,t.game_type ORDER BY MAX(t.best_kills) DESC,t.map_name,t.game_type LIMIT 500`), args, func(row rowScanner) error {
		var r MapStat
		err := row.Scan(&r.Map, &r.GameType, &r.Matches, &r.Kills, &r.Deaths, &r.BestKills, &r.BestStreak, &r.Wins, &r.Losses)
		v.Maps = append(v.Maps, r)
		return err
	})
	if err != nil {
		return v, err
	}
	return v, s.markRecords(ctx, tx, scope, player, v.Maps)
}

// markRecords compares with everybody the viewer may see, bots left out when the
// website hides them. Players with the same best share the record.
func (s *Store) markRecords(ctx context.Context, tx *sql.Tx, scope StatScope, player string, own []MapStat) error {
	where, args := s.statWhere(scope, "t")
	if s.BotsHidden() {
		where += ` AND NOT EXISTS(SELECT 1 FROM player_stats bot WHERE bot.player_id=t.player_id AND bot.server_id=t.server_id AND LOWER(bot.guid) LIKE 'bot%')`
	}
	index := make(map[[2]string]*MapStat, len(own))
	for i := range own {
		index[[2]string{own[i].Map, own[i].GameType}] = &own[i]
	}
	return statRows(ctx, tx, s.Bind(`SELECT t.map_name,t.game_type,MAX(t.best_kills),MAX(t.best_streak) FROM player_map_stats t WHERE `+where+` AND EXISTS(SELECT 1 FROM player_map_stats mine WHERE mine.player_id=? AND mine.map_name=t.map_name AND mine.game_type=t.game_type) GROUP BY t.map_name,t.game_type`), append(args, player), func(row rowScanner) error {
		var name, gameType string
		var kills, streak int64
		if err := row.Scan(&name, &gameType, &kills, &streak); err != nil {
			return err
		}
		if v := index[[2]string{name, gameType}]; v != nil {
			v.KillsRecord = kills > 0 && v.BestKills == kills
			v.StreakRecord = streak > 0 && v.BestStreak == streak
		}
		return nil
	})
}

func statRows(ctx context.Context, tx *sql.Tx, query string, args []any, each func(rowScanner) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// StatOverview says what the figures in a scope can come from. Results and
// Accuracy are false while no server has reported any.
type StatOverview struct {
	Servers  []StatServer `json:"servers"`
	Results  bool         `json:"has_results"`
	Accuracy bool         `json:"has_accuracy"`
}

func (s *Store) StatOverview(ctx context.Context, scope StatScope) (StatOverview, error) {
	v := StatOverview{Servers: []StatServer{}}
	server := scope.ServerID
	scope.ServerID = ""
	where, args := s.statWhere(scope, "t")
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT g.id,g.name,MAX(t.wins+t.losses+t.draws),MAX(t.shots) FROM player_stats t JOIN game_servers g ON g.id=t.server_id WHERE `+where+s.withoutBots("t.guid")+` GROUP BY g.id,g.name ORDER BY g.name,g.id LIMIT 1000`), args...)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var r StatServer
		var results, shots int64
		if err := rows.Scan(&r.ID, &r.Name, &results, &shots); err != nil {
			return v, err
		}
		v.Servers = append(v.Servers, r)
		if server == "" || server == r.ID {
			v.Results, v.Accuracy = v.Results || results > 0, v.Accuracy || shots > 0
		}
	}
	return v, rows.Err()
}
