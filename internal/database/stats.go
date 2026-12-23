package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

var ErrStatsPending = errors.New("statistics are being prepared; retry shortly")

const (
	statsBatch = 256
	// Pages stay available while the projector is only this far behind a busy log.
	statsBehind = 1000
	// A game log's kills are left out while the server's statistics file is written.
	statsFileFresh = 15 * 60 * 1000
)

func (s *Store) migrateStats(ctx context.Context) error {
	server := `FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS stats_streams(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,source_id VARCHAR(64) NOT NULL,file_identity VARCHAR(128) NOT NULL,generation BIGINT NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id),FOREIGN KEY(source_id) REFERENCES ingestion_sources(id))`,
		`CREATE TABLE IF NOT EXISTS stat_sources(source_id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,origin VARCHAR(8) NOT NULL,match_id VARCHAR(64) NOT NULL,map_name VARCHAR(64) NOT NULL,game_type VARCHAR(32) NOT NULL,token VARCHAR(64) NOT NULL,ended INTEGER NOT NULL,last_at BIGINT NOT NULL,` + server,
		`CREATE TABLE IF NOT EXISTS player_stats(server_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,kills BIGINT NOT NULL DEFAULT 0,deaths BIGINT NOT NULL DEFAULT 0,suicides BIGINT NOT NULL DEFAULT 0,headshots BIGINT NOT NULL DEFAULT 0,melee BIGINT NOT NULL DEFAULT 0,damage BIGINT NOT NULL DEFAULT 0,hits BIGINT NOT NULL DEFAULT 0,best_streak BIGINT NOT NULL DEFAULT 0,shots BIGINT NOT NULL DEFAULT 0,shot_hits BIGINT NOT NULL DEFAULT 0,wins BIGINT NOT NULL DEFAULT 0,losses BIGINT NOT NULL DEFAULT 0,draws BIGINT NOT NULL DEFAULT 0,matches BIGINT NOT NULL DEFAULT 0,first_at BIGINT NOT NULL,last_at BIGINT NOT NULL,PRIMARY KEY(server_id,player_id),UNIQUE(player_id,server_id),` + server,
		`CREATE TABLE IF NOT EXISTS player_weapon_stats(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,weapon VARCHAR(128) NOT NULL,kills BIGINT NOT NULL DEFAULT 0,killed_by BIGINT NOT NULL DEFAULT 0,headshots BIGINT NOT NULL DEFAULT 0,hits BIGINT NOT NULL DEFAULT 0,damage BIGINT NOT NULL DEFAULT 0,shots BIGINT NOT NULL DEFAULT 0,shot_hits BIGINT NOT NULL DEFAULT 0,PRIMARY KEY(player_id,server_id,weapon),` + server,
		`CREATE TABLE IF NOT EXISTS player_hit_stats(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,location VARCHAR(32) NOT NULL,hits BIGINT NOT NULL DEFAULT 0,damage BIGINT NOT NULL DEFAULT 0,PRIMARY KEY(player_id,server_id,location),` + server,
		`CREATE TABLE IF NOT EXISTS player_killstreak_stats(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,streak VARCHAR(64) NOT NULL,used BIGINT NOT NULL DEFAULT 0,PRIMARY KEY(player_id,server_id,streak),` + server,
		`CREATE TABLE IF NOT EXISTS player_match_stats(match_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,map_name VARCHAR(64) NOT NULL,game_type VARCHAR(32) NOT NULL,kills BIGINT NOT NULL DEFAULT 0,deaths BIGINT NOT NULL DEFAULT 0,streak BIGINT NOT NULL DEFAULT 0,best_streak BIGINT NOT NULL DEFAULT 0,result VARCHAR(8) NOT NULL DEFAULT '',first_sequence BIGINT NOT NULL,last_at BIGINT NOT NULL,PRIMARY KEY(match_id,player_id),UNIQUE(player_id,first_sequence,match_id),` + server,
		`CREATE TABLE IF NOT EXISTS player_map_stats(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,map_name VARCHAR(64) NOT NULL,game_type VARCHAR(32) NOT NULL,matches BIGINT NOT NULL DEFAULT 0,kills BIGINT NOT NULL DEFAULT 0,deaths BIGINT NOT NULL DEFAULT 0,best_kills BIGINT NOT NULL DEFAULT 0,best_streak BIGINT NOT NULL DEFAULT 0,wins BIGINT NOT NULL DEFAULT 0,losses BIGINT NOT NULL DEFAULT 0,PRIMARY KEY(player_id,server_id,map_name,game_type),UNIQUE(map_name,game_type,server_id,player_id),` + server,
		`CREATE TABLE IF NOT EXISTS stat_progress(id INTEGER PRIMARY KEY,cursor_sequence BIGINT NOT NULL)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("statistics migration failed")
		}
	}
	// The cursor starts at zero, so matches HiveOps already followed are counted.
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO stat_progress(id,cursor_sequence) SELECT 1,0 WHERE NOT EXISTS(SELECT 1 FROM stat_progress WHERE id=1)`); err != nil {
		return errors.New("initialize statistics failed")
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 19, time.Now().Unix()); err != nil {
		return errors.New("record statistics migration failed")
	}
	return nil
}

