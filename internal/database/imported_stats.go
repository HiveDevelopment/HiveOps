package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// ImportedWeapon and ImportedHit are one player's figures on one server. The
// short names keep the stored text small.
type ImportedWeapon struct {
	Weapon   string `json:"w"`
	Kills    int64  `json:"k,omitempty"`
	KilledBy int64  `json:"b,omitempty"`
	Hits     int64  `json:"h,omitempty"`
	Damage   int64  `json:"d,omitempty"`
}
type ImportedHit struct {
	Location string `json:"l"`
	Hits     int64  `json:"h,omitempty"`
	Damage   int64  `json:"d,omitempty"`
}
type importedDetails struct {
	Weapons   []ImportedWeapon `json:"weapons,omitempty"`
	Locations []ImportedHit    `json:"locations,omitempty"`
}

// ImportedStats are IW4MAdmin's totals of one player on one server here.
type ImportedStats struct {
	GUID, ServerID, Name                                    string
	Kills, Deaths, Suicides, Headshots, Melee, Damage, Hits int64
	FirstAt, LastAt                                         int64
	Weapons                                                 []ImportedWeapon
	Locations                                               []ImportedHit
}

// ImportedStatServer says up to when a copy counted on one server, and which
// IW4MAdmin servers the figures are from.
type ImportedStatServer struct {
	ServerID, Sources string
	CopiedAt          int64
}

// statsOverlap is how far HiveOps may have read on after the copy was made and
// still be taken to have followed the same matches.
const statsOverlap = int64(time.Hour / time.Millisecond)

// migrateImportedStats keeps IW4MAdmin's totals apart from HiveOps' own counts,
// so that a later copy can replace them without touching what was counted here.
func (s *Store) migrateImportedStats(ctx context.Context) error {
	server := `FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS imported_stat_servers(server_id VARCHAR(64) PRIMARY KEY,sources TEXT NOT NULL,copied_at BIGINT NOT NULL,` + server,
		`CREATE TABLE IF NOT EXISTS imported_player_stats(server_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,kills BIGINT NOT NULL,deaths BIGINT NOT NULL,suicides BIGINT NOT NULL,headshots BIGINT NOT NULL,melee BIGINT NOT NULL,damage BIGINT NOT NULL,hits BIGINT NOT NULL,first_at BIGINT NOT NULL,last_at BIGINT NOT NULL,payload TEXT NOT NULL,PRIMARY KEY(server_id,player_id),UNIQUE(player_id,server_id),` + server,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("imported statistics migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 21, time.Now().Unix()); err != nil {
		return errors.New("record imported statistics migration failed")
	}
	return nil
}

// allStats adds imported totals to HiveOps' own as further rows. What IW4MAdmin
// does not keep stays zero there, which readers show as unknown.
const allStats = `(SELECT player_id,server_id,guid,name,kills,deaths,suicides,headshots,melee,damage,hits,best_streak,shots,shot_hits,wins,losses,draws,matches,first_at,last_at FROM player_stats UNION ALL SELECT player_id,server_id,guid,name,kills,deaths,suicides,headshots,melee,damage,hits,0,0,0,0,0,0,0,first_at,last_at FROM imported_player_stats)`

