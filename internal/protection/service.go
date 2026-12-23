package protection

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/roster"
)

const (
	RuleName     = "name"
	RuleReserved = "reserved"
	RuleRange    = "range"
	RuleEvasion  = "evasion"
	RuleVPN      = "vpn"
	RuleLanguage = "language"

	maxVerdicts = 10_000
)

type Options struct {
	Countries *Countries
	Ranges    *Ranges
	// MaxClients reports a server's current slot count, or 0 when unknown.
	MaxClients func(server string) int
	// Command reports whether a chat message is a typed command.
	Command func(message string) bool
}

type Service struct {
	store     *database.Store
	engine    *rcon.Engine
	moderator *moderation.Manager
	shadow    bool
	log       *slog.Logger
	options   Options
	started   int64
	lookup    func(context.Context, netip.Addr) (bool, error)

	// Timing is only changed by tests.
	tick, poll, settle, retry time.Duration

	current atomic.Pointer[compiled]
	saving  sync.Mutex

	lines    chan ingestion.Line
	statuses chan answer
	asks     chan ask
	verdicts chan verdict
	bans     chan database.Penalty

	mu     sync.Mutex
	health map[string]Health

	// Everything below belongs to the Run goroutine.
	due       map[string]time.Time
	seen      map[string]map[string]*visit // server, then session
	offences  map[string]map[string]int    // server, then lower-case GUID
	control   map[string]map[string]bool   // joined with control characters; replies never show them
	asking    map[string]time.Time         // when an unanswered player list was asked for
	known     map[netip.Addr]verdict
	waiting   map[netip.Addr]bool
	quota     quota
	limited   time.Time // when a used-up quota was last logged
	notices   []notice
	purged    time.Time
	baselined map[string]bool
}

// Health tells the owner whether checks on one server really work.
type Health struct {
	CheckedAt int64  `json:"checked_at"`
	Error     string `json:"error"`
}
type answer struct {
	server, text string
	ok           bool
}
type ask struct {
	server  string
	address netip.Addr
}
type verdict struct {
	ask
	vpn     bool
	busy    bool // the service refused because of too many requests
	expires time.Time
}
type notice struct{ server, text string }
type visit struct {
	acted time.Time
	noted map[string]bool // rules already recorded for this connection in shadow mode
}

func New(ctx context.Context, store *database.Store, shadow bool, log *slog.Logger) (*Service, error) {
	if err := store.RecoverProtectionEvents(ctx); err != nil {
		return nil, errors.New("cannot recover interrupted protection records")
	}
	payload, servers, err := store.ProtectionSettings(ctx)
	if err != nil {
		return nil, errors.New("cannot read protection settings")
	}
	settings, err := decode(payload)
	if err != nil {
		return nil, err
	}
	c, err := compile(settings, servers)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s := &Service{
		store: store, shadow: shadow, log: log, started: time.Now().UnixMilli(),
		lookup: xdefcon(client, "https://api.xdefcon.com/proxy/check/"),
		tick:   time.Second, poll: 30 * time.Second, settle: 4 * time.Second, retry: time.Minute,
		lines: make(chan ingestion.Line, 256), statuses: make(chan answer, 64), asks: make(chan ask, 256), verdicts: make(chan verdict, 64), bans: make(chan database.Penalty, 64),
		health: map[string]Health{}, due: map[string]time.Time{}, seen: map[string]map[string]*visit{}, offences: map[string]map[string]int{},
		known: map[netip.Addr]verdict{}, waiting: map[netip.Addr]bool{}, quota: quota{at: time.Now()}, baselined: map[string]bool{}, control: map[string]map[string]bool{}, asking: map[string]time.Time{},
	}
	s.current.Store(c)
	return s, nil
}

// Attach supplies what the service acts with. It must be called before Run.
func (s *Service) Attach(engine *rcon.Engine, moderator *moderation.Manager, options Options) {
	s.engine, s.moderator, s.options = engine, moderator, options
	moderator.OnPenalty(func(p database.Penalty) {
		if p.Kind == database.PenaltyBan && s.current.Load().AnnounceBans {
			select {
			case s.bans <- p:
			default:
			}
		}
	})
	if s.current.Load().VPN == VPNList && options.Ranges == nil {
		s.log.Warn("VPN blocking is set to use a list, but HIVEOPS_VPN_RANGES_FILE is not set, so no VPNs are blocked")
	}
}

