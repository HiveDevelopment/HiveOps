package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/roster"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

const (
	waitingJobs  = 32 // per server
	sessionJobs  = 3  // per turn on the server's queue
	sessionLines = 6
	arrivalTries = 8
	feedAge      = 15 * time.Minute
	alertDays    = 7
	everyone     = -1
)

type Options struct {
	// Country names the country of an address, or "" when unknown.
	Country func(address string) string
	// Unread returns the command that reads offline messages, or "" when players
	// on that server cannot use it.
	Unread func(server string) string
	// NextMap returns "" when the next map is unknown.
	NextMap func(console *rcon.Console, current string) (string, error)
	States  func() map[string]monitor.State
	// Following reports whether a server's log is being read without problems.
	Following func(server string) bool
	// Both only explain on the settings page what is missing.
	Monitoring, CountryFile bool
}

type Service struct {
	store   *database.Store
	engine  *rcon.Engine
	vault   *security.Vault
	shadow  bool
	log     *slog.Logger
	options Options
	started int64

	// Timing and addresses are only changed by tests.
	tick, settle, again, watch, spacing time.Duration
	unit                                time.Duration // of the timed message period
	web, discord                        *http.Client
	discordAddress                      func(string) string

	current  atomic.Pointer[compiled]
	channels atomic.Pointer[[]database.DiscordChannel]
	feed     atomic.Pointer[feed]
	saving   sync.Mutex

	lines   chan ingestion.Line
	results chan result
	posts   chan post
	fetch   chan struct{}

	mu     sync.Mutex
	health map[string]string
	sent   map[string]ChannelState

	// Everything below belongs to the Run goroutine.
	servers  map[string]*server
	checked  time.Time
	purged   time.Time
	failures map[string]int
	seenAt   map[string]int64
}

type feed struct {
	URL       string   `json:"-"`
	Titles    []string `json:"-"`
	Items     int      `json:"items"`
	FetchedAt int64    `json:"fetched_at"`
	Error     string   `json:"error"`
}

// server is what HiveOps remembers about one server while it runs.
type server struct {
	busy    bool
	seeded  bool
	jobs    []job
	present map[string]time.Time // lower-case GUIDs that were already greeted
	kills   map[string]int
	deaths  map[string]int
	next    time.Time
	turn    int
	news    int
	known   int64
	counted time.Time
}

// job becomes chat lines only once the server's own player list is at hand.
type job struct {
	due, expires time.Time
	arrival      string // lower-case GUID, when the player may still be loading
	tries        int
	render       func(*view) (lines []say, later bool)
}
type say struct {
	slot int
	text string
}
type person struct {
	roster.Player
	id     string
	rank   int
	masked bool
}
type view struct {
	ctx     context.Context
	console *rcon.Console
	server  string
	mapName string
	players []person
}
type result struct {
	server string
	online map[string]bool // nil when the player list was not read
	left   []job
	error  string
}

func (v *view) find(guid string) *person {
	for i := range v.players {
		if v.players[i].GUID == guid {
			return &v.players[i]
		}
	}
	return nil
}

func New(ctx context.Context, store *database.Store, c config.Config, log *slog.Logger) (*Service, error) {
	vault, err := security.NewVault(c.CredentialKey)
	if err != nil {
		return nil, err
	}
	payload, servers, err := store.MessageSettings(ctx)
	if err != nil {
		return nil, errors.New("cannot read message settings")
	}
	settings, err := decode(payload)
	if err != nil {
		return nil, err
	}
	compiled, err := compile(settings, servers)
	if err != nil {
		return nil, err
	}
	s := &Service{
		store: store, vault: vault, shadow: c.Shadow, log: log, started: time.Now().UnixMilli(),
		tick: time.Second, settle: 5 * time.Second, again: 10 * time.Second, watch: 10 * time.Second, spacing: time.Second, unit: time.Second,
		web: client(public, 3), discord: client(public, -1), discordAddress: func(v string) string { return v },
		lines: make(chan ingestion.Line, 1024), results: make(chan result, 64), posts: make(chan post, 64), fetch: make(chan struct{}, 1),
		health: map[string]string{}, sent: map[string]ChannelState{},
		servers: map[string]*server{}, failures: map[string]int{}, seenAt: map[string]int64{},
	}
	s.current.Store(compiled)
	if err = s.loadChannels(ctx); err != nil {
		return nil, errors.New("cannot read Discord channels")
	}
	return s, nil
}

