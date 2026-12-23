// Package plugin runs the optional modules that come with HiveOps. They are part
// of the program; nothing is ever loaded from a file or the network. A plugin is
// off until an owner turns it on for a server, and it only sees those servers.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
)

const (
	lineQueue   = 512
	stepTimeout = 10 * time.Second
)

// Definition describes one plugin. ID never changes, because settings use it.
type Definition struct {
	ID, Name, Version, Author, Text string
	Fields                          []Field
	// Open checks the settings and prepares an instance. It must not start or
	// send anything, because it is also called for settings that are then refused.
	Open func(Host, json.RawMessage) (Instance, error)
}

// Host is what a plugin gets from HiveOps. A plugin must stay within Servers.
// It has no RCON access; players are answered through commands, which shadow mode
// stops. A plugin that shows data must select it by what the reader may see.
type Host struct {
	Store   *database.Store
	Log     *slog.Logger
	Shadow  bool
	Servers []string
}

// Instance is one plugin with its settings. A change of settings stops it, waits
// for it, and opens another one. Each part is optional.
type Instance struct {
	Commands []chat.Extra
	// Live receives new log lines of the plugin's servers, one at a time. A line
	// of the kind "gap" means that lines before the next one may be missing.
	Live func(context.Context, ingestion.Line)
	// Run is a background worker. It returns when its context ends. Returning
	// an error earlier turns the plugin off and tells the owner.
	Run func(context.Context) error
}

type running struct {
	definition Definition
	settings   map[string]any
	servers    []string
	instance   Instance
	log        *slog.Logger

	on      atomic.Bool
	problem atomic.Pointer[string]
	dropped atomic.Int64
	lines   chan ingestion.Line
	cancel  context.CancelFunc
	busy    sync.WaitGroup // workers and commands
	mu      sync.Mutex
	missed  map[string]bool
	// previous is an instance that did not stop, so nothing may replace it yet.
	previous *running
}

type Service struct {
	store       *database.Store
	shadow      bool
	log         *slog.Logger
	reserved    func(word string) bool
	definitions []Definition
	stopWait    time.Duration

	saving sync.Mutex // held while plugins are replaced, started or stopped
	ctx    context.Context
	mu     sync.RWMutex
	active map[string]*running
}

// New reads what owners chose. reserved tells which command names HiveOps uses.
func New(ctx context.Context, store *database.Store, shadow bool, log *slog.Logger, reserved func(string) bool) (*Service, error) {
	return open(ctx, store, shadow, log, reserved, Catalog())
}

func open(ctx context.Context, store *database.Store, shadow bool, log *slog.Logger, reserved func(string) bool, definitions []Definition) (*Service, error) {
	records, err := store.Plugins(ctx)
	if err != nil {
		return nil, errors.New("cannot read plugin settings")
	}
	s := &Service{store: store, shadow: shadow, log: log, reserved: reserved, definitions: definitions, stopWait: stepTimeout, active: map[string]*running{}}
	for _, d := range definitions {
		record := records[d.ID]
		r, err := s.prepare(d, json.RawMessage(record.Payload), record.Servers)
		if err != nil {
			// One plugin never keeps HiveOps from starting.
			log.Warn("a plugin is off because its stored settings cannot be used", "plugin", d.ID)
			r = &running{definition: d, servers: record.Servers, log: log.With("plugin", d.ID)}
			if r.settings, err = check(d.Fields, nil); err != nil {
				return nil, err
			}
			r.fail("The stored settings cannot be used. Check them and save again.")
		}
		s.active[d.ID] = r
	}
	return s, nil
}

func (s *Service) prepare(d Definition, raw json.RawMessage, servers []string) (r *running, err error) {
	defer func() {
		if recover() != nil {
			s.log.Error("a plugin failed while reading its settings", "plugin", d.ID, "stack", string(debug.Stack()))
			r, err = nil, settingsError("the plugin could not use these settings")
		}
	}()
	r = &running{definition: d, servers: servers, log: s.log.With("plugin", d.ID), lines: make(chan ingestion.Line, lineQueue), missed: map[string]bool{}}
	if r.settings, err = check(d.Fields, raw); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(r.settings)
	if err != nil {
		return nil, err
	}
	r.instance, err = d.Open(Host{Store: s.store, Log: r.log, Shadow: s.shadow, Servers: slices.Clone(servers)}, payload)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, v := range r.instance.Commands {
		if _, known := database.RankNames[v.Rank]; !known || !chat.CommandWord(v.Name) {
			return nil, settingsError("command names use 1 to 24 letters, digits or underscores")
		}
		if seen[v.Name] {
			return nil, settingsError("two commands cannot both use " + v.Name)
		}
		seen[v.Name] = true
	}
	return r, nil
}

