package chat

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

const (
	lineQueue  = 256
	perServer  = 8               // commands waiting or running on one server
	burst      = 5               // commands one player may send at once
	refill     = 4 * time.Second // then one more every four seconds
	maxPlayers = 4096
)

type Service struct {
	store     *database.Store
	engine    *rcon.Engine
	moderator *moderation.Manager
	shadow    bool
	log       *slog.Logger
	started   time.Time
	control   func(restart bool)
	onReport  func(database.Report)
	pictures  func() bool
	script    func(server string) bool
	extras    Extras
	mapDelay  time.Duration

	lines   chan ingestion.Line
	dropped atomic.Int64
	current atomic.Pointer[compiled]
	saving  sync.Mutex

	mu      sync.Mutex
	active  map[string]int
	budgets map[string]budget
	logins  map[string]map[string]bool // server, then lower-case GUID
	codes   codes
}

type budget struct {
	tokens float64
	at     time.Time
}

// New loads the settings and closes the records of interrupted commands. The
// service can be given to the log readers before it runs.
func New(ctx context.Context, store *database.Store, shadow bool, log *slog.Logger) (*Service, error) {
	s := &Service{store: store, shadow: shadow, log: log, started: time.Now(), mapDelay: 5 * time.Second, lines: make(chan ingestion.Line, lineQueue), active: map[string]int{}, budgets: map[string]budget{}, logins: map[string]map[string]bool{}, codes: newCodes()}
	if err := store.RecoverChatCommands(ctx); err != nil {
		return nil, errors.New("cannot recover interrupted chat command records")
	}
	payload, servers, err := store.ChatSettings(ctx)
	if err != nil {
		return nil, errors.New("cannot read chat command settings")
	}
	settings, err := decode(payload)
	if err != nil {
		return nil, err
	}
	settings.giveWay()
	c, err := compile(settings, servers)
	if err != nil {
		return nil, err
	}
	s.current.Store(c)
	return s, nil
}

// Attach supplies what commands need to act. control stops or restarts HiveOps.
func (s *Service) Attach(engine *rcon.Engine, moderator *moderation.Manager, control func(restart bool)) {
	s.engine, s.moderator, s.control = engine, moderator, control
}

// OnReport registers what hears about new player reports. Call it before Run.
func (s *Service) OnReport(notify func(database.Report)) { s.onReport = notify }

// Pictures tells whether players may set a profile picture. Call it before Run.
func (s *Service) Pictures(on func() bool) { s.pictures = on }

// Script tells whether a server has the HiveOps game script. Call it before Run.
func (s *Service) Script(on func(server string) bool) { s.script = on }

// Live and Gap implement ingestion.Listener and never block the log reader.
func (s *Service) Live(line ingestion.Line) {
	switch line.Kind {
	case "join", "quit":
		s.forget(line.ServerID, line.GUID)
		return
	case "chat":
	default:
		return
	}
	c := s.current.Load()
	if !c.servers[line.ServerID].Enabled || !c.isCommand(line.Message) {
		return
	}
	select {
	case s.lines <- line:
	default:
		s.dropped.Add(1)
	}
}
func (s *Service) Gap(server string) {
	s.mu.Lock()
	delete(s.logins, server)
	s.mu.Unlock()
}

func (c *compiled) isCommand(message string) bool {
	return strings.HasPrefix(message, c.Prefix) || strings.HasPrefix(message, c.BroadcastPrefix)
}

// Hidden keeps typed commands out of public chat whatever prefix is configured.
func (s *Service) Hidden(message string) bool { return s.current.Load().isCommand(message) }

func (s *Service) forget(server, guid string) {
	s.mu.Lock()
	delete(s.logins[server], strings.ToLower(guid))
	s.mu.Unlock()
}
func (s *Service) loggedIn(server, guid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins[server][strings.ToLower(guid)]
}
func (s *Service) logIn(server, guid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logins[server] == nil {
		s.logins[server] = map[string]bool{}
	}
	if len(s.logins[server]) < 128 {
		s.logins[server][strings.ToLower(guid)] = true
	}
}

// Run handles queued lines until the context ends.
func (s *Service) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-s.lines:
			if n := s.dropped.Swap(0); n > 0 {
				s.log.Warn("chat commands were dropped because too many arrived at once", "count", n)
			}
			s.accept(ctx, line)
		}
	}
}