// addImported merges the imported weapons and hit locations into a profile and
// says up to when IW4MAdmin counted.
func (s *Store) addImported(ctx context.Context, tx *sql.Tx, where string, args []any, v *PlayerStats) error {
	weapons, places := map[string]int{}, map[string]int{}
	for i, w := range v.Weapons {
		weapons[w.Weapon] = i
	}
	for i, h := range v.Locations {
		places[h.Location] = i
	}
	err := statRows(ctx, tx, s.Bind(`SELECT t.payload,i.copied_at FROM imported_player_stats t JOIN imported_stat_servers i ON i.server_id=t.server_id WHERE `+where), args, func(row rowScanner) error {
		var payload string
		var copied int64
		if err := row.Scan(&payload, &copied); err != nil {
			return err
		}
		var d importedDetails
		if err := json.Unmarshal([]byte(payload), &d); err != nil {
			return errors.New("imported statistics are damaged")
		}
		v.ImportedUntil = max(v.ImportedUntil, copied)
		for _, w := range d.Weapons {
			i, found := weapons[w.Weapon]
			if !found {
				i = len(v.Weapons)
				weapons[w.Weapon] = i
				v.Weapons = append(v.Weapons, WeaponStat{Weapon: w.Weapon})
			}
			to := &v.Weapons[i]
			to.Kills, to.KilledBy, to.Hits, to.Damage = to.Kills+w.Kills, to.KilledBy+w.KilledBy, to.Hits+w.Hits, to.Damage+w.Damage
			if w.Kills > 0 {
				to.Headshots = nil // IW4MAdmin does not keep them by weapon
			}
		}
		for _, h := range d.Locations {
			i, found := places[h.Location]
			if !found {
				i = len(v.Locations)
				places[h.Location] = i
				v.Locations = append(v.Locations, HitStat{Location: h.Location})
			}
			v.Locations[i].Hits += h.Hits
			v.Locations[i].Damage += h.Damage
		}
		return nil
	})
	slices.SortStableFunc(v.Weapons, func(a, b WeaponStat) int {
		if a.Kills != b.Kills {
			return int(min(max(b.Kills-a.Kills, -1), 1))
		}
		return int(min(max(b.Hits-a.Hits, -1), 1))
	})
	slices.SortStableFunc(v.Locations, func(a, b HitStat) int { return int(min(max(b.Hits-a.Hits, -1), 1)) })
	return err
}

