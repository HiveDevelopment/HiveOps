package chat

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/roster"
)

const (
	lineLimit = 180
	maxLines  = 6
)

// refusal is an answer the player should read; the command changed nothing.
type refusal string

func (e refusal) Error() string { return string(e) }

type player struct {
	ID, GUID, Name string
	Slot           int // -1 when not on the server
	Ping           *int
	Rank           int
	Masked         bool
}

func (p player) String() string { return p.Name }

// call is one typed command while it owns the server's queue.
type call struct {
	s          *Service
	c          *compiled
	item       *command
	word, args string
	broadcast  bool
	line       ingestion.Line
	game       string
	serverID   string
	serverName string

	ctx     context.Context
	console *rcon.Console
	mapName string
	players []player
	me      player // who typed it and receives the answers
	as      player // whose view runas shows; otherwise the same as me
	changed bool   // something was already sent or stored
	after   func()
}

func (c *call) execute(ctx context.Context, console *rcon.Console) rcon.Outcome {
	c.ctx, c.console = ctx, console
	status, err := console.Status()
	if err != nil {
		return rcon.Outcome{State: "failed", Detail: "The server did not return a usable player list, so nothing was done"}
	}
	current, rows, err := roster.Connected(status)
	if err != nil {
		return rcon.Outcome{State: "failed", Detail: "The player list could not be read reliably, so nothing was done"}
	}
	ranks, err := c.s.store.ServerRanks(ctx, c.serverID)
	if err != nil {
		return rcon.Outcome{State: "failed", Detail: "In-game ranks could not be read, so nothing was done"}
	}
	known, err := c.s.store.OpenIdentities(ctx, c.serverID)
	if err != nil {
		return rcon.Outcome{State: "failed", Detail: "Player records could not be read, so nothing was done"}
	}
	c.mapName, c.me.Slot = current, -1
	for _, row := range rows {
		p := player{GUID: row.GUID, Name: row.Name, Slot: row.Slot, Ping: row.Ping}
		self := row.Slot == c.line.Slot && strings.EqualFold(row.GUID, c.line.GUID)
		// The log keeps the exact identity that ranks and history use.
		if v := known[row.GUID]; v.GUID != "" {
			p.GUID = v.GUID
		}
		if self {
			p.GUID = c.line.GUID
		}
		p.ID = identity.ID(c.game, p.GUID)
		p.Rank, p.Masked = ranks[p.ID].Level, ranks[p.ID].Masked
		c.players = append(c.players, p)
		if self {
			c.me = p
		}
	}
	if c.me.Slot < 0 {
		return rcon.Outcome{State: "failed", Detail: "The player who typed this was no longer in that slot, so nothing was done"}
	}
	c.as = c.me
	detail, err := c.run()
	var refused refusal
	switch {
	case err == nil:
		return rcon.Outcome{State: "done", Detail: detail}
	case errors.As(err, &refused):
		c.broadcast = false
		_ = c.tell(string(refused))
		return rcon.Outcome{State: "refused", Detail: string(refused)}
	case errors.Is(err, rcon.ErrNoAnswer):
		return rcon.Outcome{State: "uncertain", Detail: "Sent, but the server did not answer"}
	case errors.Is(err, rcon.ErrNotSent) && c.changed:
		return rcon.Outcome{State: "uncertain", Detail: "HiveOps stopped before this command finished"}
	case errors.Is(err, rcon.ErrNotSent):
		return rcon.Outcome{State: "failed", Detail: "The command could not be sent"}
	}
	c.s.log.Warn("a chat command failed", "server_id", c.serverID, "command", c.word)
	c.broadcast = false
	_ = c.tell(lang.T("HiveOps could not do that right now. Try again shortly."))
	return rcon.Outcome{State: "failed", Detail: "HiveOps could not complete this command"}
}

