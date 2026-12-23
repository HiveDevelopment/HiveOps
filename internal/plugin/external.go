package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

const (
	startTimeout = 30 * time.Second // a virus scanner may look at the program first
	endTimeout   = 5 * time.Second
)

// What the two sides send each other.
type (
	greeting struct {
		API      int             `json:"api"`
		Schema   int             `json:"schema"`
		ID       string          `json:"id"`
		Provider string          `json:"provider"`
		DSN      string          `json:"dsn"`
		DataDir  string          `json:"data_dir"`
		Shadow   bool            `json:"shadow"`
		Servers  []string        `json:"servers"`
		Settings json.RawMessage `json:"settings,omitempty"`
		Args     []string        `json:"args,omitempty"` // for a command instead of the plugin
		Command  bool            `json:"command,omitempty"`
	}
	offer struct {
		Commands []offeredCommand `json:"commands"`
		Replaces []string         `json:"replaces"`
		Live     bool             `json:"live"`
		Data     bool             `json:"data"`
		Change   bool             `json:"change"`
	}
	offeredCommand struct {
		Name      string `json:"name"`
		Rank      int    `json:"rank"`
		Syntax    string `json:"syntax"`
		Text      string `json:"text"`
		Broadcast bool   `json:"broadcast"`
		Private   bool   `json:"private"`
	}
	wireRequest struct {
		Path    string                `json:"path"`
		Query   url.Values            `json:"query"`
		Public  bool                  `json:"public"`
		Actor   string                `json:"actor"`
		May     []string              `json:"may"`
		Servers []database.StatServer `json:"servers"`
		Rules   database.Rules        `json:"rules"`
		Body    json.RawMessage       `json:"body,omitempty"`
	}
	wireCaller struct {
		Call       int64  `json:"call"`
		Command    string `json:"command"`
		ServerID   string `json:"server_id"`
		ServerName string `json:"server_name"`
		PlayerID   string `json:"player_id"`
		GUID       string `json:"guid"`
		Name       string `json:"name"`
		Rank       int    `json:"rank"`
		Arguments  string `json:"arguments"`
		Prefix     string `json:"prefix"`
	}
	callback struct {
		Call  int64    `json:"call"`
		Lines []string `json:"lines,omitempty"`
		Term  string   `json:"term,omitempty"`
	}
	foundPlayer struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
)

// program is a running plugin file.
type program struct {
	*link
	log    *slog.Logger
	out    io.Writer // of a command
	cmd    *exec.Cmd
	stdin  io.Closer
	ended  chan struct{} // closed when it is gone
	once   sync.Once
	calls  atomic.Int64
	mu     sync.Mutex
	caller map[int64]chat.Caller
}

// tail keeps the end of what a program writes to its error output.
type tail struct {
	mu   sync.Mutex
	text []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text = append(t.text, p...)
	if n := len(t.text) - 16<<10; n > 0 {
		t.text = append([]byte(nil), t.text[n:]...)
	}
	return len(p), nil
}

// places are the lines of a Go crash that name code, without the message, which may
// hold player text.
func (t *tail) places() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	list := []string{}
	for line := range strings.Lines(string(t.text)) {
		if line = strings.TrimSpace(line); strings.Contains(line, ".go:") && len(list) < 20 {
			list = append(list, line)
		}
	}
	return strings.Join(list, "\n")
}

// environment leaves out everything that belongs to HiveOps, such as passwords.
func environment() []string {
	list := []string{}
	for _, name := range []string{"SystemRoot", "SystemDrive", "TEMP", "TMP", "TMPDIR", "TZ", "PATH", "HOME", "USERPROFILE", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v, ok := os.LookupEnv(name); ok {
			list = append(list, name+"="+v)
		}
	}
	return list
}