func (s *Store) statsProgress(ctx context.Context) (cursor, through int64, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT p.cursor_sequence,(SELECT COALESCE(MAX(sequence),0) FROM event_outbox) FROM stat_progress p WHERE p.id=1`).Scan(&cursor, &through)
	return
}

func (s *Store) statsReady(ctx context.Context) error {
	cursor, through, err := s.statsProgress(ctx)
	if err == nil && cursor+statsBehind < through {
		return ErrStatsPending
	}
	return err
}

// statSource is what is known about one generation of a followed file. Origin is
// "log" or "file", or empty for imports, which never count.
type statSource struct {
	id, server, origin, match, mapName, gameType, token string
	ended                                               bool
	lastAt                                              int64
}

// statRow collects one batch's changes to one row, so each row is written once.
type statRow struct {
	table           string
	keys, add, peak map[string]any
	set, first      map[string]any
}

type statMatch struct {
	kills, streak, best int64
	result              string
}

type statProjection struct {
	s       *Store
	ctx     context.Context
	tx      *sql.Tx
	sources map[string]*statSource
	rows    map[string]*statRow
	matches map[string]*statMatch
}

type statEvent struct {
	seq, at                                 int64
	id, server, source, kind, payload, game string
}

// ProjectStats is a separate, resumable journal projection. It reads the raw line
// of each record, so lines stored before this version count as well. Source
// records, acknowledgements and other projections are untouched.
func (s *Store) ProjectStats(ctx context.Context) (int, error) {
	if cursor, through, err := s.statsProgress(ctx); err != nil || cursor >= through {
		return 0, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE stat_progress SET cursor_sequence=cursor_sequence WHERE id=1`); err != nil {
		return 0, err
	}
	var cursor int64
	if err = tx.QueryRowContext(ctx, `SELECT cursor_sequence FROM stat_progress WHERE id=1`).Scan(&cursor); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT o.sequence,e.id,e.server_id,e.source_id,e.kind,SUBSTR(e.payload,1,262145),e.ingested_at,g.game FROM event_outbox o JOIN events e ON e.id=o.event_id JOIN game_servers g ON g.id=e.server_id WHERE o.sequence>? ORDER BY o.sequence LIMIT ?`), cursor, statsBatch)
	if err != nil {
		return 0, err
	}
	batch := make([]statEvent, 0, statsBatch)
	for rows.Next() {
		var e statEvent
		if err = rows.Scan(&e.seq, &e.id, &e.server, &e.source, &e.kind, &e.payload, &e.at, &e.game); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(batch) == 0 {
		return 0, err
	}
	p := &statProjection{s: s, ctx: ctx, tx: tx, sources: map[string]*statSource{}, rows: map[string]*statRow{}, matches: map[string]*statMatch{}}
	for _, e := range batch {
		cursor = e.seq
		switch e.kind {
		case "PlayerKill", "Unparsed", "ScriptReport", "MatchStarted", "MatchEnded", "LogStreamReset", "StatsStreamReset":
			if err = p.event(e); err != nil {
				return 0, err
			}
		}
	}
	if err = p.write(); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE stat_progress SET cursor_sequence=? WHERE id=1`), cursor); err != nil {
		return 0, err
	}
	return len(batch), tx.Commit()
}