// Attach supplies what the service acts with. It must be called before Run.
func (s *Service) Attach(engine *rcon.Engine, options Options) { s.engine, s.options = engine, options }

func (s *Service) enabled(server string) bool { return s.current.Load().servers[server].Enabled }

// greets reports whether joins on a server lead to anything.
func (s *Service) greets(c *compiled, id string) bool {
	w := c.Welcome
	return c.servers[id].Enabled && (w.Player != "" || w.Everyone != "" || w.Staff != "" || w.Flagged) || s.options.Unread(id) != ""
}

// Live and Gap implement ingestion.Listener and never block the log reader.
func (s *Service) Live(line ingestion.Line) {
	if s.shadow {
		return
	}
	c := s.current.Load()
	switch line.Kind {
	case "chat", "script":
		return
	case "kill":
		if !c.servers[line.ServerID].Enabled || len(c.kills)+len(c.deaths) == 0 && c.Streaks.Suicide == "" {
			return
		}
	}
	select {
	case s.lines <- line:
	default: // a missed line costs one greeting or streak, never the log
	}
}
func (s *Service) Gap(server string) {
	select {
	case s.lines <- ingestion.Line{ServerID: server, Kind: "match"}:
	default:
	}
}

// Run owns all state and stops with its context.
func (s *Service) Run(ctx context.Context) {
	var workers sync.WaitGroup
	workers.Go(func() { s.deliver(ctx) })
	workers.Go(func() { s.readFeed(ctx) })
	defer workers.Wait()
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-s.lines:
			s.line(ctx, line)
		case v := <-s.results:
			s.finished(v)
		case now := <-ticker.C:
			s.round(ctx, now)
		}
	}
}

// state seeds who is already here, so a restart of HiveOps greets nobody again.
func (s *Service) state(ctx context.Context, id string, before int64) *server {
	v := s.servers[id]
	if v == nil {
		v = &server{present: map[string]time.Time{}, kills: map[string]int{}, deaths: map[string]int{}}
		s.servers[id] = v
	}
	if !v.seeded {
		step, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		open, err := s.store.OpenConnections(step, id)
		if err == nil {
			for guid, connection := range open {
				if connection.StartedAt < before {
					v.present[guid] = time.Now()
				}
			}
			v.seeded = true
		}
	}
	return v
}

func (s *Service) line(ctx context.Context, line ingestion.Line) {
	c, now := s.current.Load(), time.Now()
	v := s.state(ctx, line.ServerID, line.ObservedAt)
	guid := strings.ToLower(line.GUID)
	switch line.Kind {
	case "match":
		clear(v.kills)
		clear(v.deaths)
	case "quit":
		delete(v.present, guid)
		delete(v.kills, guid)
		delete(v.deaths, guid)
	case "join":
		// The log repeats every join after a map change.
		_, here := v.present[guid]
		if v.present[guid] = now; here || !database.RealIdentity(guid) || !s.greets(c, line.ServerID) {
			return
		}
		if !c.servers[line.ServerID].Enabled && !s.unread(ctx, line) {
			return
		}
		s.queue(v, job{due: now.Add(s.settle), expires: now.Add(3 * time.Minute), arrival: guid, render: s.welcome(guid)})
	case "kill":
		s.kill(c, v, guid, strings.ToLower(line.Victim), now)
	}
}

