package iw4madmin

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

// figures are one player's statistics on one IW4MAdmin server. IW4MAdmin adds
// each hit to several rows: all hits, and those by location, weapon, weapon with
// attachments, and cause of death. Only one kind of row is used for each figure.
type figures struct {
	kills, deaths, updated, first int64
	hits, damage                  int64
	ownHits, ownDamage            int64 // falls and the like, which HiveOps does not count as hits
	headshots, melee, suicides    int64
	locations                     []part
	weapons, attached             []part
}
type part struct {
	id, combo                   int32
	kills, deaths, hits, damage int32
}

// names are the lookup tables that hit statistics refer to.
type names struct {
	locations, causes, weapons map[int32]string
	combos                     map[int32]string // joined attachment names
}

// selfInflicted are causes IW4MAdmin books as a hit of the player on themself.
var selfInflicted = map[string]bool{"MOD_FALLING": true, "MOD_SUICIDE": true, "MOD_TRIGGER_HURT": true}

func (s *source) readStats(ctx context.Context, v *Snapshot) error {
	v.stats = map[visit]*figures{}
	if !s.has("EFClientStatistics") {
		return nil
	}
	err := s.each(ctx, "EFClientStatistics", "ClientId ServerId Kills Deaths UpdatedAt=NULL", "", func(r *sql.Rows) error {
		var key visit
		var f figures
		var updated moment
		err := r.Scan(&key.client, &key.server, &f.kills, &f.deaths, &updated)
		f.updated = int64(updated)
		v.stats[key] = &f
		return err
	})
	if err != nil || !s.has("EFClientHitStatistics") {
		return err
	}
	lookup := func(table, id string) (map[int32]string, error) {
		found := map[int32]string{}
		err := s.each(ctx, table, id+" Name", "", func(r *sql.Rows) error {
			var id int32
			var name string
			err := r.Scan(&id, &name)
			found[id] = name
			return err
		})
		return found, err
	}
	if v.names.locations, err = lookup("EFHitLocations", "HitLocationId"); err != nil {
		return err
	}
	if v.names.causes, err = lookup("EFMeansOfDeath", "MeansOfDeathId"); err != nil {
		return err
	}
	if v.names.weapons, err = lookup("EFWeapons", "WeaponId"); err != nil {
		return err
	}
	attachments, err := lookup("EFWeaponAttachments", "WeaponAttachmentId")
	if err != nil {
		return err
	}
	v.names.combos = map[int32]string{}
	err = s.each(ctx, "EFWeaponAttachmentCombos", "WeaponAttachmentComboId Attachment1Id Attachment2Id Attachment3Id", "", func(r *sql.Rows) error {
		var id int32
		var n [3]sql.NullInt32
		err := r.Scan(&id, &n[0], &n[1], &n[2])
		list := []string{}
		for _, a := range n {
			if a.Valid {
				list = append(list, attachments[a.Int32])
			}
		}
		v.names.combos[id] = strings.Join(list, "_")
		return err
	})
	if err != nil {
		return err
	}
	return s.each(ctx, "EFClientHitStatistics", "ClientId ServerId HitLocationId MeansOfDeathId WeaponId WeaponAttachmentComboId HitCount KillCount DeathCount DamageInflicted CreatedDateTime", " WHERE "+s.quote("ServerId")+" IS NOT NULL", func(r *sql.Rows) error {
		var key visit
		var location, cause, weapon, combo sql.NullInt32
		var p part
		var created sql.RawBytes
		if err := r.Scan(&key.client, &key.server, &location, &cause, &weapon, &combo, &p.hits, &p.kills, &p.deaths, &p.damage, &created); err != nil {
			return err
		}
		f := v.stats[key]
		if f == nil {
			return nil // IW4MAdmin shows no statistics without the totals either
		}
		switch {
		case weapon.Valid:
			p.id, p.combo = weapon.Int32, combo.Int32
			if p.hits|p.kills|p.deaths|p.damage == 0 {
			} else if combo.Valid {
				f.attached = append(f.attached, p)
			} else {
				f.weapons = append(f.weapons, p)
			}
		case location.Valid:
			if p.id = location.Int32; p.hits > 0 {
				f.locations = append(f.locations, p)
			}
		case cause.Valid:
			name := v.names.causes[cause.Int32]
			switch name {
			case "MOD_HEAD_SHOT":
				f.headshots += int64(p.kills)
			case "MOD_MELEE":
				f.melee += int64(p.kills)
			case "MOD_SUICIDE", "MOD_FALLING":
				f.suicides += int64(p.kills)
			}
			if selfInflicted[name] {
				f.ownHits += int64(p.hits)
				f.ownDamage += int64(p.damage)
			}
		default:
			f.hits += int64(p.hits)
			f.damage += int64(p.damage)
			var at moment
			if at.Scan(string(created)) == nil && at > 0 && (f.first == 0 || int64(at) < f.first) {
				f.first = int64(at)
			}
		}
		return nil
	})
}