// streamSource is how the tailer names each generation of a followed file.
func streamSource(stream string, generation int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d", stream, generation))
	return hex.EncodeToString(sum[:])
}

func (p *statProjection) source(server, id string) (*statSource, error) {
	if v := p.sources[id]; v != nil {
		return v, nil
	}
	v := &statSource{id: id, server: server}
	var ended int
	err := p.tx.QueryRowContext(p.ctx, p.s.Bind(`SELECT origin,match_id,map_name,game_type,token,ended,last_at FROM stat_sources WHERE source_id=?`), id).Scan(&v.origin, &v.match, &v.mapName, &v.gameType, &v.token, &ended, &v.lastAt)
	v.ended = ended == 1
	if errors.Is(err, sql.ErrNoRows) {
		v.origin, err = p.origin(server, id)
	}
	if err != nil {
		return nil, err
	}
	p.sources[id] = v
	return v, nil
}

func (p *statProjection) origin(server, id string) (string, error) {
	for _, kind := range [][2]string{{"log_streams", "log"}, {"stats_streams", "file"}} {
		rows, err := p.tx.QueryContext(p.ctx, p.s.Bind(`SELECT id,source_id,generation FROM `+kind[0]+` WHERE server_id=?`), server)
		if err != nil {
			return "", err
		}
		found := false
		for rows.Next() {
			var stream, current string
			var generation int64
			if err = rows.Scan(&stream, &current, &generation); err != nil {
				break
			}
			found = found || current == id
			for n := int64(1); n < generation && !found; n++ {
				found = streamSource(stream, n) == id
			}
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return "", err
		}
		if found {
			return kind[1], nil
		}
	}
	return "", nil
}

// statLine splits a stored line into its fields without the match clock. Lines
// from the game script lose their prefix, and script reports that.
func statLine(raw []byte) (fields []string, script bool) {
	if !utf8.Valid(raw) {
		return nil, false
	}
	stamp, body, ok := strings.Cut(strings.TrimSpace(string(raw)), " ")
	if !ok || !strings.Contains(stamp, ":") {
		return nil, false
	}
	body, script = strings.CutPrefix(strings.TrimSpace(body), "HIVEOPS;S;1;")
	return strings.Split(body, ";"), script
}

var (
	statName  = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	statMod   = regexp.MustCompile(`^MOD_[A-Z_]{1,40}$`)
	statTypes = []string{"arena", "ctf", "dd", "dom", "gtnw", "koth", "oneflag", "sab", "sd", "war"}
)

func (p *statProjection) event(e statEvent) error {
	source, err := p.source(e.server, e.source)
	if err != nil || source.origin == "" {
		return err
	}
	if len(e.payload) > 262144 {
		return errors.New("oversized statistics journal payload; original retained")
	}
	var record struct {
		Raw      []byte `json:"raw_base64"`
		Previous string `json:"previous_source_id"`
	}
	if json.Unmarshal([]byte(e.payload), &record) != nil {
		return errors.New("invalid statistics journal payload")
	}
	if e.kind == "LogStreamReset" || e.kind == "StatsStreamReset" {
		// A rotated file continues the match that the previous one began.
		if record.Previous != "" && record.Previous != e.source {
			before, err := p.source(e.server, record.Previous)
			if err != nil {
				return err
			}
			if before.origin == source.origin {
				source.match, source.mapName, source.gameType, source.token, source.ended = before.match, before.mapName, before.gameType, before.token, before.ended
			}
		}
		source.lastAt = e.at
		return nil
	}
	f, script := statLine(record.Raw)
	if len(f) == 0 || (e.kind == "ScriptReport") != script || (source.origin == "file" && !script) {
		return nil
	}
	source.lastAt = e.at
	switch {
	case e.kind == "MatchStarted":
		p.matchStarted(e, source, strings.Join(f, ";"))
	case e.kind == "MatchEnded":
		source.ended = true
	case f[0] == "K" || f[0] == "D":
		if len(f) != 13 {
			return nil
		}
		if source.origin == "log" {
			if used, err := p.fileFollowed(e); err != nil || used {
				return err
			}
		}
		return p.hit(e, source, f)
	case !script:
	case f[0] == "M" && len(f) == 4:
		if !statName.MatchString(f[1]) || !statName.MatchString(f[2]) || !gameTypeName(f[3]) || f[1] == source.token {
			return nil
		}
		// The first report after InitGame names the match that line began.
		if source.match == "" || source.token != "" || source.ended || (source.mapName != "" && source.mapName != f[2]) {
			source.match = e.id
		}
		source.token, source.mapName, source.gameType, source.ended = f[1], f[2], f[3], false
	case f[0] == "R" && len(f) == 3:
		return p.result(e, source, f[1], f[2])
	case f[0] == "F" && len(f) == 5:
		shots, e1 := strconv.ParseInt(f[3], 10, 32)
		hits, e2 := strconv.ParseInt(f[4], 10, 32)
		if e1 != nil || e2 != nil || shots < 0 || hits < 0 || shots > 100000 || hits > 100000 || !weaponKey(f[2]) || !statGUID(f[1]) {
			return nil
		}
		id := p.player(e, f[1], "")
		p.total(e, id).plus("shots", shots).plus("shot_hits", hits)
		p.weapon(e, id, f[2]).plus("shots", shots).plus("shot_hits", hits)
	case f[0] == "U" && len(f) == 3:
		if statGUID(f[1]) && statName.MatchString(f[2]) {
			id := p.player(e, f[1], "")
			p.row("player_killstreak_stats", map[string]any{"player_id": id, "server_id": e.server, "streak": f[2]}).plus("used", 1)
		}
	}
	return nil
}