func (c *call) run() (string, error) {
	if c.item == nil || c.item.Disabled {
		return "", refusal(lang.T("There is no command called %s. Type %s for a list", c.word, c.c.name("help")))
	}
	if err := c.allowed(c.item, c.me); err != nil {
		return "", err
	}
	if c.c.RequireLogin && c.item.Rank > database.RankUser && c.item.Origin != "login" && !c.s.loggedIn(c.serverID, c.me.GUID) {
		return "", refusal(lang.T("Log in first: get a code from My account on the website, then type %s and the code", c.c.name("login")))
	}
	if c.broadcast && !c.item.Broadcast {
		c.broadcast = false
	}
	if c.broadcast || c.item.Speaks {
		if _, muted, err := c.s.store.StandingPenalty(c.ctx, c.serverID, c.me.ID, database.PenaltyMute, now()); err != nil {
			return "", err
		} else if muted {
			c.broadcast = false
			return "", refusal(lang.T("You cannot send messages while you are muted"))
		}
	}
	if c.args == "" && strings.Contains(c.item.Syntax, "<") {
		return "", c.usage()
	}
	return c.item.Run(c)
}

func (c *call) allowed(item *command, p player) error {
	if p.Rank < item.Rank {
		return refusal(lang.T("The %s command needs the %s rank", item.Name, database.RankNames[item.Rank]))
	}
	return nil
}

func (c *call) usage() error {
	return refusal(lang.T("Usage: %s", strings.TrimSpace(c.c.Prefix+c.item.Name+" "+c.item.Syntax)))
}

func (c *call) actor() database.RankedActor {
	return database.RankedActor{PlayerID: c.me.ID, Name: c.me.Name, Required: c.item.Rank}
}

func (c *compiled) name(origin string) string { return c.Prefix + c.byOrigin[origin].Name }

func now() int64 { return time.Now().UnixMilli() }

