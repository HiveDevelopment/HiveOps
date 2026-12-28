// Package gamescript works with the optional HiveOps script inside the game. It
// measures the log delay, shows a live radar and runs the cheat checks. All of it
// is off until an owner turns it on, and shadow mode sends the script nothing.
package gamescript

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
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

// Version is the script version this HiveOps works with.
const Version = "4"

const (
	ActionRecord = "record"
	ActionFlag   = "flag"
	ActionBan    = "ban"

	maxDetectors = 4096
	evidenceHits = 10
)

var ErrSettings = errors.New("invalid game script settings")

type settingsError string

func (e settingsError) Error() string { return string(e) }
func (e settingsError) Unwrap() error { return ErrSettings }

type Settings struct {
	// Action is the most HiveOps does about a result: record, flag or ban.
	Action string          `json:"action"`
	Checks map[string]bool `json:"checks"`
	// Live says which servers show their live match to everybody.
	Live map[string]LiveServer `json:"live"`
}

type compiled struct {
	Settings
	servers map[string]database.ScriptServer
}

func compile(v Settings, servers []database.ScriptServer) (*compiled, error) {
	if v.Action != ActionRecord && v.Action != ActionFlag && v.Action != ActionBan {
		return nil, settingsError("choose record, flag or ban")
	}
	c := &compiled{Settings{v.Action, map[string]bool{}, map[string]LiveServer{}}, map[string]database.ScriptServer{}}
	for _, name := range Checks {
		c.Checks[name] = v.Checks[name]
		delete(v.Checks, name)
	}
	if len(v.Checks) > 0 {
		return nil, settingsError("unknown cheat check")
	}
	for _, server := range servers {
		if server.Detection && !server.Enabled {
			return nil, settingsError("cheat detection needs the game script to be on for that server")
		}
		c.servers[server.ServerID] = server
		choice, ok := v.Live[server.ServerID]
		if !ok || choice.Delay == 0 {
			choice.Delay = LiveDelay
		}
		if choice.Delay < liveDelayMin || choice.Delay > liveDelayMax {
			return nil, settingsError("the live match can be shown 15 to 300 seconds late")
		}
		if choice.Public && !server.Enabled {
			return nil, settingsError("the live match needs the game script to be on for that server")
		}
		c.Live[server.ServerID] = choice
	}
	return c, nil
}

func decode(payload string) (Settings, error) {
	v := Settings{Action: ActionRecord, Checks: map[string]bool{}}
	for _, name := range Checks {
		v.Checks[name] = true
	}
	if payload == "" {
		return v, nil
	}
	if err := json.Unmarshal([]byte(payload), &v); err != nil {
		return v, errors.New("stored game script settings are unreadable")
	}
	return v, nil
}

// Health tells the owner whether the script on one server answers.
type Health struct {
	CheckedAt int64  `json:"checked_at"`
	Version   string `json:"version"`
	Error     string `json:"error"`
}

type Service struct {
	store     *database.Store
	engine    *rcon.Engine
	moderator *moderation.Manager
	following func(server string) bool
	shadow    bool
	log       *slog.Logger

	// Timing is only changed by tests.
	tick, check, radarEvery, liveEvery time.Duration

	current atomic.Pointer[compiled]
	saving  sync.Mutex
	lines   chan ingestion.Line
	dropped atomic.Int64

	mu     sync.Mutex
	health map[string]Health
	probes map[string]probe
	delays map[string]rcon.Delay
	radars map[string]*radar
	live   map[string]*live // which servers are in it never changes after Run

	// Everything below belongs to the Run goroutine.
	due     map[string]time.Time
	players map[string]map[string]*suspect // server, then lower-case GUID
}

type probe struct {
	id string
	at time.Time
}

type suspect struct {
	*detector
	seen     time.Time
	reported map[string]bool // check and verdict, once per connection
	evidence []evidence
}

// evidence is what staff see about one of the last hits.
type evidence struct {
	Weapon   string  `json:"weapon"`
	Location string  `json:"location"`
	Kill     bool    `json:"kill"`
	Distance float64 `json:"distance"`
	Snap     float64 `json:"snap"`
	Offset   float64 `json:"offset"`
}