func (s *Service) enabled(server string) bool { return s.current.Load().servers[server].Enabled }

// Live and Gap implement ingestion.Listener and never block the log reader.
func (s *Service) Live(line ingestion.Line) {
	c := s.current.Load()
	if !c.servers[line.ServerID].Enabled || line.Kind == "kill" || line.Kind == "match" || line.Kind == "script" || line.Kind == "chat" && !c.Language.Enabled {
		return
	}
	select {
	case s.lines <- line:
	default: // the next poll still covers a missed join
	}
}
func (s *Service) Gap(server string) {
	select {
	case s.lines <- ingestion.Line{ServerID: server, Kind: "gap"}:
	default:
	}
}

// Run owns all state and stops with its context.
func (s *Service) Run(ctx context.Context) {
	var workers sync.WaitGroup
	workers.Go(func() { s.answerLookups(ctx) })
	defer workers.Wait()
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-s.lines:
			s.line(ctx, line)
		case v := <-s.statuses:
			s.status(ctx, v)
		case v := <-s.verdicts:
			delete(s.waiting, v.address)
			if len(s.known) >= maxVerdicts {
				clear(s.known)
			}
			s.known[v.address] = v
			if v.busy {
				s.quota.pause(time.Now())
			}
			if v.vpn {
				s.due[v.server] = time.Now()
			}
		case p := <-s.bans:
			s.queueNotices(ctx, p)
		case now := <-ticker.C:
			s.round(ctx, now)
		}
	}
}

func (s *Service) line(ctx context.Context, line ingestion.Line) {
	guid := strings.ToLower(line.GUID)
	switch line.Kind {
	case "gap":
		delete(s.offences, line.ServerID)
	case "join":
		delete(s.offences[line.ServerID], guid)
		delete(s.control[line.ServerID], guid)
		if strings.ContainsFunc(line.Name, unicode.IsControl) {
			if s.control[line.ServerID] == nil {
				s.control[line.ServerID] = map[string]bool{}
			}
			s.control[line.ServerID][guid] = true
		}
		// The player list and the player record both need a moment to catch up.
		if at := time.Now().Add(s.settle); s.due[line.ServerID].IsZero() || at.Before(s.due[line.ServerID]) {
			s.due[line.ServerID] = at
		}
	case "quit":
		delete(s.offences[line.ServerID], guid)
		delete(s.control[line.ServerID], guid)
	case "chat":
		s.chat(ctx, line)
	}
}

func (s *Service) round(ctx context.Context, now time.Time) {
	c := s.current.Load()
	for id, server := range c.servers {
		// A slow server gets one question at a time.
		if server.Enabled && !now.Before(s.due[id]) && now.Sub(s.asking[id]) >= time.Minute {
			s.due[id] = now.Add(s.poll)
			s.ask(ctx, id)
		}
	}
	for id := range s.due {
		if !c.servers[id].Enabled {
			delete(s.due, id)
			delete(s.seen, id)
			delete(s.offences, id)
			delete(s.control, id)
			delete(s.asking, id)
			delete(s.baselined, id)
		}
	}
	for range min(len(s.notices), 5) {
		s.announce(ctx, s.notices[0])
		s.notices = s.notices[1:]
	}
	if now.Sub(s.purged) >= time.Hour {
		step, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := s.store.PurgeAddresses(step, now.Add(-time.Duration(c.Addresses.KeepDays)*24*time.Hour).UnixMilli())
		cancel()
		if err != nil {
			s.log.Warn("old player addresses could not be deleted; retrying")
			return
		}
		s.purged = now
	}
}

func (s *Service) report(server, problem string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health[server] = Health{time.Now().UnixMilli(), problem}
}