func gameTypeName(v string) bool { return len(v) <= 32 && statName.MatchString(v) }
func statGUID(v string) bool     { return v != "" && len(v) <= 128 }
func weaponKey(v string) bool {
	return v != "none" && len(v) <= 128 && v != "" && strings.Trim(v, "abcdefghijklmnopqrstuvwxyz0123456789_") == ""
}

// Stock scripts write InitGame again for every round and ExitLevel only when the
// map is over, so rounds of one match on one map stay together.
func (p *statProjection) matchStarted(e statEvent, source *statSource, line string) {
	mapName, gameType := "", ""
	parts := strings.Split(line, "\\")
	for i := 1; i+1 < len(parts); i += 2 {
		if parts[i] == "mapname" && statName.MatchString(parts[i+1]) {
			mapName = parts[i+1]
		}
		if parts[i] == "g_gametype" && gameTypeName(parts[i+1]) {
			gameType = parts[i+1]
		}
	}
	same := (mapName == "" || mapName == source.mapName) && (gameType == "" || gameType == source.gameType)
	if source.match != "" && !source.ended && same {
		return
	}
	source.match, source.mapName, source.gameType, source.token, source.ended = e.id, mapName, gameType, "", false
}

// fileFollowed says whether the same kills also arrive through the statistics
// file that the game script writes, so that they are never counted twice.
func (p *statProjection) fileFollowed(e statEvent) (bool, error) {
	rows, err := p.tx.QueryContext(p.ctx, p.s.Bind(`SELECT source_id FROM stats_streams WHERE server_id=?`), e.server)
	if err != nil {
		return false, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		source, err := p.source(e.server, id)
		if err != nil {
			return false, err
		}
		if source.lastAt > 0 && e.at-source.lastAt < statsFileFresh {
			return true, nil
		}
	}
	return false, nil
}

