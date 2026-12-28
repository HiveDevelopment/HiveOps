// Package plugin runs optional modules. Some are part of HiveOps. Others are files
// that somebody put in the plugins folder and an owner approved; each of those runs
// as a program of its own (see external.go). A plugin is off until an owner turns it
// on for a server.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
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
	// Command does something from the command line while HiveOps is stopped, such as
	// an import. Only a plugin in a file can have one.
	Command func(ctx context.Context, h Host, args []string, out io.Writer) error

	external bool // it comes from a file
}

// Host is what a plugin gets from HiveOps. A plugin must stay within Servers.
// It has no RCON access; players are answered through commands, which shadow mode
// stops. A plugin that shows data must select it by what the reader may see.
type Host struct {
	Store   *database.Store
	Log     *slog.Logger
	Shadow  bool
	Servers []string
	DataDir string // of HiveOps, only for a plugin file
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
	// Data answers the plugin's own pages. The result is sent as JSON.
	Data func(context.Context, Request) (any, error)
	// Change does what staff asked for on one of those pages. It must check May, and
	// answer with a PageError when that is not allowed.
	Change func(context.Context, Request, json.RawMessage) (any, error)
	// Replaces names pages of HiveOps that the plugin's own pages stand in for. The
	// page of HiveOps stays, with its own link.
	Replaces []string
	// Close ends what Open began. It is called once, after everything else ended.
	Close func()
}

// Pages that a plugin may take the place of.
const (
	PageLeaderboard = "leaderboard"
	PagePlayerStats = "player-stats"
)

// PreviewPath asks a plugin that replaces a page what a link to it should say. The
// query has page, player, part and language. Any error means the standard text.
const PreviewPath = "preview"

// Preview is the answer to it, as plain text. Everybody can read it.
type Preview struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Map         string `json:"map,omitempty"` // whose picture to show
	// For the picture of the link: a small line above the title, and either up to four
	// numbers or the first three of a list, the best first.
	Kicker string        `json:"kicker,omitempty"`
	Facts  []PreviewFact `json:"facts,omitempty"`
	Rows   []PreviewFact `json:"rows,omitempty"`
}

type PreviewFact struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Request asks for the data of a plugin page.
type Request struct {
	Path   string
	Query  url.Values
	Public bool
	Actor  string            // the account that asks, empty on the public website
	May    func(string) bool // what that account may do on the website, nil on the public one
	// Servers are those the plugin is on for and the reader may see, never none.
	Servers []database.StatServer
}

// PageError is an answer from Data that the reader is shown.
type PageError struct {
	Status int
	Text   string
}

func (e PageError) Error() string { return e.Text }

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
	files       *files // nil when there is no plugins folder
	stopWait    time.Duration

	saving sync.Mutex // held while plugins are replaced, started or stopped
	ctx    context.Context
	mu     sync.RWMutex
	active map[string]*running
}

// New reads what owners chose. reserved tells which command names HiveOps uses.
func New(ctx context.Context, store *database.Store, c config.Config, log *slog.Logger, reserved func(string) bool) (*Service, error) {
	s, err := open(ctx, store, c.Shadow, log, reserved, Catalog())
	if err != nil {
		return nil, err
	}
	s.files = newFiles(c, log)
	return s, s.approved(ctx)
}

