package iw4madmin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/roster"
)

const (
	gameUnknown = 0
	gameIW4     = 2

	levelBanned  = -1
	levelCreator = 7
	levelConsole = 8

	kindUnban  = 6
	kindUnflag = 8
	kindUnmute = 11

	// IW4MAdmin ends a penalty and records who did it moments apart.
	removalWindow = 10_000
)

var kinds = map[int64]string{1: database.PenaltyWarn, 2: database.PenaltyFlag, 3: database.PenaltyKick, 4: database.PenaltyTempBan, 5: database.PenaltyBan, 9: database.PenaltyMute, 10: database.PenaltyTempMute}

// Mapping names the HiveOps server that each IW4MAdmin server became.
type Mapping map[int64]string

// Match pairs servers as the owner chose, then by exactly the same address and
// port, then by the same name. Anything else needs the owner's word, because a
// wrong pair would show players to wrong staff. It also says how each was paired.
func (v *Snapshot) Match(servers []database.Server, chosen Mapping) (Mapping, map[int64]string, error) {
	known := map[string]database.Server{}
	for _, s := range servers {
		known[s.ID] = s
	}
	result, how := Mapping{}, map[int64]string{}
	for id, target := range chosen {
		if !slices.ContainsFunc(v.Servers, func(s Server) bool { return s.ID == id }) {
			return nil, nil, fmt.Errorf("IW4MAdmin has no server with the number %d", id)
		}
		if known[target].ID == "" {
			return nil, nil, errors.New("a server mapping names a HiveOps server that does not exist")
		}
		result[id], how[id] = target, PairedByOwner
	}
	for _, old := range v.Servers {
		if result[old.ID] != "" {
			continue
		}
		for _, s := range servers {
			if old.Endpoint != "" && strings.EqualFold(old.Endpoint, fmt.Sprintf("%s:%d", s.Address, s.Port)) {
				result[old.ID], how[old.ID] = s.ID, PairedByAddress
			}
		}
		if result[old.ID] == "" && (old.Game == gameIW4 || old.Game == -2) {
			if id := sameName(old.Name, slices.DeleteFunc(slices.Clone(servers), func(s database.Server) bool { return s.Game != "iw4x" })); id != "" {
				result[old.ID], how[old.ID] = id, PairedByName
			}
		}
	}
	for id, target := range result {
		i := slices.IndexFunc(v.Servers, func(s Server) bool { return s.ID == id })
		if known[target].Game != "iw4x" || v.Servers[i].Game != gameIW4 && v.Servers[i].Game != -2 {
			return nil, nil, fmt.Errorf("IW4MAdmin server %d is not an IW4x server here and there", id)
		}
	}
	return result, how, nil
}

// Notes on what stays behind or needs a person's judgement.
type Leftovers struct {
	OtherGames, UnknownGame, Generated, NoServer int
	SharedNames                                  int
	Reports, Removals, Unsupported               int
	PenaltiesWithoutPlayer                       int
	Shortened, DetectionDetails, Covered         int
	LiftTimeUnknown                              int
	UnreadableNotes                              int
	ChatCommands, ChatSkipped, ChatNoServer      int
	StatsNoServer, StatsSkipped, StatsEmpty      int
	Creators                                     []string
	// Accounts banned here because IW4MAdmin blocks them for another one's ban.
	Linked int
	// Accounts linked to a banned one that IW4MAdmin still lets play.
	LinkedFree int
	// Marked as banned, but no standing ban covers them. IW4MAdmin clears these
	// itself when the player joins.
	MarkedOnly []string
	Others     map[string]int64
	Newest     int64
}

// guid writes an ID as IW4x game logs do: 16 lower-case digits, zeros included.
func guid(network int64) string { return fmt.Sprintf("%016x", uint64(network)) }

// generated reports IDs IW4MAdmin made up from a name, as it does for bots. Its
// name hash is a 32-bit number, while real IW4x IDs are 64 bits wide.
func generated(network int64) bool { return network >= math.MinInt32 && network <= math.MaxInt32 }