func New(ctx context.Context, store *database.Store, shadow bool, log *slog.Logger) (*Service, error) {
	payload, servers, err := store.ScriptSettings(ctx)
	if err != nil {
		return nil, errors.New("cannot read game script settings")
	}
	settings, err := decode(payload)
	if err != nil {
		return nil, err
	}
	c, err := compile(settings, servers)
	if err != nil {
		return nil, err
	}
	s := &Service{
		store: store, shadow: shadow, log: log, following: func(string) bool { return false },
		tick: 250 * time.Millisecond, check: time.Minute, radarEvery: 2 * time.Second, liveEvery: 500 * time.Millisecond,
		lines:  make(chan ingestion.Line, 1024),
		health: map[string]Health{}, probes: map[string]probe{}, delays: map[string]rcon.Delay{}, radars: map[string]*radar{}, live: map[string]*live{},
		due: map[string]time.Time{}, players: map[string]map[string]*suspect{},
	}
	s.current.Store(c)
	return s, nil
}

// Attach supplies what the service acts with. It must be called before Run.
func (s *Service) Attach(engine *rcon.Engine, moderator *moderation.Manager, following func(server string) bool) {
	s.engine, s.moderator, s.following = engine, moderator, following
}

// Enabled reports whether an owner turned the script on for a server.
func (s *Service) Enabled(server string) bool { return s.current.Load().servers[server].Enabled }

// Live and Gap implement ingestion.Listener and never block the log reader.
func (s *Service) Live(line ingestion.Line) {
	server := s.current.Load().servers[line.ServerID]
	if !server.Enabled {
		return
	}
	switch line.Kind {
	case "script":
		if id, ok := strings.CutPrefix(line.Message, "P;"); ok {
			s.arrived(line.ServerID, id, time.Now())
			return
		}
	case "quit", "match":
	default:
		return
	}
	if !server.Detection {
		return
	}
	select {
	case s.lines <- line:
	default:
		s.dropped.Add(1)
	}
}

// Gap forgets what may no longer be the same connection.
func (s *Service) Gap(server string) {
	select {
	case s.lines <- ingestion.Line{ServerID: server, Kind: "gap"}:
	default:
	}
}

// arrived ends a delay measurement. Only the identifier just sent counts, so an
// old or invented line changes nothing.
func (s *Service) arrived(server, id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.probes[server]; ok && p.id == id {
		delete(s.probes, server)
		s.delays[server] = rcon.Delay{MS: float64(now.Sub(p.at)) / float64(time.Millisecond), MeasuredAt: now.UnixMilli()}
	}
}

// LogDelay is the last measured time from asking for a log line to reading it.
func (s *Service) LogDelay(server string) rcon.Delay {
	if !s.Enabled(server) {
		return rcon.Delay{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.delays[server]
}

// Run owns all state and stops with its context.
func (s *Service) Run(ctx context.Context) {
	reading := make(chan struct{})
	go func() { defer close(reading); s.runLive(ctx) }()
	defer func() { <-reading }()
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-s.lines:
			s.line(ctx, line)
		case now := <-ticker.C:
			s.round(ctx, now)
		}
	}
}

func (s *Service) round(ctx context.Context, now time.Time) {
	if n := s.dropped.Swap(0); n > 0 {
		s.log.Warn("game script reports were dropped because too many arrived at once", "count", n)
	}
	for id, server := range s.current.Load().servers {
		// Shadow mode sends nothing, which says nothing about the script.
		if server.Enabled && !s.shadow && !now.Before(s.due[id]) {
			s.due[id] = now.Add(s.check)
			s.visit(ctx, id)
			break // one each round, so many servers never use up the send budget
		}
	}
	s.pollRadars(ctx, now)
}

func (s *Service) report(server string, v Health) {
	v.CheckedAt = time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health[server] = v
}