func (p *statProjection) hit(e statEvent, source *statSource, f []string) error {
	killed := f[0] == "K"
	victim, attacker, weapon, means, location := f[1], f[5], strings.ToLower(f[9]), f[11], f[12]
	damage, err := strconv.ParseInt(f[10], 10, 64)
	if err != nil || !statGUID(victim) || len(attacker) > 128 || !statMod.MatchString(means) {
		return nil
	}
	// A tactical nuke deals an artificial amount, which would drown real damage.
	if damage < 0 || damage > 1000 {
		damage = 0
	}
	world := attacker == "" || f[7] == "world"
	self := !world && strings.EqualFold(attacker, victim)
	friendly := !world && !self && f[3] != "" && f[3] == f[7] && slices.Contains(statTypes, source.gameType)
	victimID := p.player(e, victim, f[4])
	if killed {
		total := p.total(e, victimID).plus("deaths", 1)
		if self || (world && (means == "MOD_SUICIDE" || means == "MOD_FALLING")) {
			total.plus("suicides", 1)
		}
		m, row, mapRow, err := p.match(e, source, victimID)
		if err != nil {
			return err
		}
		m.streak = 0
		row.plus("deaths", 1).put("streak", m.streak)
		if mapRow != nil {
			mapRow.plus("deaths", 1)
		}
	}
	if world || self || friendly {
		return nil
	}
	id := p.player(e, attacker, f[8])
	total := p.total(e, id).plus("hits", 1).plus("damage", damage)
	if statName.MatchString(location) && len(location) <= 32 && location != "none" {
		p.row("player_hit_stats", map[string]any{"player_id": id, "server_id": e.server, "location": location}).plus("hits", 1).plus("damage", damage)
	}
	var used *statRow
	if weaponKey(weapon) {
		used = p.weapon(e, id, weapon).plus("hits", 1).plus("damage", damage)
	}
	if !killed {
		return nil
	}
	total.plus("kills", 1)
	headshot := int64(0)
	if means == "MOD_HEAD_SHOT" {
		headshot = 1
	}
	total.plus("headshots", headshot)
	if means == "MOD_MELEE" {
		total.plus("melee", 1)
	}
	if used != nil {
		used.plus("kills", 1).plus("headshots", headshot)
		p.weapon(e, victimID, weapon).plus("killed_by", 1)
	}
	m, row, mapRow, err := p.match(e, source, id)
	if err != nil {
		return err
	}
	m.kills++
	m.streak++
	m.best = max(m.best, m.streak)
	row.plus("kills", 1).put("streak", m.streak).top("best_streak", m.best)
	total.top("best_streak", m.best)
	if mapRow != nil {
		mapRow.plus("kills", 1).top("best_kills", m.kills).top("best_streak", m.best)
	}
	return nil
}

func (p *statProjection) result(e statEvent, source *statSource, guid, result string) error {
	column := map[string]string{"win": "wins", "loss": "losses", "draw": "draws"}[result]
	if column == "" || !statGUID(guid) || source.match == "" {
		return nil
	}
	id := p.player(e, guid, "")
	m, row, mapRow, err := p.match(e, source, id)
	if err != nil || m.result != "" {
		return err
	}
	m.result = result
	row.put("result", result)
	p.total(e, id).plus(column, 1)
	if mapRow != nil && column != "draws" {
		mapRow.plus(column, 1)
	}
	return nil
}

// match returns the player's running match. Without any match line the whole
// source is one, so that streaks still end with a death.
func (p *statProjection) match(e statEvent, source *statSource, player string) (*statMatch, *statRow, *statRow, error) {
	match := source.match
	if match == "" {
		match = source.id
	}
	row := p.row("player_match_stats", map[string]any{"match_id": match, "player_id": player})
	row.put("last_at", e.at)
	if len(row.first) == 0 {
		row.first["server_id"], row.first["map_name"], row.first["game_type"], row.first["first_sequence"] = e.server, source.mapName, source.gameType, e.seq
	}
	var mapRow *statRow
	if source.mapName != "" {
		mapRow = p.row("player_map_stats", map[string]any{"player_id": player, "server_id": e.server, "map_name": source.mapName, "game_type": source.gameType})
	}
	m := p.matches[match+player]
	if m == nil {
		m = &statMatch{}
		err := p.tx.QueryRowContext(p.ctx, p.s.Bind(`SELECT kills,streak,best_streak,result FROM player_match_stats WHERE match_id=? AND player_id=?`), match, player).Scan(&m.kills, &m.streak, &m.best, &m.result)
		if errors.Is(err, sql.ErrNoRows) {
			if source.match != "" {
				p.total(e, player).plus("matches", 1)
				if mapRow != nil {
					mapRow.plus("matches", 1)
				}
			}
		} else if err != nil {
			return nil, nil, nil, err
		}
		p.matches[match+player] = m
	}
	return m, row, mapRow, nil
}

func (p *statProjection) player(e statEvent, guid, name string) string {
	id := identity.ID(e.game, guid)
	row := p.total(e, id)
	row.first["guid"] = guid
	if _, ok := row.first["first_at"]; !ok {
		row.first["first_at"] = e.at
	}
	row.put("last_at", e.at)
	if name != "" {
		row.put("name", identity.Name(name, guid))
	} else if _, ok := row.set["name"]; !ok {
		row.first["name"] = guid
	}
	return id
}