// unread avoids asking a server for its players when nobody left a message.
func (s *Service) unread(ctx context.Context, line ingestion.Line) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	server, err := s.store.Server(ctx, line.ServerID)
	if err != nil {
		return false
	}
	list, err := s.store.OfflineMessages(ctx, identity.ID(server.Game, line.GUID))
	return err == nil && len(list) > 0
}

// kill keeps the inspected IW4MAdmin count: every kill of somebody else adds one,
// every death ends the streak, and a message needs the exact length.
func (s *Service) kill(c *compiled, v *server, attacker, victim string, now time.Time) {
	tell := func(guid, text string) {
		if text != "" && database.RealIdentity(guid) {
			s.queue(v, job{due: now, expires: now.Add(15 * time.Second), render: func(v *view) ([]say, bool) {
				if p := v.find(guid); p != nil {
					return []say{{p.Slot, text}}, false
				}
				return nil, false
			}})
		}
	}
	if victim == "" {
		return
	}
	v.deaths[victim]++
	delete(v.kills, victim)
	if attacker == "" || attacker == victim {
		tell(victim, c.Streaks.Suicide)
	} else {
		v.kills[attacker]++
		delete(v.deaths, attacker)
		tell(attacker, c.kills[v.kills[attacker]])
	}
	tell(victim, c.deaths[v.deaths[victim]])
}

func (s *Service) queue(v *server, j job) {
	if len(v.jobs) < waitingJobs {
		v.jobs = append(v.jobs, j)
	}
}

func (s *Service) finished(r result) {
	s.mu.Lock()
	s.health[r.server] = r.error
	s.mu.Unlock()
	v := s.servers[r.server]
	if v == nil {
		return
	}
	v.busy = false
	v.jobs = append(r.left, v.jobs...)
	if r.online != nil {
		// Players who vanished without a log line may be greeted when they return.
		for guid, at := range v.present {
			if !r.online[guid] && time.Since(at) > 2*time.Minute {
				delete(v.present, guid)
			}
		}
	}
}

func (s *Service) round(ctx context.Context, now time.Time) {
	step, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c := s.current.Load()
	if !s.shadow {
		for id, settings := range c.servers {
			if !settings.Enabled && s.options.Unread(id) == "" {
				delete(s.servers, id)
				continue
			}
			v := s.state(step, id, now.UnixMilli())
			if settings.Enabled {
				s.timed(step, c, id, v, now)
			}
			s.flush(step, id, v, now)
		}
		for id := range s.servers {
			if _, ok := c.servers[id]; !ok {
				delete(s.servers, id)
			}
		}
		if f := s.feed.Load(); c.feed && (f == nil || f.URL != c.Timed.FeedURL || now.UnixMilli()-f.FetchedAt >= feedAge.Milliseconds()) {
			select {
			case s.fetch <- struct{}{}:
			default:
			}
		}
	}
	if now.Sub(s.checked) >= s.watch {
		s.checked = now
		if err := s.look(step, c, now); err != nil && ctx.Err() == nil {
			s.log.Warn("server alerts could not be checked; retrying")
		}
	}
	if now.Sub(s.purged) >= time.Hour {
		if s.store.PurgeAlerts(step, now.Add(-alertDays*24*time.Hour).UnixMilli()) == nil {
			s.purged = now
		}
	}
}

// Timed messages.