// ask reads the player list, but only while the log shows somebody connected.
func (s *Service) ask(ctx context.Context, server string) {
	step, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	open, err := s.store.OpenConnections(step, server)
	if err != nil {
		s.report(server, "Player records could not be read")
		return
	}
	if len(open) == 0 {
		s.seen[server], s.baselined[server] = nil, true
		s.report(server, "")
		return
	}
	err = s.engine.Observe(step, server, database.SystemActor, func(context.Context) bool { return s.enabled(server) }, func(text string, ok bool) {
		select {
		case s.statuses <- answer{server, text, ok}:
		default:
		}
	})
	if err == nil {
		s.asking[server] = time.Now()
	} else {
		s.report(server, "The player list could not be read: "+err.Error())
	}
}

type candidate struct {
	database.Connection
	row     roster.Player
	visit   *visit
	fresh   bool // joined after HiveOps started watching
	trusted bool
}

func (s *Service) status(ctx context.Context, v answer) {
	delete(s.asking, v.server)
	if !s.enabled(v.server) {
		return
	}
	step, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !v.ok {
		s.report(v.server, "The server did not return a usable player list")
		return
	}
	_, rows, err := roster.Connected(v.text)
	if err != nil {
		s.report(v.server, "The player list could not be read reliably")
		return
	}
	if err = s.check(step, v.server, rows); err != nil {
		s.log.Warn("protection checks failed; retrying at the next poll", "server_id", v.server)
		s.report(v.server, "HiveOps could not complete the checks")
		return
	}
	s.report(v.server, "")
}

// check applies every rule to one player list. Trusted players and staff are
// never acted on automatically.
func (s *Service) check(ctx context.Context, server string, rows []roster.Player) error {
	c := s.current.Load()
	open, err := s.store.OpenConnections(ctx, server)
	if err != nil {
		return err
	}
	ranks, err := s.store.ServerRanks(ctx, server)
	if err != nil {
		return err
	}
	ranges, err := s.store.StandingAddressBans(ctx, server)
	if err != nil {
		return err
	}
	visits := map[string]*visit{}
	players := []*candidate{}
	addresses := map[string]netip.Addr{}
	ordinary := 0
	for _, row := range rows {
		if !database.RealIdentity(row.GUID) {
			continue
		}
		connection, ok := open[row.GUID]
		trusted := ok && ranks[connection.PlayerID].Level >= database.RankTrusted
		if !trusted {
			ordinary++
		}
		if !ok {
			// Without a record in the log there is no player to act on yet.
			continue
		}
		p := &candidate{Connection: connection, row: row, trusted: trusted, visit: s.seen[server][connection.SessionID]}
		if p.visit == nil {
			p.visit, p.fresh = &visit{noted: map[string]bool{}}, s.baselined[server] || connection.StartedAt >= s.started
		}
		visits[p.SessionID] = p.visit
		players = append(players, p)
		if row.Address.IsValid() {
			addresses[p.PlayerID] = row.Address
		}
	}
	s.seen[server], s.baselined[server] = visits, true
	now := time.Now()
	if c.Addresses.Record && len(addresses) > 0 {
		if err = s.store.RecordAddresses(ctx, server, addresses, now.UnixMilli()); err != nil {
			return err
		}
	}
	crowded := s.crowded(c, server, players, ordinary)
	for _, p := range players {
		if p.trusted || !p.visit.acted.IsZero() && now.Sub(p.visit.acted) < s.retry {
			continue
		}
		found, err := s.judge(ctx, c, server, p, ranges, crowded[p.SessionID])
		if err != nil {
			return err
		}
		if found != nil {
			if err = s.act(ctx, server, p, *found); err != nil {
				return err
			}
		}
	}
	return nil
}

// crowded picks the newest arrivals that took a reserved slot. The condition is
// the inspected IW4MAdmin one: free slots for ordinary players must stay at or
// above the reserved number.
func (s *Service) crowded(c *compiled, server string, players []*candidate, ordinary int) map[string]bool {
	reserved, slots := c.servers[server].ReservedSlots, 0
	if reserved > 0 && s.options.MaxClients != nil {
		slots = s.options.MaxClients(server)
	}
	result := map[string]bool{}
	if slots <= 0 || ordinary > slots {
		return result
	}
	arrivals := []*candidate{}
	for _, p := range players {
		if p.fresh && !p.trusted {
			arrivals = append(arrivals, p)
		}
	}
	slices.SortStableFunc(arrivals, func(a, b *candidate) int { return int(max(min(b.StartedAt-a.StartedAt, 1), -1)) })
	for _, p := range arrivals {
		if slots-ordinary >= reserved {
			break
		}
		result[p.SessionID] = true
		ordinary--
	}
	return result
}