func (p *statProjection) total(e statEvent, player string) *statRow {
	return p.row("player_stats", map[string]any{"server_id": e.server, "player_id": player})
}

func (p *statProjection) weapon(e statEvent, player, weapon string) *statRow {
	return p.row("player_weapon_stats", map[string]any{"player_id": player, "server_id": e.server, "weapon": weapon})
}

func (p *statProjection) row(table string, keys map[string]any) *statRow {
	id := table
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		id += "\x00" + keys[k].(string)
	}
	v := p.rows[id]
	if v == nil {
		v = &statRow{table: table, keys: keys, add: map[string]any{}, peak: map[string]any{}, set: map[string]any{}, first: map[string]any{}}
		p.rows[id] = v
	}
	return v
}

func (r *statRow) plus(column string, n int64) *statRow {
	old, _ := r.add[column].(int64)
	r.add[column] = old + n
	return r
}
func (r *statRow) top(column string, n int64) *statRow {
	old, _ := r.peak[column].(int64)
	r.peak[column] = max(old, n)
	return r
}
func (r *statRow) put(column string, v any) *statRow { r.set[column] = v; return r }

// write sends the collected changes in a fixed order.
func (p *statProjection) write() error {
	for _, id := range slices.Sorted(maps.Keys(p.rows)) {
		if err := p.save(p.rows[id]); err != nil {
			return err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.sources)) {
		v := p.sources[id]
		if v.origin == "" {
			continue // looked up again, in case the file is followed later
		}
		ended := 0
		if v.ended {
			ended = 1
		}
		if err := p.save(&statRow{table: "stat_sources", keys: map[string]any{"source_id": v.id}, set: map[string]any{"match_id": v.match, "map_name": v.mapName, "game_type": v.gameType, "token": v.token, "ended": ended, "last_at": v.lastAt}, first: map[string]any{"server_id": v.server, "origin": v.origin}}); err != nil {
			return err
		}
	}
	return nil
}

func (p *statProjection) save(r *statRow) error {
	where, whereArgs := []string{}, []any{}
	columns, values := []string{}, []any{}
	for _, k := range slices.Sorted(maps.Keys(r.keys)) {
		where, whereArgs = append(where, k+"=?"), append(whereArgs, r.keys[k])
		columns, values = append(columns, k), append(values, r.keys[k])
	}
	var n int
	if err := p.tx.QueryRowContext(p.ctx, p.s.Bind(`SELECT COUNT(*) FROM `+r.table+` WHERE `+strings.Join(where, " AND ")), whereArgs...).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		// A value set by an event wins over the one for a new row.
		all := map[string]any{}
		for _, part := range []map[string]any{r.first, r.add, r.peak, r.set} {
			maps.Copy(all, part)
		}
		for _, k := range slices.Sorted(maps.Keys(all)) {
			columns, values = append(columns, k), append(values, all[k])
		}
		_, err := p.tx.ExecContext(p.ctx, p.s.Bind(`INSERT INTO `+r.table+`(`+strings.Join(columns, ",")+`) VALUES (?`+strings.Repeat(",?", len(columns)-1)+`)`), values...)
		return err
	}
	changes, args := []string{}, []any{}
	for _, k := range slices.Sorted(maps.Keys(r.add)) {
		changes, args = append(changes, k+"="+k+"+?"), append(args, r.add[k])
	}
	for _, k := range slices.Sorted(maps.Keys(r.peak)) {
		changes, args = append(changes, k+"=CASE WHEN "+k+"<? THEN ? ELSE "+k+" END"), append(args, r.peak[k], r.peak[k])
	}
	for _, k := range slices.Sorted(maps.Keys(r.set)) {
		changes, args = append(changes, k+"=?"), append(args, r.set[k])
	}
	if len(changes) == 0 {
		return nil
	}
	_, err := p.tx.ExecContext(p.ctx, p.s.Bind(`UPDATE `+r.table+` SET `+strings.Join(changes, ",")+` WHERE `+strings.Join(where, " AND ")), append(args, whereArgs...)...)
	return err
}