// tell answers the player who typed the command, or everybody after the
// broadcast prefix. Long answers are cut rather than flooding chat.
func (c *call) tell(lines ...string) error {
	if len(lines) > maxLines && c.item != nil && c.item.Origin != "rules" {
		lines = append(lines[:maxLines-1:maxLines-1], fmt.Sprintf("... and %d more", len(lines)-maxLines+1))
	}
	for _, line := range lines {
		var err error
		if c.broadcast {
			err = c.console.Say(line)
		} else {
			err = c.console.Tell(c.me.Slot, line)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// pack joins short entries into as few chat lines as possible.
func pack(title string, entries []string) []string {
	lines, line := []string{}, title
	for i, entry := range entries {
		if i < len(entries)-1 {
			entry += ","
		}
		if len(line)+1+len(entry) > lineLimit && line != "" {
			lines, line = append(lines, line), ""
		}
		line = strings.TrimSpace(line + " " + entry)
	}
	return append(lines, line)
}

func cut(text string) (string, string) {
	text = strings.TrimSpace(text)
	i := strings.IndexFunc(text, unicode.IsSpace)
	if i < 0 {
		return text, ""
	}
	return text[:i], strings.TrimSpace(text[i:])
}

// word takes the first argument, which may be quoted to contain spaces.
func word(text string) (value, rest string, quoted bool) {
	text = strings.TrimSpace(text)
	if inner, ok := strings.CutPrefix(text, `"`); ok {
		if value, rest, ok := strings.Cut(inner, `"`); ok {
			return strings.TrimSpace(value), strings.TrimSpace(rest), true
		}
	}
	value, rest = cut(text)
	return value, rest, false
}

func plain(name string) string { return strings.ToLower(rcon.GameText(name, 256)) }

func (c *call) match(term string, exact bool) []player {
	term = plain(term)
	same, found := []player{}, []player{}
	if term == "" {
		return found
	}
	for _, p := range c.players {
		name := plain(p.Name)
		if name == term {
			same = append(same, p)
		} else if !exact && strings.Contains(name, term) {
			found = append(found, p)
		}
	}
	if len(same) > 0 {
		return same
	}
	return found
}

func choose(found []player) (player, error) {
	if len(found) == 1 {
		return found[0], nil
	}
	names := []string{}
	for _, p := range found[:min(len(found), 6)] {
		id := "#" + strconv.Itoa(p.Slot)
		if p.Slot < 0 {
			id = "@" + p.GUID
		}
		names = append(names, id+" "+p.Name)
	}
	return player{}, refusal(lang.T("Several players match: %s", strings.Join(names, ", ")))
}

// target resolves a player in the order IW4MAdmin uses: @identity, client number,
// the whole text as a name, then only its first word. It never picks one of
// several matches. offline also searches people seen on this server before.
func (c *call) target(offline bool) (player, string, error) {
	first, rest, quoted := word(c.args)
	if guid, ok := strings.CutPrefix(first, "@"); ok && !quoted {
		for _, p := range c.players {
			if strings.EqualFold(p.GUID, guid) {
				return p, rest, nil
			}
		}
		return c.absent(guid, rest, func(p database.FoundPlayer) bool { return strings.EqualFold(p.GUID, guid) })
	}
	if slot, err := strconv.Atoi(strings.TrimPrefix(first, "#")); err == nil && !quoted && len(strings.TrimPrefix(first, "#")) < 3 && slot >= 0 {
		for _, p := range c.players {
			if p.Slot == slot {
				return p, rest, nil
			}
		}
		return player{}, "", refusal(lang.T("Nobody is in slot %d", slot))
	}
	if !quoted && rest != "" {
		if found := c.match(c.args, false); len(found) > 0 {
			p, err := choose(found)
			return p, "", err
		}
	}
	if found := c.match(first, quoted); len(found) > 0 {
		p, err := choose(found)
		return p, rest, err
	}
	if !offline {
		return player{}, "", refusal(lang.T("No player here matches %s", first))
	}
	return c.absent(first, rest, func(p database.FoundPlayer) bool { return !quoted || plain(p.Name) == plain(first) })
}

func (c *call) absent(term, rest string, keep func(database.FoundPlayer) bool) (player, string, error) {
	seen, err := c.s.store.FindPlayers(c.ctx, c.serverID, term, 20)
	if err != nil {
		return player{}, "", err
	}
	found := []player{}
	for _, v := range seen {
		if keep(v) {
			found = append(found, player{ID: v.PlayerID, GUID: v.GUID, Name: v.Name, Slot: -1})
		}
	}
	if len(found) == 0 {
		return player{}, "", refusal("No player seen on this server matches " + term)
	}
	p, err := choose(found)
	if err != nil {
		return p, "", err
	}
	held, err := c.s.store.PlayerRank(c.ctx, c.serverID, p.ID)
	p.Rank, p.Masked = held.Level, held.Masked
	return p, rest, err
}

// below refuses acting on yourself or on somebody of the same or a higher rank.
// The database checks the same rule again when the change is stored.
func (c *call) below(p player) error {
	switch {
	case p.ID == c.me.ID:
		return refusal("You cannot use this command on yourself")
	case p.Rank >= c.me.Rank:
		return refusal("You need a higher rank than " + p.Name + " to do that")
	}
	return nil
}

var lengthPattern = regexp.MustCompile(`^([0-9]{1,5})([mhdwy])[a-z]*$`)

// minutes reads lengths such as 30m, 2h, 7d or 1w.
func minutes(text string) (int64, bool) {
	m := lengthPattern.FindStringSubmatch(strings.ToLower(text))
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	n *= map[string]int64{"m": 1, "h": 60, "d": 24 * 60, "w": 7 * 24 * 60, "y": 365 * 24 * 60}[m[2]]
	return n, n > 0
}

// length is for texts that also go into staff records, which stay English.
func length(d time.Duration) string { return lang.Length("en", d) }