func startProgram(path string, hello greeting, log *slog.Logger, out io.Writer) (*program, offer, error) {
	var v offer
	p := &program{log: log, out: out, cmd: exec.Command(path), ended: make(chan struct{}), caller: map[int64]chat.Caller{}}
	p.cmd.Env = environment()
	stdin, err := p.cmd.StdinPipe()
	if err != nil {
		return nil, v, err
	}
	p.stdin = stdin
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, v, err
	}
	crash := &tail{}
	p.cmd.Stderr = crash
	p.link = newLink(stdin, p.answer)
	if err = p.cmd.Start(); err != nil {
		return nil, v, errors.New("the plugin program cannot be started; the plugins folder must allow programs to run")
	}
	go func() {
		defer close(p.ended)
		problem := p.follow(context.Background(), stdout)
		if problem != nil {
			_ = p.cmd.Process.Kill()
		}
		err := p.cmd.Wait()
		if problem != nil || err != nil {
			if places := crash.places(); places != "" {
				log.Error("a plugin program crashed", "stack", places)
			} else {
				log.Warn("a plugin program ended", "error", errors.Join(problem, err))
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	if err = p.ask(ctx, "hello", hello, &v); err != nil {
		p.close()
		return nil, v, err
	}
	return p, v, nil
}

// close asks the program to end, and ends it when it does not.
func (p *program) close() {
	p.once.Do(func() {
		p.stdin.Close()
		select {
		case <-p.ended:
		case <-time.After(endTimeout):
			_ = p.cmd.Process.Kill()
			<-p.ended
		}
	})
}

// answer is what the program may ask of HiveOps.
func (p *program) answer(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case "log":
		p.relay(raw)
		return nil, nil
	case "print":
		var text string
		if p.out != nil && json.Unmarshal(raw, &text) == nil {
			_, _ = io.WriteString(p.out, text)
		}
		return nil, nil
	}
	var v callback
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	p.mu.Lock()
	caller, ok := p.caller[v.Call]
	p.mu.Unlock()
	if !ok {
		return nil, errors.New("this command is over")
	}
	switch method {
	case "tell":
		return nil, caller.Tell(v.Lines...)
	case "find":
		id, name, err := caller.Find(v.Term)
		return foundPlayer{id, name}, err
	}
	return nil, errors.New("unknown request")
}

// relay writes a log record of the program to the HiveOps log.
func (p *program) relay(raw json.RawMessage) {
	record := map[string]any{}
	if len(raw) > 64<<10 || json.Unmarshal(raw, &record) != nil {
		return
	}
	var level slog.Level
	text, _ := record[slog.LevelKey].(string)
	if level.UnmarshalText([]byte(text)) != nil {
		level = slog.LevelInfo
	}
	message, _ := record[slog.MessageKey].(string)
	attributes := []any{}
	for _, name := range sortedKeys(record) {
		if name != slog.LevelKey && name != slog.MessageKey && name != slog.TimeKey && name != "plugin" {
			attributes = append(attributes, name, record[name])
		}
	}
	p.log.Log(context.Background(), level, message, attributes...)
}

func sortedKeys(m map[string]any) []string {
	list := []string{}
	for k := range m {
		list = append(list, k)
	}
	slices.Sort(list)
	return list
}

func hello(id string, c config.Config, h Host) greeting {
	return greeting{API: API, Schema: database.CurrentSchemaVersion, ID: id, Provider: c.Provider, DSN: c.DSN, DataDir: c.DataDir, Shadow: h.Shadow, Servers: h.Servers}
}

// openProgram is Open for a plugin in a file: every instance is a program of its own.
func openProgram(path, id string, c config.Config) func(Host, json.RawMessage) (Instance, error) {
	return func(h Host, settings json.RawMessage) (Instance, error) {
		first := hello(id, c, h)
		first.Settings = settings
		p, v, err := startProgram(path, first, h.Log, nil)
		if err != nil {
			return Instance{}, err
		}
		result := Instance{Replaces: v.Replaces, Close: p.close, Run: func(ctx context.Context) error {
			return p.ask(ctx, "run", nil, nil)
		}}
		for _, c := range v.Commands {
			result.Commands = append(result.Commands, chat.Extra{Name: c.Name, Rank: c.Rank, Syntax: c.Syntax, Text: c.Text, Broadcast: c.Broadcast, Private: c.Private, Run: func(ctx context.Context, caller chat.Caller) error {
				return p.command(ctx, c.Name, caller)
			}})
		}
		if v.Live {
			result.Live = func(ctx context.Context, line ingestion.Line) { _ = p.ask(ctx, "live", line, nil) }
		}
		page := func(ctx context.Context, method string, r Request, body json.RawMessage) (any, error) {
			w := wireRequest{Path: r.Path, Query: r.Query, Public: r.Public, Actor: r.Actor, Servers: r.Servers, Rules: h.Store.Rules(), Body: body}
			for _, name := range security.Names() {
				if r.May != nil && r.May(name) {
					w.May = append(w.May, name)
				}
			}
			var answer json.RawMessage
			err := p.ask(ctx, method, w, &answer)
			return answer, err
		}
		if v.Data {
			result.Data = func(ctx context.Context, r Request) (any, error) { return page(ctx, "data", r, nil) }
		}
		if v.Change {
			result.Change = func(ctx context.Context, r Request, body json.RawMessage) (any, error) {
				return page(ctx, "change", r, body)
			}
		}
		return result, nil
	}
}

func (p *program) command(ctx context.Context, name string, caller chat.Caller) error {
	id := p.calls.Add(1)
	p.mu.Lock()
	p.caller[id] = caller
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.caller, id)
		p.mu.Unlock()
	}()
	err := p.ask(ctx, "command", wireCaller{Call: id, Command: name, ServerID: caller.ServerID, ServerName: caller.ServerName, PlayerID: caller.PlayerID, GUID: caller.GUID, Name: caller.Name, Rank: caller.Rank, Arguments: caller.Arguments, Prefix: caller.Prefix}, nil)
	if errors.Is(err, errEnded) {
		return chat.Refuse("This command stopped working. Tell the owner")
	}
	return err
}