func (s *Service) timed(ctx context.Context, c *compiled, id string, v *server, now time.Time) {
	list := append(append([]string{}, c.servers[id].Messages...), c.Timed.Messages...)
	period := time.Duration(c.Timed.Seconds) * s.unit
	if v.next.IsZero() || v.next.After(now.Add(period)) {
		v.next = now.Add(period)
	}
	if len(list) == 0 || now.Before(v.next) {
		return
	}
	v.next = now.Add(period)
	open, err := s.store.OpenConnections(ctx, id)
	if err != nil {
		return
	}
	people := 0
	for guid := range open {
		if database.RealIdentity(guid) {
			people++
		}
	}
	if people == 0 {
		return
	}
	text := list[v.turn%len(list)]
	v.turn = (v.turn + 1) % len(list)
	values := map[string]string{"VERSION": config.Version}
	if uses(text, "TOTALPLAYERS") {
		if now.Sub(v.counted) >= time.Hour {
			n, err := s.store.KnownPlayers(ctx, id)
			if err != nil {
				return
			}
			v.known, v.counted = n, now
		}
		values["TOTALPLAYERS"] = strconv.FormatInt(v.known, 10)
	}
	if uses(text, "FEED") {
		f := s.feed.Load()
		if f == nil || f.URL != c.Timed.FeedURL || len(f.Titles) == 0 {
			return
		}
		items := f.Titles
		if c.Timed.FeedItems > 0 {
			items = items[:min(len(items), c.Timed.FeedItems)]
		}
		values["FEED"] = items[v.news%len(items)]
		v.news = (v.news + 1) % len(items)
	}
	s.queue(v, job{due: now, expires: now.Add(time.Minute), render: func(v *view) ([]say, bool) {
		if uses(text, "ADMINS") {
			names := []string{}
			for _, p := range v.players {
				if p.rank >= database.RankTrusted && !p.masked {
					names = append(names, p.Name)
				}
			}
			if len(names) == 0 {
				names = []string{"nobody"}
			}
			values["ADMINS"] = strings.Join(names, ", ")
		}
		if uses(text, "NEXTMAP") {
			name, err := s.options.NextMap(v.console, v.mapName)
			if err != nil || name == "" {
				return nil, false // better silent than wrong
			}
			values["NEXTMAP"] = name
		}
		return spread(everyone, fill(text, values)), false
	}})
}

func fill(text string, values map[string]string) string {
	return token.ReplaceAllStringFunc(text, func(m string) string { return values[strings.ToUpper(m[2:len(m)-2])] })
}
func spread(slot int, text string) []say {
	lines := []say{}
	for _, v := range strings.Split(text, "\n") {
		if v = strings.TrimSpace(v); v != "" {
			lines = append(lines, say{slot, v})
		}
	}
	return lines
}

func (s *Service) readFeed(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.fetch:
			address := s.current.Load().Timed.FeedURL
			next := feed{URL: address, FetchedAt: time.Now().UnixMilli()}
			titles, err := headlines(ctx, s.web, address)
			if err != nil {
				next.Error = err.Error()
				if old := s.feed.Load(); old != nil && old.URL == address {
					titles = old.Titles // yesterday's news is still true
				}
			}
			next.Titles, next.Items = titles, len(titles)
			s.feed.Store(&next)
		}
	}
}

// Welcome messages.

func ordinal(n int64) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.FormatInt(n, 10) + suffix
}

func (s *Service) welcome(guid string) func(*view) ([]say, bool) {
	return func(v *view) ([]say, bool) {
		p := v.find(guid)
		if p == nil || p.Ping == nil {
			return nil, true
		}
		lines := []say{}
		c := s.current.Load()
		if w := c.Welcome; c.servers[v.server].Enabled {
			visits, err := s.store.Visits(v.ctx, v.server, p.id)
			if err != nil {
				return nil, false
			}
			flag, flagged, err := s.store.StandingPenalty(v.ctx, v.server, p.id, database.PenaltyFlag, time.Now().UnixMilli())
			if err != nil {
				return nil, false
			}
			location := ""
			if p.Address.IsValid() {
				location = s.options.Country(p.Address.String())
			}
			if location == "" {
				location = "an unknown location"
			}
			rank := p.rank
			if p.masked {
				rank = database.RankUser
			}
			values := map[string]string{"CLIENTNAME": p.Name, "CLIENTLEVEL": database.RankNames[rank], "CLIENTLOCATION": location, "TIMESCONNECTED": ordinal(visits + 1)}
			lines = append(lines, spread(p.Slot, fill(w.Player, values))...)
			switch {
			case rank >= database.RankTrusted:
				lines = append(lines, spread(everyone, fill(w.Staff, values))...)
			case flagged && w.Flagged:
				told := 0
				for _, staff := range v.players {
					if staff.rank >= database.RankModerator && staff.id != p.id && told < 4 {
						lines = append(lines, say{staff.Slot, p.Name + " is flagged: " + flag.Reason})
						told++
					}
				}
			default:
				lines = append(lines, spread(everyone, fill(w.Everyone, values))...)
			}
		}
		if command := s.options.Unread(v.server); command != "" {
			unread, err := s.store.OfflineMessages(v.ctx, p.id)
			if err == nil && len(unread) > 0 {
				lines = append(lines, say{p.Slot, fmt.Sprintf("You have unread messages: %d. Type %s to read them", len(unread), command)})
			}
		}
		return lines, false
	}
}