// allow gives each player a small budget. The bans of a busy server share its
// command queue with chat, so chat can never fill it.
func (s *Service) allow(player string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.budgets[player]
	if !ok {
		if len(s.budgets) >= maxPlayers {
			clear(s.budgets)
		}
		b = budget{burst, now}
	}
	b.tokens = min(burst, b.tokens+now.Sub(b.at).Seconds()/refill.Seconds())
	b.at = now
	ok = b.tokens >= 1
	if ok {
		b.tokens--
	}
	s.budgets[player] = b
	return ok
}
func (s *Service) reserve(server string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[server] >= perServer {
		return false
	}
	s.active[server]++
	return true
}
func (s *Service) release(server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[server]--; s.active[server] <= 0 {
		delete(s.active, server)
	}
}

func (s *Service) enabled(server string) bool { return s.current.Load().servers[server].Enabled }

func (s *Service) accept(ctx context.Context, line ingestion.Line) {
	c := s.current.Load()
	if !c.servers[line.ServerID].Enabled || !database.RealIdentity(line.GUID) {
		return
	}
	broadcast := strings.HasPrefix(line.Message, c.BroadcastPrefix)
	text := strings.TrimPrefix(line.Message, c.BroadcastPrefix)
	if !broadcast {
		text = strings.TrimPrefix(line.Message, c.Prefix)
	}
	word, args := cut(text)
	word = strings.ToLower(word)
	if !commandWord.MatchString(word) {
		return
	}
	step, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	server, err := s.store.Server(step, line.ServerID)
	if err != nil {
		return
	}
	player := identity.ID(server.Game, line.GUID)
	if !s.allow(player, time.Now()) {
		return
	}
	item := c.byName[word]
	if item == nil {
		item = s.extra(c, line.ServerID, word)
	}
	if item == nil && broadcast {
		return // "@somebody" is ordinary chat, not a mistyped command
	}
	record := database.ChatCommand{EventID: line.EventID, ServerID: line.ServerID, PlayerID: player, Name: identity.Name(line.Name, line.GUID), Command: word, Arguments: identity.Name(args, ""), State: "running", CreatedAt: line.ObservedAt}
	if item != nil {
		if c.byName[word] != nil {
			record.Command = item.Origin
		}
		if item.Private && args != "" {
			record.Arguments = "(not stored)"
		}
	}
	if s.shadow {
		// Another tool may be answering the same chat, so this only keeps a record.
		record.State, record.Detail, record.FinishedAt = "shadow", "Shadow mode is on, so nothing was done", time.Now().UnixMilli()
	}
	claimed, err := s.store.ClaimChatCommand(step, record)
	if err != nil {
		s.log.Warn("a chat command could not be recorded, so it was not run", "server_id", line.ServerID)
		return
	}
	if !claimed || s.shadow {
		return
	}
	if !s.reserve(line.ServerID) {
		s.finish(line.EventID, rcon.Outcome{State: "failed", Detail: "Too many commands were waiting on this server"})
		return
	}
	run := &call{s: s, c: c, item: item, word: word, args: args, broadcast: broadcast, line: line, game: server.Game, serverID: server.ID, serverName: server.Name}
	err = s.engine.Open(step, rcon.Session{
		ServerID: line.ServerID, ActorID: player, Action: database.ChatAction, Priority: 9, Lifetime: 30 * time.Second,
		Permitted: func(context.Context) bool { return s.enabled(line.ServerID) },
		Run:       run.execute,
		Done: func(outcome rcon.Outcome) {
			s.release(line.ServerID)
			s.finish(line.EventID, outcome)
			if run.after != nil {
				run.after()
			}
		},
	})
	if err != nil {
		s.release(line.ServerID)
		state := "failed"
		if errors.Is(err, rcon.ErrControlDisabled) || errors.Is(err, rcon.ErrLocked) {
			state = "blocked"
		}
		s.finish(line.EventID, rcon.Outcome{State: state, Detail: "Nothing was sent: " + err.Error()})
	}
}

// finish outlives the work it describes, but not an unavailable database.
func (s *Service) finish(id string, outcome rcon.Outcome) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.store.FinishChatCommand(ctx, id, outcome.State, outcome.Detail, time.Now().UnixMilli()); err != nil {
		s.log.Warn("a chat command outcome could not be recorded")
	}
}

// CommandInfo describes one command for the settings and help pages.
type CommandInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Alias       string `json:"alias"`
	Syntax      string `json:"syntax"`
	Description string `json:"description"`
	Rank        int    `json:"rank"`
	RankName    string `json:"rank_name"`
	DefaultRank int    `json:"default_rank"`
	FixedRank   bool   `json:"fixed_rank"`
	Disabled    bool   `json:"disabled"`
	// Only names the servers that have a plugin's command.
	Only []string `json:"only,omitempty"`
}
type Help struct {
	Prefix          string        `json:"prefix"`
	BroadcastPrefix string        `json:"broadcast_prefix"`
	Commands        []CommandInfo `json:"commands"`
}