// importStats sets the imported totals of each paired server. IW4MAdmin only has
// totals, so matches both programs followed are taken out by what HiveOps itself
// counted; together they then show what IW4MAdmin showed. Where that cannot be
// told, the server is left out and named in the report.
func (s *Store) importStats(ctx context.Context, tx *sql.Tx, write func(string, ...any) error, plan ImportPlan, guids map[string]string, report *ImportReport) error {
	byServer := map[string][]ImportedStats{}
	for _, v := range plan.Stats {
		byServer[v.ServerID] = append(byServer[v.ServerID], v)
	}
	for _, server := range plan.StatServers {
		var sources string
		var copied int64
		err := tx.QueryRowContext(ctx, s.Bind(`SELECT sources,copied_at FROM imported_stat_servers WHERE server_id=?`), server.ServerID).Scan(&sources, &copied)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		known := err == nil
		if known && sources == server.Sources && server.CopiedAt <= copied {
			report.StatsKnown += len(byServer[server.ServerID])
			continue
		}
		// Kills read but not counted yet would be added on top of these totals.
		var waiting int64
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM event_outbox o JOIN events e ON e.id=o.event_id WHERE o.sequence>(SELECT cursor_sequence FROM stat_progress WHERE id=1) AND e.server_id=? AND e.kind IN ('PlayerKill','Unparsed','ScriptReport')`), server.ServerID).Scan(&waiting); err != nil {
			return err
		}
		if waiting > 0 {
			report.StatsWaiting = append(report.StatsWaiting, server.ServerID)
			continue
		}
		var first, last sql.NullInt64
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT MIN(first_at),MAX(last_at) FROM player_stats WHERE server_id=?`), server.ServerID).Scan(&first, &last); err != nil {
			return err
		}
		if first.Valid && (first.Int64 > server.CopiedAt || last.Int64 > server.CopiedAt+statsOverlap) {
			report.StatsLeftOut = append(report.StatsLeftOut, server.ServerID)
			continue
		}
		own := map[string]*ImportedStats{}
		if first.Valid {
			if own, err = s.countedStats(ctx, tx, server.ServerID); err != nil {
				return err
			}
			report.StatsTakenOut = append(report.StatsTakenOut, server.ServerID)
		}
		if known {
			if err = write(`DELETE FROM imported_player_stats WHERE server_id=?`, server.ServerID); err == nil {
				err = write(`UPDATE imported_stat_servers SET sources=?,copied_at=? WHERE server_id=?`, server.Sources, server.CopiedAt, server.ServerID)
			}
		} else {
			err = write(`INSERT INTO imported_stat_servers(server_id,sources,copied_at) VALUES (?,?,?)`, server.ServerID, server.Sources, server.CopiedAt)
		}
		if err != nil {
			return err
		}
		fresh := []any{}
		for _, v := range byServer[server.ServerID] {
			id := identity.ID("iw4x", guids[v.GUID])
			v.without(own[id])
			payload, err := json.Marshal(importedDetails{v.Weapons, v.Locations})
			if err != nil {
				return err
			}
			report.Stats++
			report.StatKills += v.Kills
			fresh = append(fresh, server.ServerID, id, guids[v.GUID], v.Name, v.Kills, v.Deaths, v.Suicides, v.Headshots, v.Melee, v.Damage, v.Hits, v.FirstAt, v.LastAt, string(payload))
		}
		for list := range slices.Chunk(fresh, 14*importBatch) {
			if err = write(`INSERT INTO imported_player_stats(server_id,player_id,guid,name,kills,deaths,suicides,headshots,melee,damage,hits,first_at,last_at,payload) VALUES `+values(`(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, len(list)/14), list...); err != nil {
				return err
			}
		}
	}
	return nil
}

// countedStats is what HiveOps counted itself on one server.
func (s *Store) countedStats(ctx context.Context, tx *sql.Tx, server string) (map[string]*ImportedStats, error) {
	own := map[string]*ImportedStats{}
	of := func(id string) *ImportedStats {
		if own[id] == nil {
			own[id] = &ImportedStats{}
		}
		return own[id]
	}
	err := statRows(ctx, tx, s.Bind(`SELECT player_id,kills,deaths,suicides,headshots,melee,damage,hits FROM player_stats WHERE server_id=?`), []any{server}, func(row rowScanner) error {
		var id string
		var v ImportedStats
		err := row.Scan(&id, &v.Kills, &v.Deaths, &v.Suicides, &v.Headshots, &v.Melee, &v.Damage, &v.Hits)
		own[id] = &v
		return err
	})
	if err == nil {
		err = statRows(ctx, tx, s.Bind(`SELECT player_id,weapon,kills,killed_by,hits,damage FROM player_weapon_stats WHERE server_id=?`), []any{server}, func(row rowScanner) error {
			var id string
			var w ImportedWeapon
			err := row.Scan(&id, &w.Weapon, &w.Kills, &w.KilledBy, &w.Hits, &w.Damage)
			of(id).Weapons = append(of(id).Weapons, w)
			return err
		})
	}
	if err == nil {
		err = statRows(ctx, tx, s.Bind(`SELECT player_id,location,hits,damage FROM player_hit_stats WHERE server_id=?`), []any{server}, func(row rowScanner) error {
			var id string
			var h ImportedHit
			err := row.Scan(&id, &h.Location, &h.Hits, &h.Damage)
			of(id).Locations = append(of(id).Locations, h)
			return err
		})
	}
	return own, err
}

func (v *ImportedStats) without(own *ImportedStats) {
	if own == nil {
		return
	}
	less := func(to *int64, n int64) { *to = max(*to-n, 0) }
	less(&v.Kills, own.Kills)
	less(&v.Deaths, own.Deaths)
	less(&v.Suicides, own.Suicides)
	less(&v.Headshots, own.Headshots)
	less(&v.Melee, own.Melee)
	less(&v.Damage, own.Damage)
	less(&v.Hits, own.Hits)
	v.Weapons, v.Locations = slices.Clone(v.Weapons), slices.Clone(v.Locations)
	for _, w := range own.Weapons {
		if i := slices.IndexFunc(v.Weapons, func(x ImportedWeapon) bool { return strings.EqualFold(x.Weapon, w.Weapon) }); i >= 0 {
			less(&v.Weapons[i].Kills, w.Kills)
			less(&v.Weapons[i].KilledBy, w.KilledBy)
			less(&v.Weapons[i].Hits, w.Hits)
			less(&v.Weapons[i].Damage, w.Damage)
		}
	}
	for _, h := range own.Locations {
		if i := slices.IndexFunc(v.Locations, func(x ImportedHit) bool { return x.Location == h.Location }); i >= 0 {
			less(&v.Locations[i].Hits, h.Hits)
			less(&v.Locations[i].Damage, h.Damage)
		}
	}
	v.Weapons = slices.DeleteFunc(v.Weapons, func(w ImportedWeapon) bool { return w.Kills+w.KilledBy+w.Hits+w.Damage == 0 })
	v.Locations = slices.DeleteFunc(v.Locations, func(h ImportedHit) bool { return h.Hits == 0 })
}