// flush gives waiting messages one short turn on the server's queue. Kicks and
// typed commands go first, and between two turns.
func (s *Service) flush(ctx context.Context, id string, v *server, now time.Time) {
	if v.busy || len(v.jobs) == 0 {
		return
	}
	batch, rest := []job{}, []job{}
	for _, j := range v.jobs {
		switch {
		case now.After(j.expires):
		case now.Before(j.due) || len(batch) >= sessionJobs:
			rest = append(rest, j)
		default:
			batch = append(batch, j)
		}
	}
	v.jobs = rest
	if len(batch) == 0 {
		return
	}
	problem := func(text string) {
		s.mu.Lock()
		s.health[id] = text
		s.mu.Unlock()
	}
	settings, err := s.store.RCONSettings(ctx, id)
	if err != nil || !settings.AllowControl {
		// Asking anyway would fill the command history with refusals.
		problem("Save RCON credentials and allow commands on this server first")
		return
	}
	r := &result{server: id, error: "The server did not take the last messages"}
	wanted := func(context.Context) bool { return s.enabled(id) || s.options.Unread(id) != "" }
	err = s.engine.Open(ctx, rcon.Session{
		ServerID: id, ActorID: database.SystemActor, Action: "message", Priority: 20, Lifetime: 30 * time.Second, Permitted: wanted,
		Run: func(ctx context.Context, console *rcon.Console) rcon.Outcome { return s.speak(ctx, console, r, batch) },
		Done: func(rcon.Outcome) {
			// Run may already have stopped; its loop is then gone too.
			select {
			case s.results <- *r:
			case <-time.After(time.Second):
			}
		},
	})
	if err != nil {
		problem("Messages could not be queued: " + err.Error())
		return
	}
	v.busy = true
}

func (s *Service) speak(ctx context.Context, console *rcon.Console, r *result, batch []job) rcon.Outcome {
	failed := rcon.Outcome{State: "failed", Detail: "The player list could not be read, so nothing was sent"}
	status, err := console.Status()
	if err != nil {
		return failed
	}
	current, rows, err := roster.Connected(status)
	if err != nil {
		return failed
	}
	ranks, err := s.store.ServerRanks(ctx, r.server)
	if err != nil {
		return failed
	}
	open, err := s.store.OpenConnections(ctx, r.server)
	if err != nil {
		return failed
	}
	v := &view{ctx: ctx, console: console, server: r.server, mapName: current}
	r.online = map[string]bool{}
	for _, row := range rows {
		r.online[row.GUID] = true
		p := person{Player: row}
		// Only the log ties a row to the identity that ranks and history use.
		if connection, ok := open[row.GUID]; ok {
			p.id = connection.PlayerID
			p.rank, p.masked = ranks[p.id].Level, ranks[p.id].Masked
		} else {
			p.Ping = nil
		}
		v.players = append(v.players, p)
	}
	sent := 0
	for i, j := range batch {
		if sent >= sessionLines {
			r.left = append(r.left, batch[i:]...)
			break
		}
		lines, later := j.render(v)
		if later && j.tries < arrivalTries {
			j.tries++
			j.due = time.Now().Add(s.again)
			r.left = append(r.left, j)
		}
		for _, line := range lines {
			if line.slot == everyone {
				err = console.Say(line.text)
			} else {
				err = console.Tell(line.slot, line.text)
			}
			if err != nil {
				return rcon.Outcome{State: "uncertain", Detail: "The server did not answer every message"}
			}
			sent++
		}
	}
	r.error = ""
	return rcon.Outcome{State: "sent", Detail: "The server answered " + strconv.Itoa(sent) + " messages"}
}