// finding is one reason to remove a player. stands is asked again right before
// the kick is sent.
type finding struct {
	rule, detail, message string
	stands                func(context.Context) bool
}

func (s *Service) judge(ctx context.Context, c *compiled, server string, p *candidate, ranges []database.AddressBan, crowded bool) (*finding, error) {
	if c.Names.Enabled {
		if v := c.name(p.row.Name, s.control[server][strings.ToLower(p.GUID)]); v != nil {
			return v, nil
		}
	}
	if c.Language.Enabled && c.Language.Names && matches(c.words, p.row.Name) {
		return &finding{rule: RuleLanguage, detail: "The name matches the word filter", message: lang.T("Your name is not allowed on this server. Choose another one.")}, nil
	}
	if crowded {
		return &finding{rule: RuleReserved, detail: "Only reserved slots were left", message: lang.T("The remaining slots are reserved. Try again later.")}, nil
	}
	address := p.row.Address
	for _, ban := range ranges {
		network, err := netip.ParsePrefix(ban.Network)
		if err == nil && address.IsValid() && network.Contains(address) {
			return &finding{rule: RuleRange, detail: "The address is in a banned range", message: lang.T("You are not allowed to join this server."),
				stands: func(ctx context.Context) bool {
					ok, err := s.store.AddressBanStands(ctx, ban.ID)
					return err == nil && ok
				}}, nil
		}
	}
	if c.Evasion.Enabled {
		if v, err := s.evasion(ctx, c, server, p); v != nil || err != nil {
			return v, err
		}
	}
	if c.VPN != VPNOff && shared(address) && s.vpn(c, server, address) {
		exempt, err := s.store.Exempt(ctx, server, p.PlayerID, database.ExemptVPN)
		if err != nil || exempt {
			return nil, err
		}
		return &finding{rule: RuleVPN, detail: "The player used a VPN or proxy", message: lang.T("VPNs are not allowed on this server."), stands: s.notExempt(server, p.PlayerID, database.ExemptVPN)}, nil
	}
	return nil, nil
}

// shared reports whether an address can identify a household on the internet.
// Everybody on a local network can look alike to a server on it.
func shared(v netip.Addr) bool { return v.IsValid() && v.IsGlobalUnicast() && !v.IsPrivate() }

func (s *Service) notExempt(server, player, kind string) func(context.Context) bool {
	return func(ctx context.Context) bool {
		exempt, err := s.store.Exempt(ctx, server, player, kind)
		return err == nil && !exempt
	}
}

func (s *Service) evasion(ctx context.Context, c *compiled, server string, p *candidate) (*finding, error) {
	if exempt, err := s.store.Exempt(ctx, server, p.PlayerID, database.ExemptLink); err != nil || exempt {
		return nil, err
	}
	now, address := time.Now(), ""
	if shared(p.row.Address) {
		address = p.row.Address.String()
	}
	ban, found, err := s.store.EvadedBan(ctx, server, p.PlayerID, address, now.Add(-time.Duration(c.Evasion.MatchDays)*24*time.Hour).UnixMilli(), now.UnixMilli())
	if err != nil || !found {
		return nil, err
	}
	if !s.shadow {
		if err = s.store.LinkToBan(ctx, ban.ID, p.PlayerID, now.UnixMilli()); err != nil {
			return nil, err
		}
	}
	// Who is banned on every server may be unknown to this server's staff.
	detail := "Linked to a player who is banned on all servers"
	if ban.ServerID != "" {
		detail = "Linked to " + ban.Name + ", who is banned"
	}
	exempt := s.notExempt(server, p.PlayerID, database.ExemptLink)
	return &finding{rule: RuleEvasion, detail: detail, message: moderation.RemovalText(ban, now), stands: func(ctx context.Context) bool {
		ok, err := s.store.PenaltyStands(ctx, ban.ID, time.Now().UnixMilli())
		return err == nil && ok && exempt(ctx)
	}}, nil
}