func hash(parts ...any) string {
	sum := sha256.Sum256([]byte("iw4madmin\x00" + fmt.Sprintf("%q", fmt.Sprint(parts...)) + fmt.Sprintf("%q", parts)))
	return hex.EncodeToString(sum[:])
}

func oneLine(text string, limit int) (string, bool) {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, ""))), " ")
	if utf8.RuneCountInString(text) > limit {
		return string([]rune(text)[:limit]), true
	}
	return text, false
}

// Plan translates the snapshot. It touches no database, so the same snapshot and
// time always give the same plan.
func (v *Snapshot) Plan(servers Mapping, now int64) (database.ImportPlan, Leftovers) {
	var plan database.ImportPlan
	left := Leftovers{Others: v.others}
	// Older IW4MAdmin versions did not store a player's game. It is certain only
	// when every server this IW4MAdmin has ever had runs the same game.
	onlyIW4 := len(v.Servers) > 0 && !slices.ContainsFunc(v.Servers, func(s Server) bool { return s.Game != gameIW4 })
	names, byLink, sharing := map[int64]string{}, map[int64][]alias{}, map[int64]int{}
	for _, a := range v.aliases {
		names[a.id] = a.name
		byLink[a.link] = append(byLink[a.link], a)
	}
	for _, list := range byLink {
		slices.SortFunc(list, func(a, b alias) int {
			if a.added != b.added {
				return int(min(max(a.added-b.added, -1), 1))
			}
			return int(min(max(a.id-b.id, -1), 1))
		})
	}
	for _, c := range v.clients {
		sharing[c.link]++
	}
	seen := map[int64][]visit{}
	for key := range v.visits {
		seen[key.client] = append(seen[key.client], key)
	}
	players, everyone := map[int64]database.ImportedPlayer{}, map[int64]client{}
	for _, c := range v.clients {
		everyone[c.id] = c
		left.Newest = max(left.Newest, c.last)
		if c.level == levelConsole || c.id == 1 {
			continue
		}
		switch {
		case c.game == gameUnknown && !onlyIW4:
			left.UnknownGame++
			continue
		case c.game != gameIW4 && c.game != gameUnknown:
			left.OtherGames++
			continue
		case generated(c.network):
			left.Generated++
			continue
		}
		p := database.ImportedPlayer{GUID: guid(c.network), Masked: c.masked}
		p.Name = identity.Name(names[c.alias], p.GUID)
		if c.level >= database.RankTrusted && c.level <= database.RankOwner {
			p.Rank = int(c.level)
		} else if c.level == levelCreator {
			left.Creators = append(left.Creators, p.Name)
		}
		// Names belong to an account link. When accounts share one, only the
		// current name is certain to be this player's own.
		p.FirstAt, p.LastAt = c.last, c.last
		if list := byLink[c.link]; sharing[c.link] == 1 && len(list) > 0 && list[0].added > 0 {
			p.FirstAt = min(p.FirstAt, list[0].added)
		}
		history := []alias{}
		if sharing[c.link] == 1 {
			history = byLink[c.link]
		}
		last := map[string]int64{}
		for _, key := range seen[c.id] {
			if target := servers[key.server]; target != "" {
				last[target] = max(last[target], v.visits[key])
			}
		}
		for target, when := range last {
			if when == 0 {
				when = c.last
			}
			// IW4MAdmin stores a name again for every address it was used from. Its
			// first use is enough. Names taken after the last visit were not seen here.
			final, latest, current := p.Name, "", false
			recorded := map[string]bool{}
			for _, a := range history {
				if a.added == 0 || a.added > when {
					continue
				}
				latest, current = identity.Name(a.name, p.GUID), current || a.id == c.alias
				if !recorded[latest] {
					recorded[latest] = true
					p.Names = append(p.Names, database.ImportedName{ServerID: target, Name: latest, At: a.added})
				}
			}
			if latest != "" && !current {
				final = latest
			}
			if when > 0 {
				p.Names = append(p.Names, database.ImportedName{ServerID: target, Name: final, At: when})
			}
		}
		slices.SortStableFunc(p.Names, func(a, b database.ImportedName) int { return strings.Compare(a.ServerID, b.ServerID) })
		if len(p.Names) == 0 {
			left.NoServer++
		}
		players[c.id] = p
		plan.Players = append(plan.Players, p)
	}
	for link, n := range sharing {
		if n > 1 {
			current := 0
			for _, c := range v.clients {
				if c.link == link {
					current++
				}
			}
			left.SharedNames += max(len(byLink[link])-current, 0)
		}
	}
	// staff names whoever acted. IW4MAdmin itself is client 1.
	staff := func(id int64) (actorID, name string) {
		c, ok := everyone[id]
		if !ok || id == 1 || c.level == levelConsole {
			return database.ImportActor, "IW4MAdmin"
		}
		name, _ = oneLine(identity.Name(names[c.alias], "Unknown"), 64)
		if p, ok := players[id]; ok {
			return identity.ID("iw4x", p.GUID), name
		}
		return database.ImportActor, name
	}
	removals := map[int64][]penalty{}
	for _, p := range v.penalties {
		if p.kind == kindUnban || p.kind == kindUnflag || p.kind == kindUnmute {
			removals[p.offender] = append(removals[p.offender], p)
		}
	}
	type family struct {
		client int64
		name   string
	}
	standing := map[family][]int{}
	banned := map[int64]bool{}
	sources := map[int64]database.ImportedPenalty{} // imported bans by IW4MAdmin number
	for _, p := range v.penalties {
		kind := kinds[p.kind]
		switch {
		case p.kind == kindUnban || p.kind == kindUnflag || p.kind == kindUnmute:
			left.Removals++
			continue
		case p.kind == 0:
			left.Reports++
			continue
		case kind == "":
			left.Unsupported++
			continue
		}
		player, ok := players[p.offender]
		if !ok {
			left.PenaltiesWithoutPlayer++
			continue
		}
		item := database.ImportedPenalty{ID: hash("penalty", player.GUID, p.id, p.kind, p.when), GUID: player.GUID, Name: player.Name, Kind: kind, CreatedAt: p.when, Automatic: p.punisher == 1 || p.automated != ""}
		var short bool
		if item.Reason, short = oneLine(p.offense, 200); short {
			left.Shortened++
		}
		if item.Reason == "" {
			item.Reason = "No reason was recorded in IW4MAdmin"
		}
		if p.automated != "" {
			left.DetectionDetails++
		}
		item.ActorID, item.ActorName = staff(p.punisher)
		lasting := kind != database.PenaltyWarn && kind != database.PenaltyKick
		temporary := kind == database.PenaltyTempBan || kind == database.PenaltyTempMute
		if lasting {
			item.ExpiresAt = p.expires
			ended := p.expires != 0 && p.expires <= now
			// Unmuting only moves the end of a mute, so an ended lasting mute was
			// lifted. Anything else still marked active simply ran out.
			if !p.active || ended && kind == database.PenaltyMute {
				item.LiftedAt, item.LiftedBy, item.LiftedName, item.LiftReason = p.expires, database.ImportActor, "IW4MAdmin", "Ended in IW4MAdmin"
				if !ended {
					item.LiftedAt, item.LiftReason = now, "Already ended in IW4MAdmin; when was not recorded"
					left.LiftTimeUnknown++
				} else {
					for _, r := range removals[p.offender] {
						gap := r.when - p.expires
						fits := r.kind == kindUnban || r.kind == kindUnflag && kind == database.PenaltyFlag || r.kind == kindUnmute && (kind == database.PenaltyMute || kind == database.PenaltyTempMute)
						if fits && gap >= -removalWindow && gap <= removalWindow {
							item.LiftedBy, item.LiftedName = staff(r.punisher)
							if reason, _ := oneLine(r.offense, 200); reason != "" {
								item.LiftReason = reason
							}
							break
						}
					}
				}
				if !temporary {
					item.ExpiresAt = 0
				}
			}
			if item.Standing(now) {
				key := family{p.offender, strings.TrimPrefix(kind, "temp")}
				standing[key] = append(standing[key], len(plan.Penalties))
				if key.name == database.PenaltyBan {
					banned[p.offender] = true
				}
			}
		}
		if kind == database.PenaltyBan || kind == database.PenaltyTempBan {
			sources[p.id] = item
		}
		plan.Penalties = append(plan.Penalties, item)
	}
	// HiveOps keeps one standing penalty of a kind, so that lifting it is enough.
	for _, list := range standing {
		best := list[0]
		for _, i := range list[1:] {
			if plan.Penalties[i].Outlasts(plan.Penalties[best]) {
				best = i
			}
		}
		for _, i := range list {
			if i != best {
				p := &plan.Penalties[i]
				p.LiftedAt, p.LiftedBy, p.LiftedName, p.LiftReason = now, database.ImportActor, "IW4MAdmin", "Covered by another one from IW4MAdmin that lasts at least as long"
				left.Covered++
			}
		}
	}
	covered := v.linkedBans(&plan, players, banned, sources, now)
	left.Linked = len(covered)
	bannedLinks := map[int64]bool{}
	for id := range banned {
		bannedLinks[everyone[id].link] = true
	}
	for _, c := range v.clients {
		p, ok := players[c.id]
		switch {
		case !ok || banned[c.id] || covered[c.id]:
		case c.level == levelBanned:
			left.MarkedOnly = append(left.MarkedOnly, p.Name)
		case bannedLinks[c.link]:
			left.LinkedFree++
		}
	}
	for _, n := range v.notes {
		var body struct {
			Note           string
			OriginEntityId int64
			ModifiedDate   string
		}
		player, ok := players[n.client]
		if json.Unmarshal([]byte(n.value), &body) != nil {
			left.UnreadableNotes++
			continue
		}
		when, err := parseTime(body.ModifiedDate)
		text := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' {
				return -1
			}
			return r
		}, strings.ToValidUTF8(body.Note, "")))
		if text == "" {
			continue // IW4MAdmin clears a note by saving an empty one.
		}
		if !ok || err != nil || at(when) == 0 {
			left.UnreadableNotes++
			continue
		}
		author, name := staff(body.OriginEntityId)
		// Long notes continue in the next one, so nothing is cut off.
		for part, runes := 0, []rune(text); len(runes) > 0; part++ {
			n := min(len(runes), 500)
			plan.Notes = append(plan.Notes, database.ImportedNote{ID: hash("note", player.GUID, at(when), text, part), GUID: player.GUID, Note: string(runes[:n]), AuthorID: author, AuthorName: name, CreatedAt: at(when)})
			runes = runes[n:]
		}
	}
	v.planStats(&plan, &left, players, servers)
	home := map[int64]string{}
	for _, old := range v.Servers {
		name, _ := oneLine(strings.NewReplacer("^:", "", "^;", "").Replace(roster.PlainText(old.Name)), 255)
		plan.Servers = append(plan.Servers, database.ImportedServer{ID: fmt.Sprint(database.ImportedServerPrefix, old.ID), Name: name, PairedWith: servers[old.ID]})
		if home[old.ID] = servers[old.ID]; home[old.ID] == "" {
			home[old.ID] = fmt.Sprint(database.ImportedServerPrefix, old.ID)
		}
	}
	for _, m := range v.chat {
		player, ok := players[m.client]
		if !ok || home[m.server] == "" || m.at == 0 {
			left.ChatSkipped++
			continue
		}
		text, ok := pipeline.PublicChat(strings.ToValidUTF8(m.text, ""))
		if !ok {
			left.ChatCommands++
			continue
		}
		if servers[m.server] == "" {
			left.ChatNoServer++
		}
		plan.Chat = append(plan.Chat, database.ImportedChat{ID: hash("chat", player.GUID, m.id, m.at)[:32], GUID: player.GUID, ServerID: home[m.server], Message: text, At: m.at, Position: m.id})
	}
	return plan, left
}