// Alerts.

func lasted(d time.Duration) string {
	switch n := max(int64(d/time.Minute), 1); {
	case n >= 48*60:
		return fmt.Sprintf("%d days", n/(24*60))
	case n >= 120:
		return fmt.Sprintf("%d hours", n/60)
	case n == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", n)
	}
}

// look compares what the monitor and the log reader already know. It sends
// nothing to a game server, so it also works in shadow mode.
func (s *Service) look(ctx context.Context, c *compiled, now time.Time) error {
	servers, err := s.store.Servers(ctx)
	if err != nil {
		return err
	}
	standing, err := s.store.StandingAlerts(ctx)
	if err != nil {
		return err
	}
	states := s.options.States()
	known := map[string]bool{}
	open := func(server database.Server, kind, detail string) error {
		if err := s.store.OpenAlert(ctx, server.ID, kind, detail, now.UnixMilli()); err != nil {
			return err
		}
		s.News(database.TopicServers, server.ID, "**"+quote(server.Name)+"**: "+detail)
		return nil
	}
	resolve := func(server database.Server, alert database.ServerAlert, kind, detail string) error {
		if err := s.store.ResolveAlert(ctx, alert, kind, detail, now.UnixMilli()); err != nil {
			return err
		}
		s.News(database.TopicServers, server.ID, "**"+quote(server.Name)+"**: "+detail)
		return nil
	}
	for _, server := range servers {
		known[server.ID] = true
		state := states[server.ID]
		fresh := state.CheckedAt > s.seenAt[server.ID]
		s.seenAt[server.ID] = max(s.seenAt[server.ID], state.CheckedAt)
		lost, down := standing[[2]string{server.ID, database.AlertLost}]
		switch {
		case !fresh:
		case state.Status == "online":
			s.failures[server.ID] = 0
			if down {
				if err = resolve(server, lost, database.AlertRestored, "Answering again after "+lasted(now.Sub(time.UnixMilli(lost.CreatedAt)))); err != nil {
					return err
				}
			}
		case state.Status == "unreachable":
			s.failures[server.ID]++
			if !down && c.Alerts.Connection && s.failures[server.ID] >= c.Alerts.FailedChecks {
				if err = open(server, database.AlertLost, "The server stopped answering"); err != nil {
					return err
				}
			}
		}
		frozen, stuck := standing[[2]string{server.ID, database.AlertFrozen}]
		if !stuck && (c.Alerts.FrozenHours == 0 || state.Status != "online" || now.Unix()-state.CheckedAt > 120 || !s.options.Following(server.ID)) {
			continue
		}
		last, err := s.store.LastActivity(ctx, server.ID)
		if err != nil {
			return err
		}
		if stuck {
			if last > frozen.CreatedAt {
				if err = resolve(server, frozen, database.AlertMoving, "Active again after "+lasted(now.Sub(time.UnixMilli(frozen.CreatedAt)))); err != nil {
					return err
				}
			}
			continue
		}
		quiet := now.Sub(time.UnixMilli(max(last, s.started)))
		if quiet < time.Duration(c.Alerts.FrozenHours)*time.Hour {
			continue
		}
		// An empty server is quiet too. Only waiting people make it suspicious.
		players, err := s.store.OpenConnections(ctx, server.ID)
		if err != nil {
			return err
		}
		people := 0
		for guid := range players {
			if database.RealIdentity(guid) {
				people++
			}
		}
		if people > 0 {
			if err = open(server, database.AlertFrozen, fmt.Sprintf("The server answers, but its log has been silent for %s with %d connected", lasted(quiet), people)); err != nil {
				return err
			}
		}
	}
	for id := range s.seenAt {
		if !known[id] {
			delete(s.seenAt, id)
			delete(s.failures, id)
		}
	}
	return nil
}