// vpn answers from the owner's list, or from an earlier answer of the service. A
// new address is asked about in the background and the player stays meanwhile.
// Without quota nothing is sent, and a later look at the player list tries again.
func (s *Service) vpn(c *compiled, server string, address netip.Addr) bool {
	if c.VPN == VPNList {
		return s.options.Ranges.Contains(address)
	}
	if v, ok := s.known[address]; ok && time.Now().Before(v.expires) {
		return v.vpn
	}
	if !s.waiting[address] {
		if now := time.Now(); !s.quota.take(now) {
			if now.Sub(s.limited) >= time.Hour {
				s.limited = now
				s.log.Warn("the hourly limit for VPN lookups is used up; players are let in and checked later")
			}
			return false
		}
		select {
		case s.asks <- ask{server, address}:
			s.waiting[address] = true
		default:
		}
	}
	return false
}

func (s *Service) answerLookups(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case v := <-s.asks:
			result := verdict{ask: v, expires: time.Now().Add(10 * time.Minute)}
			if s.current.Load().VPN == VPNXDefcon {
				vpn, err := s.lookup(ctx, v.address)
				if err == nil {
					result.vpn, result.expires = vpn, time.Now().Add(24*time.Hour)
				} else if ctx.Err() == nil {
					result.busy = errors.Is(err, errBusy)
					s.log.Warn("the VPN service gave no usable answer; the player was let in")
				}
			}
			select {
			case s.verdicts <- result:
			case <-ctx.Done():
				return
			}
		}
	}
}

func matches(list []*regexp.Regexp, name string) bool {
	return slices.ContainsFunc(list, func(v *regexp.Regexp) bool { return v.MatchString(name) })
}

func (c *compiled) name(name string, control bool) *finding {
	v := finding{rule: RuleName}
	switch {
	case control:
		v.detail, v.message = "The name holds control characters", lang.T("Your name holds characters that are not allowed.")
	case utf8.RuneCountInString(strings.ReplaceAll(name, " ", "")) < c.Names.MinLength:
		v.detail, v.message = "The name is too short", lang.T("Your name needs at least %d characters.", c.Names.MinLength)
	case matches(c.blocked, name):
		v.detail, v.message = "The name is blocked", lang.T("Your name is not allowed on this server. Choose another one.")
	default:
		return nil
	}
	return &v
}

func (s *Service) act(ctx context.Context, server string, p *candidate, v finding) error {
	event := database.ProtectionEvent{ServerID: server, PlayerID: p.PlayerID, Name: p.row.Name, Rule: v.rule, Detail: v.detail, State: "pending", CreatedAt: time.Now().UnixMilli()}
	if s.shadow {
		if p.visit.noted[v.rule] {
			return nil
		}
		event.State = "shadow"
		_, err := s.store.AddProtectionEvent(ctx, event)
		p.visit.noted[v.rule] = err == nil
		return err
	}
	id, err := s.store.AddProtectionEvent(ctx, event)
	if err != nil {
		return err
	}
	p.visit.acted = time.Now()
	s.moderator.Eject(ctx, server, p.GUID, v.message, func(ctx context.Context) bool {
		return s.enabled(server) && (v.stands == nil || v.stands(ctx))
	}, func(outcome rcon.Outcome) { s.finish(id, outcome.State) })
	return nil
}

// finish outlives the work it describes, but not an unavailable database.
func (s *Service) finish(id, state string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.store.FinishProtectionEvent(ctx, id, state); err != nil {
		s.log.Warn("a protection outcome could not be recorded")
	}
}