// weaponName puts a name back together as game logs write it. IW4MAdmin splits it
// at the underscores and drops the "mp"; of the names in three days of real logs
// only destructible_car had none.
func weaponName(base, attachments string) string {
	name := base
	if attachments != "" {
		name += "_" + attachments
	}
	if name == "none" || name == "destructible_car" {
		return name
	}
	return name + "_mp"
}

// planStats adds up each player's figures on every paired server.
func (v *Snapshot) planStats(plan *database.ImportPlan, left *Leftovers, players map[int64]database.ImportedPlayer, servers Mapping) {
	sources := map[string][]int64{}
	for old, target := range servers {
		sources[target] = append(sources[target], old)
	}
	type key struct {
		client int64
		server string
	}
	index := map[key]int{}
	counted := map[string]bool{}
	visits := make([]visit, 0, len(v.stats))
	for at := range v.stats {
		visits = append(visits, at)
	}
	slices.SortFunc(visits, func(a, b visit) int {
		if a.client != b.client {
			return int(min(max(a.client-b.client, -1), 1))
		}
		return int(min(max(a.server-b.server, -1), 1))
	})
	for _, at := range visits {
		f := v.stats[at]
		player, ok := players[at.client]
		target := servers[at.server]
		switch {
		case !ok:
			left.StatsSkipped++
			continue
		case target == "":
			left.StatsNoServer++
			continue
		case f.kills == 0 && f.deaths == 0:
			left.StatsEmpty++
			continue
		}
		counted[target] = true
		last := f.updated
		if last == 0 {
			last = max(v.visits[at], player.FirstAt)
		}
		first := f.first
		if first == 0 || first > last {
			first = last
		}
		i, found := index[key{at.client, target}]
		if !found {
			i = len(plan.Stats)
			index[key{at.client, target}] = i
			plan.Stats = append(plan.Stats, database.ImportedStats{GUID: player.GUID, ServerID: target, Name: player.Name, FirstAt: first, LastAt: last})
		}
		to := &plan.Stats[i]
		to.FirstAt, to.LastAt = min(to.FirstAt, first), max(to.LastAt, last)
		to.Kills += f.kills
		to.Deaths += f.deaths
		to.Suicides += f.suicides
		to.Headshots += f.headshots
		to.Melee += f.melee
		to.Hits += max(f.hits-f.ownHits, 0)
		to.Damage += max(f.damage-f.ownDamage, 0)
		// A weapon's own row holds everything, also with attachments. What its
		// attachment rows do not explain was the bare weapon.
		bare := map[int32]part{}
		for _, w := range f.weapons {
			bare[w.id] = w
		}
		add := func(id int32, attachments string, p part) {
			name := weaponName(v.names.weapons[id], attachments)
			if v.names.weapons[id] == "" || name == "none" || p.kills <= 0 && p.deaths <= 0 && p.hits <= 0 && p.damage <= 0 {
				return
			}
			w := database.ImportedWeapon{Weapon: name, Kills: int64(max(p.kills, 0)), KilledBy: int64(max(p.deaths, 0)), Hits: int64(max(p.hits, 0)), Damage: int64(max(p.damage, 0))}
			if i := slices.IndexFunc(to.Weapons, func(x database.ImportedWeapon) bool { return x.Weapon == name }); i >= 0 {
				old := &to.Weapons[i]
				old.Kills, old.KilledBy, old.Hits, old.Damage = old.Kills+w.Kills, old.KilledBy+w.KilledBy, old.Hits+w.Hits, old.Damage+w.Damage
				return
			}
			to.Weapons = append(to.Weapons, w)
		}
		for _, w := range f.attached {
			rest := bare[w.id]
			rest.kills, rest.deaths, rest.hits, rest.damage = rest.kills-w.kills, rest.deaths-w.deaths, rest.hits-w.hits, rest.damage-w.damage
			bare[w.id] = rest
			add(w.id, v.names.combos[w.combo], w)
		}
		for _, w := range f.weapons {
			add(w.id, "", bare[w.id])
			delete(bare, w.id)
		}
		for _, l := range f.locations {
			name := v.names.locations[l.id]
			if name == "" || name == "none" {
				continue
			}
			if i := slices.IndexFunc(to.Locations, func(x database.ImportedHit) bool { return x.Location == name }); i >= 0 {
				to.Locations[i].Hits += int64(l.hits)
				to.Locations[i].Damage += int64(l.damage)
				continue
			}
			to.Locations = append(to.Locations, database.ImportedHit{Location: name, Hits: int64(l.hits), Damage: int64(l.damage)})
		}
	}
	for target := range counted {
		slices.Sort(sources[target])
		plan.StatServers = append(plan.StatServers, database.ImportedStatServer{ServerID: target, Sources: strings.Trim(fmt.Sprint(sources[target]), "[]"), CopiedAt: left.Newest})
	}
	slices.SortFunc(plan.StatServers, func(a, b database.ImportedStatServer) int { return strings.Compare(a.ServerID, b.ServerID) })
}