func (r *running) fail(text string) {
	r.problem.CompareAndSwap(nil, &text)
	r.on.Store(false)
}

// guard keeps a mistake in a plugin from stopping HiveOps.
func (r *running) guard(step func()) (ok bool) {
	defer func() {
		if recover() != nil {
			// The value may hold player text, so only the place is logged.
			r.log.Error("a plugin stopped after an internal error", "stack", string(debug.Stack()))
			r.fail("It stopped after an internal error. The HiveOps log says where. Save again to restart it.")
			if r.cancel != nil {
				r.cancel()
			}
		}
	}()
	step()
	return true
}

// start and stop are called with saving held.
func (s *Service) start(r *running) {
	if s.ctx == nil || s.ctx.Err() != nil || len(r.servers) == 0 || r.problem.Load() != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	r.cancel = cancel
	r.on.Store(true)
	if r.instance.Live != nil {
		r.busy.Go(func() { r.follow(ctx) })
	}
	if r.instance.Run != nil {
		r.busy.Go(func() {
			r.guard(func() {
				if err := r.instance.Run(ctx); err != nil && ctx.Err() == nil {
					r.log.Error("a plugin stopped", "error", err)
					r.fail("It stopped because of a problem. The HiveOps log has the details. Save again to restart it.")
					cancel()
				}
			})
		})
	}
}

// stop reports whether everything the plugin was doing has ended.
func (s *Service) stop(r *running) bool {
	if r.previous != nil && !s.stop(r.previous) {
		return false
	}
	s.mu.Lock() // no command starts after this
	r.on.Store(false)
	s.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
	done := make(chan struct{})
	go func() { r.busy.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(s.stopWait):
		r.log.Error("a plugin did not stop in time")
		return false
	}
}

func (r *running) follow(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-r.lines:
			r.mu.Lock()
			missed := r.missed[line.ServerID]
			delete(r.missed, line.ServerID)
			r.mu.Unlock()
			ok := r.guard(func() {
				step, cancel := context.WithTimeout(ctx, stepTimeout)
				defer cancel()
				if missed && line.Kind != "gap" {
					r.instance.Live(step, ingestion.Line{ServerID: line.ServerID, Kind: "gap", Slot: -1})
				}
				r.instance.Live(step, line)
			})
			if !ok {
				return
			}
		}
	}
}

// Run starts the plugins and stops them with its context.
func (s *Service) Run(ctx context.Context) {
	s.saving.Lock()
	s.ctx = ctx
	for _, r := range s.active {
		s.start(r)
	}
	s.saving.Unlock()
	<-ctx.Done()
	s.saving.Lock()
	defer s.saving.Unlock()
	var stopping sync.WaitGroup
	for _, r := range s.active {
		stopping.Go(func() { s.stop(r) })
	}
	stopping.Wait()
}

// Live and Gap implement ingestion.Listener and never block the log reader.
func (s *Service) Live(line ingestion.Line) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.active {
		if r.instance.Live == nil || !r.on.Load() || !slices.Contains(r.servers, line.ServerID) {
			continue
		}
		select {
		case r.lines <- line:
		default:
			r.dropped.Add(1)
			r.mu.Lock()
			r.missed[line.ServerID] = true
			r.mu.Unlock()
		}
	}
}
func (s *Service) Gap(server string) {
	s.Live(ingestion.Line{ServerID: server, Kind: "gap", Slot: -1})
}

// Commands implements chat.Extras. When two plugins use one name, the plugin
// that is first in the catalog has it.
func (s *Service) Commands(server string) []chat.Extra {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list, seen := []chat.Extra{}, map[string]bool{}
	for _, d := range s.definitions {
		r := s.active[d.ID]
		if !r.on.Load() || !slices.Contains(r.servers, server) {
			continue
		}
		for _, v := range r.instance.Commands {
			if !seen[v.Name] {
				seen[v.Name] = true
				run := v.Run
				v.Run = func(ctx context.Context, caller chat.Caller) error { return s.command(ctx, r, run, caller) }
				list = append(list, v)
			}
		}
	}
	return list
}

func (s *Service) command(ctx context.Context, r *running, run func(context.Context, chat.Caller) error, caller chat.Caller) (err error) {
	s.mu.RLock()
	on := r.on.Load() // the command may have waited while an owner turned it off
	if on {
		r.busy.Add(1)
	}
	s.mu.RUnlock()
	if !on {
		return chat.Refuse("This command was just turned off")
	}
	defer r.busy.Done()
	ctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	if !r.guard(func() { err = run(ctx, caller) }) {
		return chat.Refuse("This command stopped working. Tell the owner")
	}
	return err
}