// chat applies the word filter: warnings first, then a kick, counted per
// connection. Moderators and above are not filtered.
func (s *Service) chat(ctx context.Context, line ingestion.Line) {
	c := s.current.Load()
	if !c.Language.Enabled || !c.servers[line.ServerID].Enabled || !database.RealIdentity(line.GUID) || s.options.Command != nil && s.options.Command(line.Message) || !matches(c.words, roster.PlainText(line.Message)) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	server, err := s.store.Server(ctx, line.ServerID)
	if err != nil {
		return
	}
	player, guid := identity.ID(server.Game, line.GUID), strings.ToLower(line.GUID)
	held, err := s.store.PlayerRank(ctx, server.ID, player)
	if err != nil || held.Level >= database.RankModerator {
		return
	}
	if s.offences[server.ID] == nil {
		s.offences[server.ID] = map[string]int{}
	}
	request, detail := database.PenaltyRequest{PlayerID: player, ServerID: server.ID, Kind: database.PenaltyWarn, Reason: "Watch your language", Confirm: true}, "Warned for a chat message"
	if s.offences[server.ID][guid] >= c.Language.Warnings {
		request.Kind, request.Reason, detail = database.PenaltyKick, "Bad language", "Kicked for repeated chat messages"
	}
	s.offences[server.ID][guid]++
	event := database.ProtectionEvent{ServerID: server.ID, PlayerID: player, Name: roster.PlainText(line.Name), Rule: RuleLanguage, Detail: detail, State: "shadow", CreatedAt: time.Now().UnixMilli()}
	if !s.shadow {
		event.State = "recorded"
		if _, err = s.moderator.IssueAutomatic(ctx, request); err != nil {
			event.State = "failed"
		}
	}
	if _, err = s.store.AddProtectionEvent(ctx, event); err != nil {
		s.log.Warn("a word filter record could not be stored")
	}
}

// queueNotices tells every server that accepts commands about a permanent ban.
func (s *Service) queueNotices(ctx context.Context, p database.Penalty) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	servers, err := s.store.Servers(ctx)
	if err != nil {
		s.log.Warn("a ban could not be announced")
		return
	}
	text := roster.PlainText(p.Name) + " has been banned"
	if p.Automatic {
		text += " automatically"
	}
	for _, server := range servers {
		settings, err := s.store.RCONSettings(ctx, server.ID)
		if err == nil && settings.AllowControl && len(s.notices) < 1000 {
			s.notices = append(s.notices, notice{server.ID, text})
		}
	}
}

func (s *Service) announce(ctx context.Context, v notice) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.engine.Open(ctx, rcon.Session{ServerID: v.server, ActorID: database.SystemActor, Action: "announce", Priority: 10,
		Permitted: func(context.Context) bool { return s.current.Load().AnnounceBans },
		Run: func(_ context.Context, console *rcon.Console) rcon.Outcome {
			if err := console.Say(v.text); err != nil {
				return rcon.Outcome{State: "uncertain", Detail: "The announcement was not confirmed"}
			}
			return rcon.Outcome{State: "sent", Detail: "The server answered the announcement"}
		},
		Done: func(rcon.Outcome) {}}); err != nil {
		s.log.Warn("a ban announcement was not sent", "server_id", v.server)
	}
}

// Document is what the owner edits.
type Document struct {
	Settings
	Servers []database.ProtectionServer `json:"servers"`
}
type Overview struct {
	Settings    Document          `json:"settings"`
	Health      map[string]Health `json:"health"`
	VPNList     bool              `json:"vpn_list_loaded"`
	CountryFile bool              `json:"country_file_loaded"`
	Shadow      bool              `json:"shadow_mode"`
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	_, servers, err := s.store.ProtectionSettings(ctx)
	v := Overview{Settings: Document{s.current.Load().Settings, servers}, Health: map[string]Health{}, VPNList: s.options.Ranges != nil, CountryFile: s.options.Countries != nil, Shadow: s.shadow}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, health := range s.health {
		if s.enabled(id) {
			v.Health[id] = health
		}
	}
	return v, err
}

// Recording reports whether address history is being kept.
func (s *Service) Recording() bool { return s.current.Load().Addresses.Record }

// Country names the country of an address from the operator's local file.
func (s *Service) Country(address string) string { return s.options.Countries.Name(address) }

func (s *Service) Save(ctx context.Context, actor string, v Document) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	_, known, err := s.store.ProtectionSettings(ctx)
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
	if v.VPN == VPNList && s.options.Ranges == nil {
		return settingsError("set HIVEOPS_VPN_RANGES_FILE and restart HiveOps before using a VPN list")
	}
	c, err := compile(v.Settings, v.Servers)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(c.Settings)
	if err != nil {
		return err
	}
	if err = s.store.SaveProtectionSettings(ctx, actor, string(payload), v.Servers); err != nil {
		return err
	}
	s.current.Store(c)
	return nil
}