func open(ctx context.Context, store *database.Store, shadow bool, log *slog.Logger, reserved func(string) bool, definitions []Definition) (*Service, error) {
	records, err := store.Plugins(ctx)
	if err != nil {
		return nil, errors.New("cannot read plugin settings")
	}
	s := &Service{store: store, shadow: shadow, log: log, reserved: reserved, stopWait: stepTimeout, active: map[string]*running{}}
	for _, d := range definitions {
		if err = s.add(d, records[d.ID]); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// add prepares a plugin with what an owner chose before. It is called before the
// plugins run, or with saving held.
func (s *Service) add(d Definition, record database.PluginRecord) error {
	r, err := s.prepare(d, json.RawMessage(record.Payload), record.Servers)
	if err != nil {
		// One plugin never keeps HiveOps from starting.
		s.log.Warn("a plugin is off because it could not start with its stored settings", "plugin", d.ID)
		problem := "The stored settings cannot be used. Check them and save again."
		if !errors.Is(err, ErrSettings) {
			problem = "It could not be started. The HiveOps log has the details. Save again to try once more."
			s.log.Error("a plugin could not be started", "plugin", d.ID, "error", err)
		}
		r = &running{definition: d, servers: record.Servers, log: s.log.With("plugin", d.ID)}
		if r.settings, err = check(d.Fields, nil); err != nil {
			return err
		}
		r.fail(problem)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[d.ID] == nil {
		s.definitions = append(s.definitions, d)
	} else {
		s.definitions = slices.Clone(s.definitions)
		s.definitions[slices.IndexFunc(s.definitions, func(v Definition) bool { return v.ID == d.ID })] = d
	}
	s.active[d.ID] = r
	return nil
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
	if d.external && len(servers) == 0 {
		return r, nil // a file runs only while it is on somewhere
	}
	r.instance, err = d.Open(Host{Store: s.store, Log: r.log, Shadow: s.shadow, Servers: slices.Clone(servers)}, payload)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			r.close()
		}
	}()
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

func (r *running) close() {
	if r.instance.Close != nil {
		r.instance.Close()
	}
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
		r.close()
		return true
	case <-time.After(s.stopWait):
		if r.instance.Close != nil {
			// A program of its own can always be ended, and then nothing waits for it.
			r.close()
			select {
			case <-done:
				return true
			case <-time.After(s.stopWait):
			}
		}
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

// Page is a plugin that stands in for a page of HiveOps. Files is the address of the
// script that draws it.
type Page struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Files string `json:"files"`
}

// Pages says which plugin has which page of HiveOps, for somebody who may see these
// servers. The plugin that is first in the catalog has it.
func (s *Service) Pages(servers []database.StatServer) map[string]Page {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pages := map[string]Page{}
	for _, d := range s.definitions {
		r := s.active[d.ID]
		if !r.on.Load() || r.instance.Data == nil || len(r.visible(servers)) == 0 {
			continue
		}
		for _, page := range r.instance.Replaces {
			if pages[page].ID == "" {
				pages[page] = Page{d.ID, d.Name, s.files.web(d.ID)}
			}
		}
	}
	return pages
}

// Replacing reports whether any page is replaced at all.
func (s *Service) Replacing() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.active {
		if r.on.Load() && r.instance.Data != nil && len(r.instance.Replaces) > 0 {
			return true
		}
	}
	return false
}

func (r *running) visible(servers []database.StatServer) []database.StatServer {
	list := []database.StatServer{}
	for _, v := range servers {
		if slices.Contains(r.servers, v.ID) {
			list = append(list, v)
		}
	}
	return list
}

// Data asks a plugin for a page. A plugin that is off, or only on for servers the
// reader may not see, is the same as an unknown one.
func (s *Service) Data(ctx context.Context, id string, v Request) (any, error) {
	return s.page(id, v, func(i Instance) func(Request) (any, error) {
		if i.Data == nil {
			return nil
		}
		return func(v Request) (any, error) { return i.Data(ctx, v) }
	})
}

// Change passes on what staff want to change on a page of a plugin.
func (s *Service) Change(ctx context.Context, id string, v Request, body json.RawMessage) (any, error) {
	return s.page(id, v, func(i Instance) func(Request) (any, error) {
		if i.Change == nil {
			return nil
		}
		return func(v Request) (any, error) { return i.Change(ctx, v, body) }
	})
}

func (s *Service) page(id string, v Request, pick func(Instance) func(Request) (any, error)) (result any, err error) {
	s.mu.RLock()
	r := s.active[id]
	var answer func(Request) (any, error)
	if r != nil && r.on.Load() {
		answer = pick(r.instance)
	}
	on := answer != nil
	if on {
		v.Servers = r.visible(v.Servers)
		if on = len(v.Servers) > 0; on {
			r.busy.Add(1)
		}
	}
	s.mu.RUnlock()
	if !on {
		return nil, ErrUnknown
	}
	defer r.busy.Done()
	if !r.guard(func() { result, err = answer(v) }) {
		return nil, errors.New("the plugin stopped")
	}
	return result, err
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
	File   bool     `json:"file"` // it can be removed
}
type Overview struct {
	Plugins []State           `json:"plugins"`
	Servers []database.Server `json:"servers"`
	Shadow  bool              `json:"shadow_mode"`
	Folder  string            `json:"folder"`
	Files   []FileState       `json:"files"` // those that wait for an owner
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	servers, err := s.store.Servers(ctx)
	if err != nil {
		return Overview{}, err
	}
	v := Overview{Plugins: []State{}, Servers: servers, Shadow: s.shadow, Files: []FileState{}}
	if s.files != nil {
		if v.Folder, v.Files, err = s.waiting(ctx); err != nil {
			return Overview{}, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	taken := map[string]map[string]bool{} // command, then server
	for _, d := range s.definitions {
		r := s.active[d.ID]
		state := State{ID: d.ID, Name: d.Name, Version: d.Version, Author: d.Author, Text: d.Text, Fields: d.Fields, Settings: r.settings, Servers: []string{}, Running: r.on.Load(), Dropped: r.dropped.Load(), Hidden: []string{}, File: d.external}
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
	kept := false
	defer func() {
		if !kept {
			r.close()
		}
	}()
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
	kept = true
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
