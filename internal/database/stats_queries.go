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

var leaderboardSorts = []string{"kills", "deaths", "kd", "streak", "wins", "losses", "accuracy"}

func LeaderboardSort(v string) bool { return slices.Contains(leaderboardSorts, v) }

const statSums = `SUM(t.kills) AS kills,SUM(t.deaths) AS deaths,MAX(t.best_streak) AS best_streak,SUM(t.wins) AS wins,SUM(t.losses) AS losses,SUM(t.draws) AS draws,SUM(t.matches) AS matches,SUM(t.shots) AS shots,SUM(t.shot_hits) AS shot_hits`

// Leaderboard ranks every visible player before searching, so a found player
// keeps the place they have in the whole list.
func (s *Store) Leaderboard(ctx context.Context, scope StatScope, sort string, ascending bool, search string, page, size int) (DirectoryPage[LeaderboardRow], error) {
	p, err := directoryPage[LeaderboardRow](page, size, 100)
	if err != nil {
		return p, err
	}
	if !LeaderboardSort(sort) {
		return p, errors.New("invalid leaderboard order")
	}
	if err = s.statsReady(ctx); err != nil {
		return p, err
	}
	servers, err := s.statServers(ctx, scope)
	if err != nil {
		return p, err
	}
	b, err := s.board(ctx, servers)
	if err != nil {
		return p, err
	}
	o, from := b.order(sort, ascending), int64(page-1)*int64(size)
	search = strings.ToLower(strings.TrimSpace(search))
	for place, i := range o.byPlace {
		t := &b.players[i]
		if search != "" && !strings.Contains(strings.ToLower(t.name), search) {
			continue
		}
		if p.Total++; p.Total <= from || p.Total > from+int64(size) {
			continue
		}
		p.Items = append(p.Items, LeaderboardRow{Rank: int64(place + 1), ID: t.id, Name: t.name, StatTotals: t.StatTotals, LastAt: t.lastAt,
			Qualified: (sort != "kd" || t.Kills >= LeaderboardMinKills) && (sort != "accuracy" || t.shots >= LeaderboardMinShots)})
	}
	return finishDirectoryPage(p), nil
}

// PlayerRank is a place on the leaderboard among everybody the viewer may see.
type PlayerRank struct {
	Sort string `json:"sort"`
	Rank int64  `json:"rank"`
}

var rankedSorts = []string{"kills", "kd", "streak", "wins", "accuracy"}

// ranks uses the order of the leaderboard, so both show the same place. Figures
// that are missing, zero or below the minimum have none.
func (b *statBoard) ranks(player string, v *PlayerStats) {
	at, found := b.index[player]
	if !found {
		return // first seen since the board was made
	}
	v.Players = int64(len(b.players))
	shown := []bool{v.Kills > 0, v.Kills >= LeaderboardMinKills, v.BestStreak > 0, v.Wins != nil && *v.Wins > 0, v.shots >= LeaderboardMinShots && v.shotHits > 0}
	for i, sort := range rankedSorts {
		if shown[i] {
			v.Ranks = append(v.Ranks, PlayerRank{sort, int64(b.order(sort, false).place[at])})
		}
	}
}

type WeaponStat struct {
	Weapon    string   `json:"weapon"`
	Kills     int64    `json:"kills"`
	KilledBy  int64    `json:"killed_by"`
	Headshots *int64   `json:"headshots"` // nil when a source did not tell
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
	// ImportedUntil is when IW4MAdmin stopped counting, if it counted at all.
	ImportedUntil int64 `json:"imported_until,omitempty"`
}

func (s *Store) PlayerStats(ctx context.Context, scope StatScope, player string) (PlayerStats, error) {
	v := PlayerStats{Servers: []StatServer{}, Weapons: []WeaponStat{}, Locations: []HitStat{}, Killstreaks: []KillstreakStat{}, Maps: []MapStat{}, Recent: []MatchStat{}, Ranks: []PlayerRank{}}
	if err := s.statsReady(ctx); err != nil {
		return v, err
	}
	// SQLite has one connection, so everybody's totals come before the transaction.
	servers, err := s.statServers(ctx, scope)
	if err != nil {
		return v, err
	}
	board, err := s.board(ctx, servers)
	if err != nil {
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
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*),`+statSums+`,SUM(t.suicides),SUM(t.headshots),SUM(t.melee),SUM(t.damage),SUM(t.hits),MIN(t.first_at) FROM `+allStats+` t WHERE `+where+s.withoutBots("t.guid")), args...).Scan(into...); err != nil {
		return v, err
	}
	// Every server with figures stays on offer while one of them is chosen.
	all := scope
	all.ServerID = ""
	allWhere, allArgs := s.statWhere(all, "t")
	err = statRows(ctx, tx, s.Bind(`SELECT DISTINCT g.id,g.name FROM `+allStats+` t JOIN game_servers g ON g.id=t.server_id WHERE `+allWhere+s.withoutBots("t.guid")+` AND t.player_id=? ORDER BY g.name,g.id LIMIT 200`), append(allArgs, player), func(row rowScanner) error {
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
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT MAX(t.last_at) FROM `+allStats+` t WHERE `+where), args...).Scan(&v.LastAt); err != nil {
		return v, err
	}
	board.ranks(player, &v)
	err = statRows(ctx, tx, s.Bind(`SELECT t.weapon,SUM(t.kills),SUM(t.killed_by),SUM(t.headshots),SUM(t.hits),SUM(t.damage),SUM(t.shots),SUM(t.shot_hits) FROM player_weapon_stats t WHERE `+where+` GROUP BY t.weapon ORDER BY SUM(t.kills) DESC,SUM(t.hits) DESC,t.weapon LIMIT 500`), args, func(row rowScanner) error {
		var r WeaponStat
		var shots, hits, headshots int64
		err := row.Scan(&r.Weapon, &r.Kills, &r.KilledBy, &headshots, &r.Hits, &r.Damage, &shots, &hits)
		r.Headshots = &headshots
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
	if err = s.addImported(ctx, tx, where, args, &v); err != nil {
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
	servers, err := s.statServers(ctx, scope)
	if err != nil {
		return v, err
	}
	b, err := s.board(ctx, servers)
	if err != nil {
		return v, err
	}
	for _, r := range servers {
		told, found := b.servers[r.ID]
		if !found {
			continue
		}
		v.Servers = append(v.Servers, r)
		if server == "" || server == r.ID {
			v.Results, v.Accuracy = v.Results || told.results, v.Accuracy || told.shots
		}
	}
	return v, nil
}