// Help lists what players can type. Disabled commands appear only for the owner.
func (s *Service) Help(all bool) Help {
	c := s.current.Load()
	result := Help{Prefix: c.Prefix, BroadcastPrefix: c.BroadcastPrefix, Commands: []CommandInfo{}}
	for _, v := range c.list {
		if v.Disabled && !all {
			continue
		}
		result.Commands = append(result.Commands, v.info())
	}
	return result
}

func (v *command) info() CommandInfo {
	return CommandInfo{ID: v.Origin, Name: v.Name, Alias: v.Alias, Syntax: v.Syntax, Description: v.Text, Rank: v.Rank, RankName: database.RankNames[v.Rank], DefaultRank: v.Default, FixedRank: v.Fixed, Disabled: v.Disabled}
}

// Reasons lists what staff can pick for a penalty on the given servers.
type Reasons struct {
	Presets []Reason            `json:"presets"`
	Rules   []string            `json:"rules"`
	Servers map[string][]string `json:"servers"`
}

func (s *Service) Reasons(visible map[string]bool) Reasons {
	c := s.current.Load()
	v := Reasons{Presets: append([]Reason{}, c.Settings.Reasons...), Rules: append([]string{}, c.Rules...), Servers: map[string][]string{}}
	for id := range visible {
		if rules := c.servers[id].Rules; len(rules) > 0 {
			v.Servers[id] = rules
		}
	}
	return v
}

// Reason expands a preset or rule number. An empty server means all of them.
func (s *Service) Reason(server, text string) string { return s.current.Load().reason(server, text) }

// Command returns what players type for one command, prefix included.
func (s *Service) Command(origin string) string { return s.current.Load().name(origin) }
func (s *Service) Enabled(server string) bool   { return s.enabled(server) }

// Available reports whether players on a server can type one command.
func (s *Service) Available(server, origin string) bool {
	c := s.current.Load()
	return !s.shadow && c.servers[server].Enabled && !c.byOrigin[origin].Disabled
}
func (s *Service) WebsiteCodes() bool { return s.current.Load().WebsiteCodes }

type Document struct {
	Settings
	Servers []database.ChatServer `json:"servers"`
}

func (s *Service) Settings(ctx context.Context) (Document, error) {
	_, servers, err := s.store.ChatSettings(ctx)
	return Document{s.current.Load().Settings, servers}, err
}

// Save validates and stores a complete replacement, then applies it at once.
func (s *Service) Save(ctx context.Context, actor string, v Document) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	_, known, err := s.store.ChatSettings(ctx)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, server := range known {
		names[server.ServerID] = server.Name
	}
	seen := map[string]bool{}
	for _, server := range v.Servers {
		if _, ok := names[server.ServerID]; !ok || seen[server.ServerID] {
			return settingsError("the server list changed; reload the page")
		}
		seen[server.ServerID] = true
	}
	c, err := compile(v.Settings, v.Servers)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(c.Settings)
	if err != nil {
		return err
	}
	servers := make([]database.ChatServer, 0, len(c.servers))
	for _, server := range v.Servers {
		servers = append(servers, c.servers[server.ServerID])
	}
	if err = s.store.SaveChatSettings(ctx, actor, string(payload), servers); err != nil {
		return err
	}
	s.current.Store(c)
	return nil
}

// announce queues one message on another server under the same rank rule.
func (s *Service) announce(ctx context.Context, server string, actor database.RankedActor, text string) error {
	return s.engine.Open(ctx, rcon.Session{ServerID: server, ActorID: actor.PlayerID, Action: database.ChatAction, Priority: 9,
		Permitted: func(ctx context.Context) bool {
			held, err := s.store.PlayerRank(ctx, server, actor.PlayerID)
			return err == nil && held.Level >= actor.Required && s.enabled(server)
		},
		Run: func(_ context.Context, console *rcon.Console) rcon.Outcome {
			if err := console.Say(text); err != nil {
				return rcon.Outcome{State: "uncertain", Detail: "The announcement was not confirmed"}
			}
			return rcon.Outcome{State: "sent", Detail: "The server answered the announcement"}
		},
		Done: func(rcon.Outcome) {}})
}