// Serve is the main function of a plugin program: it offers the plugin to the HiveOps
// that started it, until that ends the conversation.
func Serve(d Definition) {
	if len(os.Args) > 1 || !piped() {
		os.Stderr.WriteString(d.Name + " " + d.Version + " is a plugin for HiveOps. Put its zip file in the plugins folder of HiveOps.\n")
		os.Exit(2)
	}
	ignoreInterrupt() // HiveOps gets it too, and ends its plugins in order
	if err := serve(d, os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
}

func piped() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice == 0
}

type printer struct{ *link }

func (p printer) Write(text []byte) (int, error) { return len(text), p.tell("print", string(text)) }

// recorder sends log records on.
type recorder struct{ *link }

func (r recorder) Write(line []byte) (int, error) {
	return len(line), r.tell("log", json.RawMessage(bytes.TrimSpace(line)))
}

func serve(d Definition, in io.Reader, out io.Writer) error {
	c := &served{definition: d}
	c.link = newLink(out, c.answer)
	c.log = slog.New(slog.NewJSONHandler(recorder{c.link}, nil))
	c.link.panicked = func(stack string) { c.log.Error("a plugin stopped after an internal error", "stack", stack) }
	defer func() {
		if c.store != nil {
			c.store.DB.Close()
		}
	}()
	return c.link.follow(context.Background(), in)
}

type served struct {
	link       *link
	definition Definition
	log        *slog.Logger
	store      *database.Store
	mu         sync.RWMutex
	instance   *Instance
}

func (c *served) answer(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method == "hello" {
		return c.hello(ctx, raw)
	}
	c.mu.RLock()
	i := c.instance
	c.mu.RUnlock()
	if i == nil {
		return nil, errors.New("the plugin was not opened")
	}
	switch method {
	case "run":
		if i.Run == nil {
			<-ctx.Done()
			return nil, nil
		}
		return nil, i.Run(ctx)
	case "live":
		var line ingestion.Line
		if err := json.Unmarshal(raw, &line); err != nil || i.Live == nil {
			return nil, err
		}
		i.Live(ctx, line)
		return nil, nil
	case "data", "change":
		var w wireRequest
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		c.store.SetRules(w.Rules)
		r := Request{Path: w.Path, Query: w.Query, Public: w.Public, Actor: w.Actor, Servers: w.Servers}
		if !w.Public {
			r.May = func(name string) bool { return slices.Contains(w.May, name) }
		}
		if method == "data" && i.Data != nil {
			return i.Data(ctx, r)
		}
		if method == "change" && i.Change != nil {
			return i.Change(ctx, r, w.Body)
		}
	case "command":
		var w wireCaller
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		for _, v := range i.Commands {
			if v.Name == w.Command {
				return nil, v.Run(ctx, chat.Caller{ServerID: w.ServerID, ServerName: w.ServerName, PlayerID: w.PlayerID, GUID: w.GUID, Name: w.Name, Rank: w.Rank, Arguments: w.Arguments, Prefix: w.Prefix,
					Tell: func(lines ...string) error { return c.link.ask(ctx, "tell", callback{Call: w.Call, Lines: lines}, nil) },
					Find: func(term string) (string, string, error) {
						var v foundPlayer
						err := c.link.ask(ctx, "find", callback{Call: w.Call, Term: term}, &v)
						return v.ID, v.Name, err
					}})
			}
		}
	}
	return nil, ErrUnknown
}

func (c *served) hello(ctx context.Context, raw json.RawMessage) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var g greeting
	if err := json.Unmarshal(raw, &g); err != nil || c.store != nil {
		return nil, errors.New("this is not how a plugin is opened")
	}
	if g.API != API || g.Schema != database.CurrentSchemaVersion || g.ID != c.definition.ID {
		return nil, errors.New("this plugin was made for another version of HiveOps")
	}
	var err error
	if c.store, err = database.OpenExisting(ctx, config.Config{Provider: g.Provider, DSN: g.DSN, DataDir: g.DataDir}); err != nil {
		return nil, err
	}
	h := Host{Store: c.store, Log: c.log, Shadow: g.Shadow, Servers: g.Servers, DataDir: g.DataDir}
	if g.Command {
		if c.definition.Command == nil {
			return nil, errors.New("this plugin has no commands for the command line")
		}
		c.instance = &Instance{Run: func(ctx context.Context) error {
			return c.definition.Command(ctx, h, g.Args, printer{c.link})
		}}
		return offer{}, nil
	}
	i, err := c.definition.Open(h, g.Settings)
	if err != nil {
		return nil, err
	}
	c.instance = &i
	v := offer{Replaces: i.Replaces, Live: i.Live != nil, Data: i.Data != nil, Change: i.Change != nil}
	for _, e := range i.Commands {
		v.Commands = append(v.Commands, offeredCommand{e.Name, e.Rank, e.Syntax, e.Text, e.Broadcast, e.Private})
	}
	return v, nil
}