// visit looks for the script and, when its log is being followed, asks for one
// log line to measure the delay.
func (s *Service) visit(ctx context.Context, server string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := s.engine.Open(ctx, rcon.Session{
		ServerID: server, ActorID: database.SystemActor, Action: "script", Priority: 20, Unrecorded: true,
		Permitted: func(context.Context) bool { return s.Enabled(server) },
		Run: func(_ context.Context, console *rcon.Console) rcon.Outcome {
			version, err := console.Dvar("hiveops_script")
			if err != nil || version == "" {
				return rcon.Outcome{State: "failed", Detail: "The game script did not answer. Check that it is installed and that a map has started since."}
			}
			if version != Version {
				return rcon.Outcome{State: "failed", Detail: "The server runs another version of the game script. Install the one that came with this HiveOps."}
			}
			if s.following(server) {
				id := rcon.ScriptID()
				_ = console.Probe(id, func() {
					s.mu.Lock()
					defer s.mu.Unlock()
					s.probes[server] = probe{id, time.Now()}
				})
			}
			return rcon.Outcome{State: "done"}
		},
		Done: func(v rcon.Outcome) {
			switch v.State {
			case "done":
				s.report(server, Health{Version: Version})
			case "failed":
				s.report(server, Health{Error: v.Detail})
			default:
				s.report(server, Health{Error: "The server could not be asked over RCON."})
			}
		},
	})
	if err != nil {
		s.report(server, Health{Error: "Nothing was sent: " + err.Error()})
	}
}

// Cheat checks.

func (s *Service) line(ctx context.Context, line ingestion.Line) {
	switch line.Kind {
	case "gap":
		delete(s.players, line.ServerID)
		return
	case "quit":
		delete(s.players[line.ServerID], strings.ToLower(line.GUID))
		return
	case "match":
		for guid, p := range s.players[line.ServerID] {
			if time.Since(p.seen) > time.Hour {
				delete(s.players[line.ServerID], guid)
			} else {
				p.newMap()
			}
		}
		return
	}
	c := s.current.Load()
	if !c.servers[line.ServerID].Detection {
		return
	}
	h, err := parseHit(line.Message)
	if err != nil || !database.RealIdentity(h.attacker) || strings.EqualFold(h.attacker, h.victim) {
		return
	}
	if s.players[line.ServerID] == nil {
		s.players[line.ServerID] = map[string]*suspect{}
	}
	here, guid := s.players[line.ServerID], strings.ToLower(h.attacker)
	p := here[guid]
	if p == nil {
		if len(here) >= maxDetectors {
			clear(here)
		}
		p = &suspect{detector: newDetector(), reported: map[string]bool{}}
		here[guid] = p
	}
	p.seen = time.Now()
	results := p.add(h)
	p.evidence = append(p.evidence, evidence{h.weapon, h.location, h.kill, h.distance, round(snapDistance(h.around[0], h.around[1], h.view)), viewOffset(h.around[1], h.around[3], h.view)})
	if len(p.evidence) > evidenceHits {
		p.evidence = p.evidence[1:]
	}
	s.judge(ctx, c, line.ServerID, h.attacker, p, results)
}

func round(v float64) float64 { return math.Round(v*100) / 100 }

// judge keeps the worst new result of one hit, as IW4MAdmin does.
func (s *Service) judge(ctx context.Context, c *compiled, server, guid string, p *suspect, results []finding) {
	var worst *finding
	for i, v := range results {
		if c.Checks[v.Check] && !p.reported[v.Check+v.Verdict] && (worst == nil || worst.Verdict == VerdictFlag && v.Verdict == VerdictBan) {
			worst = &results[i]
		}
	}
	if worst == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.act(ctx, c, server, guid, p, *worst); err != nil {
		s.log.Warn("a cheat detection result could not be recorded", "server_id", server)
		return
	}
	p.reported[worst.Check+worst.Verdict] = true
}

var checkNames = map[string]string{
	CheckOffset: "aim offset", CheckSnap: "aim snapping", CheckStrain: "fast aim changes", CheckRecoil: "no recoil",
	CheckButton: "shots without the attack button", CheckBone: "hits in one place", CheckChest: "chest hits",
}