// linkedBans gives an own ban to every account that IW4MAdmin blocks because of
// somebody else's, following its CanConnect and GetActivePenaltiesAsync:
//   - a ban names the account's ID;
//   - no penalty names its ID, and a ban covers its account link or the link of
//     an account that used one of the same addresses;
//   - it is marked as banned and used an address that a permanent ban names.
//
// IW4MAdmin also turns away anyone who joins from an address a ban names. That
// blocks the address and not the account, so such players are not banned. Ended
// bans are planned too, so that a later copy can end an earlier import.
func (v *Snapshot) linkedBans(plan *database.ImportPlan, players map[int64]database.ImportedPlayer, banned map[int64]bool, sources map[int64]database.ImportedPenalty, now int64) map[int64]bool {
	byLink, byNetwork, byAddress := map[int64][]int64{}, map[int64][]int64{}, map[int64][]int64{}
	inForce := map[int64]bool{}
	for _, p := range v.penalties {
		kind := kinds[p.kind]
		inForce[p.id] = kind != "" && kind != database.PenaltyWarn && kind != database.PenaltyKick && p.active && (p.expires == 0 || p.expires > now)
		if _, ok := sources[p.id]; ok && p.link != 0 {
			byLink[p.link] = append(byLink[p.link], p.id)
		}
	}
	named := map[int64]bool{} // IDs with any penalty in force, which IW4MAdmin then goes by
	for _, c := range v.covers {
		named[c.network] = named[c.network] || inForce[c.penalty]
		if ban, ok := sources[c.penalty]; ok {
			byNetwork[c.network] = append(byNetwork[c.network], c.penalty)
			if c.address != 0 && ban.Kind == database.PenaltyBan {
				byAddress[c.address] = append(byAddress[c.address], c.penalty)
			}
		}
	}
	addresses, users := map[int64][]int64{}, map[int64][]int64{}
	for _, a := range v.aliases {
		if a.address != 0 {
			addresses[a.link] = append(addresses[a.link], a.address)
			if len(byLink[a.link]) > 0 {
				users[a.address] = append(users[a.address], a.link)
			}
		}
	}
	covered := map[int64]bool{}
	for _, c := range v.clients {
		player, ok := players[c.id]
		if !ok {
			continue
		}
		blocks := map[int64]bool{} // ban, and whether it blocks this account today
		add := func(list []int64, today bool) {
			for _, id := range list {
				blocks[id] = blocks[id] || today
			}
		}
		add(byNetwork[c.network], true)
		add(byLink[c.link], !named[c.network])
		for _, address := range addresses[c.link] {
			for _, link := range users[address] {
				add(byLink[link], !named[c.network])
			}
			add(byAddress[address], c.level == levelBanned)
		}
		list := []database.ImportedPenalty{}
		best := -1
		for id, today := range blocks {
			ban := sources[id]
			if ban.GUID == player.GUID {
				continue
			}
			const note = " (linked account)"
			reason, _ := oneLine(ban.Reason, 200-len(note))
			ban.ID, ban.GUID, ban.Name, ban.Reason, ban.Linked = hash("linked", player.GUID, ban.ID), player.GUID, player.Name, reason+note, true
			if ban.Standing(now) && (!today || banned[c.id]) {
				ban.LiftedAt, ban.LiftedBy, ban.LiftedName, ban.LiftReason = now, database.ImportActor, "IW4MAdmin", "IW4MAdmin no longer blocks this account for it"
			}
			list = append(list, ban)
		}
		// The order of a map is random, the plan must not be.
		slices.SortFunc(list, func(a, b database.ImportedPenalty) int { return strings.Compare(a.ID, b.ID) })
		for i, ban := range list {
			if ban.Standing(now) && (best < 0 || ban.Outlasts(list[best])) {
				best = i
			}
		}
		for i, ban := range list {
			if i != best && ban.Standing(now) {
				ban.LiftedAt, ban.LiftedBy, ban.LiftedName, ban.LiftReason = now, database.ImportActor, "IW4MAdmin", "Covered by another one from IW4MAdmin that lasts at least as long"
			}
			plan.Penalties = append(plan.Penalties, ban)
		}
		if best >= 0 {
			covered[c.id] = true
		}
	}
	return covered
}