// News from the rest of HiveOps.

func (s *Service) Report(v database.Report) {
	s.News(database.TopicReports, v.ServerID, "**"+quote(v.ServerName)+"**: "+quote(v.ReporterName)+" reported "+quote(v.TargetName)+" for "+quote(v.Reason))
}

var verbs = map[string]string{
	database.PenaltyWarn: "warned", database.PenaltyKick: "kicked", database.PenaltyTempBan: "banned for a while", database.PenaltyBan: "banned",
	database.PenaltyMute: "muted", database.PenaltyTempMute: "muted for a while", database.PenaltyFlag: "flagged",
}

// Penalty may be called from any goroutine. An all-server penalty goes only to
// channels for all servers.
func (s *Service) Penalty(p database.Penalty) {
	if len(*s.channels.Load()) == 0 {
		return
	}
	where := "**All servers**"
	if p.ServerID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		server, err := s.store.Server(ctx, p.ServerID)
		if err != nil {
			s.log.Warn("a penalty could not be passed on to Discord")
			return
		}
		where = "**" + quote(server.Name) + "**"
	}
	by := quote(p.ActorName)
	if p.Automatic {
		by = "an automatic rule"
	}
	s.News(database.TopicPenalties, p.ServerID, where+": "+quote(p.Name)+" was "+verbs[p.Kind]+" by "+by+". Reason: "+quote(p.Reason))
}

// Document is what the owner edits.
type Document struct {
	Settings
	Servers []database.MessageServer `json:"servers"`
}
type Overview struct {
	Settings    Document                  `json:"settings"`
	Health      map[string]string         `json:"health"`
	Feed        *feed                     `json:"feed"`
	Channels    []database.DiscordChannel `json:"channels"`
	Sent        map[string]ChannelState   `json:"sent"`
	KeyLoaded   bool                      `json:"key_loaded"`
	CountryFile bool                      `json:"country_file_loaded"`
	Monitoring  bool                      `json:"monitoring"`
	Shadow      bool                      `json:"shadow_mode"`
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	_, servers, err := s.store.MessageSettings(ctx)
	if err != nil {
		return Overview{}, err
	}
	c := s.current.Load()
	v := Overview{Settings: Document{c.Settings, servers}, Health: map[string]string{}, Channels: *s.channels.Load(), Sent: map[string]ChannelState{}, KeyLoaded: s.vault != nil, CountryFile: s.options.CountryFile, Monitoring: s.options.Monitoring, Shadow: s.shadow}
	if f := s.feed.Load(); c.feed && f != nil && f.URL == c.Timed.FeedURL {
		v.Feed = f
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, problem := range s.health {
		if s.enabled(id) {
			v.Health[id] = problem
		}
	}
	for _, channel := range v.Channels {
		if state, ok := s.sent[channel.ID]; ok {
			v.Sent[channel.ID] = state
		}
	}
	return v, nil
}

func (s *Service) Save(ctx context.Context, actor string, v Document) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	_, known, err := s.store.MessageSettings(ctx)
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
	servers := make([]database.MessageServer, 0, len(v.Servers))
	for _, server := range v.Servers {
		servers = append(servers, c.servers[server.ServerID])
	}
	if err = s.store.SaveMessageSettings(ctx, actor, string(payload), servers); err != nil {
		return err
	}
	s.current.Store(c)
	return nil
}