func (s *Service) act(ctx context.Context, c *compiled, serverID, guid string, p *suspect, v finding) error {
	server, err := s.store.Server(ctx, serverID)
	if err != nil {
		return err
	}
	player := identity.ID(server.Game, guid)
	if exempt, err := s.store.Exempt(ctx, serverID, player, database.ExemptCheat); err != nil || exempt {
		return err
	}
	held, err := s.store.PlayerRank(ctx, serverID, player)
	if err != nil {
		return err
	}
	open, err := s.store.OpenConnections(ctx, serverID)
	if err != nil {
		return err
	}
	name := open[strings.ToLower(guid)].Name
	if name == "" {
		name = guid
	}
	kind := ""
	if c.Action == ActionBan && v.Verdict == VerdictBan {
		kind = database.PenaltyBan
	} else if c.Action != ActionRecord {
		kind = database.PenaltyFlag
	}
	list, err := json.Marshal(p.evidence)
	if err != nil {
		return err
	}
	result := database.Detection{ServerID: serverID, PlayerID: player, Name: identity.Name(name, guid), Check: v.Check, Verdict: v.Verdict, Value: round(v.Value), Hits: v.Hits, Location: v.Location, Evidence: list, State: "recorded", CreatedAt: time.Now().UnixMilli()}
	switch {
	case s.shadow:
		result.State = "shadow"
	case kind == "":
	case held.Level > database.RankUser:
		// Trusted players and staff are for the owner to judge.
		result.State = "ranked"
	default:
		request := database.PenaltyRequest{PlayerID: player, ServerID: serverID, Kind: kind, Reason: "Cheating detected", Confirm: true}
		if kind == database.PenaltyFlag {
			request.Reason = "Cheat detection: " + checkNames[v.Check]
		}
		_, err := s.moderator.IssueAutomatic(ctx, request)
		switch {
		case err == nil && kind == database.PenaltyBan:
			result.State = "banned"
		case err == nil:
			result.State = "flagged"
		case errors.Is(err, database.ErrPenaltyConflict): // already flagged or banned
		default:
			result.State = "failed"
		}
	}
	return s.store.AddDetection(ctx, result)
}

// Settings page.

type Document struct {
	Settings
	Servers []database.ScriptServer `json:"servers"`
}
type Overview struct {
	Settings Document          `json:"settings"`
	Health   map[string]Health `json:"health"`
	// LiveHealth is about the live match files, which need no RCON.
	LiveHealth map[string]LiveHealth `json:"live_health"`
	Shadow     bool                  `json:"shadow_mode"`
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	_, servers, err := s.store.ScriptSettings(ctx)
	v := Overview{Settings: Document{s.current.Load().Settings, servers}, Health: map[string]Health{}, LiveHealth: map[string]LiveHealth{}, Shadow: s.shadow}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, health := range s.health {
		if s.Enabled(id) {
			v.Health[id] = health
		}
	}
	for _, server := range servers {
		if !server.Enabled {
			continue
		}
		if l := s.live[server.ServerID]; l != nil {
			v.LiveHealth[server.ServerID] = l.health()
		} else {
			v.LiveHealth[server.ServerID] = LiveHealth{Detail: "HiveOps does not read this server's game log from a local file, so it cannot find the live match files."}
		}
	}
	return v, err
}

func (s *Service) Save(ctx context.Context, actor string, v Document) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	_, known, err := s.store.ScriptSettings(ctx)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, server := range known {
		names[server.ServerID] = true
	}
	for _, server := range v.Servers {
		if !names[server.ServerID] {
			return settingsError("the server list changed; reload the page")
		}
		delete(names, server.ServerID)
	}
	c, err := compile(v.Settings, v.Servers)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(c.Settings)
	if err != nil {
		return err
	}
	if err = s.store.SaveScriptSettings(ctx, actor, string(payload), v.Servers); err != nil {
		return err
	}
	s.current.Store(c)
	return nil
}