// Listed implements chat.Extras for !plugins.
func (s *Service) Listed(server string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := []string{}
	for _, d := range s.definitions {
		if r := s.active[d.ID]; r.on.Load() && slices.Contains(r.servers, server) {
			names = append(names, d.Name+" "+d.Version+" by "+d.Author)
		}
	}
	return names
}

// Owner page.

type State struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Version  string         `json:"version"`
	Author   string         `json:"author"`
	Text     string         `json:"text"`
	Fields   []Field        `json:"fields"`
	Settings map[string]any `json:"settings"`
	Servers  []string       `json:"servers"`
	Running  bool           `json:"running"`
	Problem  string         `json:"problem"`
	Dropped  int64          `json:"dropped"`
	// Hidden are commands that nobody can type, because something else has the name.
	Hidden []string `json:"hidden"`
}
type Overview struct {
	Plugins []State           `json:"plugins"`
	Servers []database.Server `json:"servers"`
	Shadow  bool              `json:"shadow_mode"`
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	servers, err := s.store.Servers(ctx)
	if err != nil {
		return Overview{}, err
	}
	v := Overview{Plugins: []State{}, Servers: servers, Shadow: s.shadow}
	s.mu.RLock()
	defer s.mu.RUnlock()
	taken := map[string]map[string]bool{} // command, then server
	for _, d := range s.definitions {
		r := s.active[d.ID]
		state := State{ID: d.ID, Name: d.Name, Version: d.Version, Author: d.Author, Text: d.Text, Fields: d.Fields, Settings: r.settings, Servers: []string{}, Running: r.on.Load(), Dropped: r.dropped.Load(), Hidden: []string{}}
		if problem := r.problem.Load(); problem != nil {
			state.Problem = *problem
		}
		for _, server := range servers { // a removed server is no longer listed
			if slices.Contains(r.servers, server.ID) {
				state.Servers = append(state.Servers, server.ID)
			}
		}
		for _, c := range r.instance.Commands {
			hidden := s.reserved(c.Name)
			if taken[c.Name] == nil {
				taken[c.Name] = map[string]bool{}
			}
			for _, server := range state.Servers {
				hidden = hidden || taken[c.Name][server]
				taken[c.Name][server] = true
			}
			if hidden && len(state.Servers) > 0 {
				state.Hidden = append(state.Hidden, c.Name)
			}
		}
		v.Plugins = append(v.Plugins, state)
	}
	return v, nil
}

var ErrUnknown = errors.New("unknown plugin")

type Change struct {
	Settings json.RawMessage `json:"settings"`
	Servers  []string        `json:"servers"`
}

// Save checks and stores the settings of one plugin, then replaces it at once.
func (s *Service) Save(ctx context.Context, actor, id string, v Change) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	i := slices.IndexFunc(s.definitions, func(d Definition) bool { return d.ID == id })
	if i < 0 {
		return ErrUnknown
	}
	known, err := s.store.Servers(ctx)
	if err != nil {
		return err
	}
	servers := slices.Compact(slices.Sorted(slices.Values(v.Servers)))
	for _, server := range servers {
		if !slices.ContainsFunc(known, func(k database.Server) bool { return k.ID == server }) {
			return settingsError("the server list changed; reload the page")
		}
	}
	r, err := s.prepare(s.definitions[i], v.Settings, servers)
	if err != nil {
		return err
	}
	for _, c := range r.instance.Commands {
		if s.reserved(c.Name) {
			return settingsError("HiveOps already has a command called " + c.Name)
		}
		for other, o := range s.active {
			if other != id && slices.ContainsFunc(o.instance.Commands, func(v chat.Extra) bool { return v.Name == c.Name }) {
				return settingsError(o.definition.Name + " already has a command called " + c.Name)
			}
		}
	}
	payload, err := json.Marshal(r.settings)
	if err != nil {
		return err
	}
	if err = s.store.SavePlugin(ctx, actor, id, database.PluginRecord{Payload: string(payload), Servers: servers}); err != nil {
		return err
	}
	old := s.active[id]
	if !s.stop(old) {
		// Two instances must never run together, so this one waits for a restart.
		r.previous = old
		r.fail("The previous settings are still in use somewhere. Restart HiveOps to use the new ones.")
	}
	s.mu.Lock()
	s.active[id] = r
	s.mu.Unlock()
	s.start(r)
	return nil
}
