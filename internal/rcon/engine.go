package rcon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

type cachedReply struct {
	reply    Reply
	at       time.Time
	recorded bool
}
type Engine struct {
	ctx         context.Context
	cancel      context.CancelFunc
	store       *database.Store
	vault       *security.Vault
	scheduler   *Scheduler
	shadow      bool
	timeout     time.Duration
	interval    time.Duration
	log         *slog.Logger
	mu          sync.Mutex
	cache       map[string]cachedReply
	window      time.Time
	submissions int
	delays      map[string]Delay // by peer
	exchange    func(context.Context, string, Credential, string, time.Duration) Reply
}

func New(ctx context.Context, store *database.Store, c config.Config, log *slog.Logger) (*Engine, error) {
	vault, err := security.NewVault(c.CredentialKey)
	if err != nil {
		return nil, err
	}
	if err := store.RecoverRCONCommands(ctx); err != nil {
		return nil, errors.New("cannot recover interrupted RCON command records")
	}
	child, cancel := context.WithCancel(ctx)
	timeout := c.RCONTimeout
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	interval := c.RCONInterval
	if interval <= 0 {
		interval = time.Second
	}
	engine := &Engine{interval: interval, ctx: child, cancel: cancel, store: store, vault: vault, shadow: c.Shadow, timeout: timeout, log: log, cache: make(map[string]cachedReply), delays: make(map[string]Delay)}
	engine.exchange = engine.timed
	engine.scheduler = NewScheduler(child, c.RCONWorkers, c.RCONQueueSize, c.RCONInterval)
	return engine, nil
}

// Delay is how long a server recently took to answer RCON requests.
type Delay struct {
	MS         float64 `json:"ms"`
	MeasuredAt int64   `json:"measured_at"`
}

// timed measures every request HiveOps sends anyway. It smooths the round trip,
// so one slow answer does not look like a slow server, and sends nothing extra.
func (e *Engine) timed(ctx context.Context, peer string, credential Credential, text string, timeout time.Duration) Reply {
	reply := Exchange(ctx, peer, credential, text, timeout)
	if reply.FirstAnswer > 0 {
		ms := float64(reply.FirstAnswer) / float64(time.Millisecond)
		e.mu.Lock()
		defer e.mu.Unlock()
		if v, ok := e.delays[peer]; ok {
			ms = v.MS + (ms-v.MS)*0.2
		} else if len(e.delays) >= 1000 {
			clear(e.delays)
		}
		e.delays[peer] = Delay{ms, time.Now().UnixMilli()}
	}
	return reply
}

// Delay returns the zero value until a server has answered.
func (e *Engine) Delay(ctx context.Context, serverID string) (Delay, error) {
	settings, err := e.store.RCONSettings(ctx, serverID)
	if errors.Is(err, sql.ErrNoRows) {
		return Delay{}, nil
	}
	if err != nil {
		return Delay{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.delays[net.JoinHostPort(settings.PeerIP, strconv.Itoa(settings.BoundPort))], nil
}

func (e *Engine) Close() {
	e.cancel()
	e.scheduler.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := e.store.RecoverRCONCommands(ctx); err != nil {
		e.log.Warn("RCON interruption records will be reconciled at next startup")
	}
}
func binding(v database.RCONSettings) string {
	return fmt.Sprintf("HiveOps/RCON/v1\x00%s\x00%s\x00%d\x00%s\x00%s", v.ServerID, v.BoundHost, v.BoundPort, v.PeerIP, v.Transport)
}

type Metadata struct {
	Configured      bool                   `json:"configured"`
	KeyAvailable    bool                   `json:"key_available"`
	Shadow          bool                   `json:"shadow_mode"`
	EndpointMatches bool                   `json:"endpoint_matches"`
	Settings        *database.RCONSettings `json:"settings,omitempty"`
	Queue           QueueStatus            `json:"queue"`
}

func (e *Engine) Metadata(ctx context.Context, serverID string) (Metadata, error) {
	meta := Metadata{KeyAvailable: e.vault != nil, Shadow: e.shadow, Queue: e.scheduler.Snapshot(serverID)}
	server, err := e.store.Server(ctx, serverID)
	if err != nil {
		return meta, err
	}
	settings, err := e.store.RCONSettings(ctx, serverID)
	if errors.Is(err, sql.ErrNoRows) {
		return meta, nil
	}
	if err != nil {
		return meta, err
	}
	meta.Configured = true
	meta.EndpointMatches = server.Address == settings.BoundHost && server.Port == settings.BoundPort
	meta.Settings = &settings
	return meta, nil
}

type ConfigureRequest struct {
	Transport     string `json:"transport"`
	Secret        string `json:"secret"`
	AllowControl  bool   `json:"allow_control"`
	AcceptLegacy  bool   `json:"accept_legacy"`
	RosterPolling bool   `json:"roster_polling"`
}

func (e *Engine) Configure(ctx context.Context, serverID, actor string, input ConfigureRequest) error {
	user, permissionErr := e.store.User(ctx, actor)
	if permissionErr != nil || !security.Allowed(user.Role, "rcon.configure") {
		return ErrPermission
	}
	if e.vault == nil {
		return ErrLocked
	}
	if input.Transport == "legacy" && !input.AcceptLegacy {
		return errors.New("explicit acknowledgement is required for plaintext legacy RCON")
	}
	plain, fingerprint, err := ValidateCredential(Credential{Transport: input.Transport, Secret: []byte(input.Secret)})
	if err != nil {
		return err
	}
	defer clear(plain)
	server, err := e.store.Server(ctx, serverID)
	if err != nil {
		return err
	}
	var peer net.IP
	if ip := net.ParseIP(server.Address); ip != nil {
		peer = ip.To4()
	} else {
		addresses, err := net.DefaultResolver.LookupIPAddr(ctx, server.Address)
		if err != nil {
			return errors.New("server hostname cannot be resolved")
		}
		for _, address := range addresses {
			if address.IP.To4() != nil {
				peer = address.IP.To4()
				break
			}
		}
	}
	if peer == nil {
		return errors.New("the inspected IW4x RCON adapter requires an IPv4 endpoint")
	}
	settings := database.RCONSettings{ServerID: serverID, Transport: input.Transport, BoundHost: server.Address, BoundPort: server.Port, PeerIP: peer.String(), Fingerprint: fingerprint, AllowControl: input.AllowControl, Revision: security.Token(), UpdatedAt: time.Now().UnixMilli()}
	settings.RosterPolling = input.RosterPolling
	settings.Credential, err = e.vault.Seal(plain, binding(settings))
	if err != nil {
		return ErrLocked
	}
	if err := e.store.SaveRCONSettings(ctx, settings, actor); err != nil {
		return errors.New("cannot save RCON settings; verify the registered endpoint and database")
	}
	e.scheduler.CancelServer(serverID)
	return nil
}
func (e *Engine) DeleteSettings(ctx context.Context, serverID, actor string) error {
	user, permissionErr := e.store.User(ctx, actor)
	if permissionErr != nil || !security.Allowed(user.Role, "rcon.configure") {
		return ErrPermission
	}
	if err := e.store.DeleteRCONSettings(ctx, serverID, actor); err != nil {
		return errors.New("cannot remove RCON credentials")
	}
	e.scheduler.CancelServer(serverID)
	return nil
}
func (e *Engine) Invalidate(serverID string) { e.scheduler.CancelServer(serverID) }

func (e *Engine) Submit(ctx context.Context, serverID, actorID string, request Request) (database.RCONCommand, error) {
	if !e.admit() {
		return database.RCONCommand{}, ErrRateLimited
	}
	directive, err := Compile(request)
	if err != nil {
		return database.RCONCommand{}, err
	}
	capability, name := "rcon.execute", ""
	if directive.Action == "console" {
		capability = "rcon.console"
		if name, err = CheckConsole(directive.Text); err != nil {
			return database.RCONCommand{}, err
		}
	}
	return e.enqueue(ctx, serverID, actorID, operation{
		directive: directive, confirmed: request.Confirm, lifetime: CommandLifetime,
		permitted: func(ctx context.Context) bool {
			allowed, err := e.store.ServerAllowed(ctx, actorID, serverID, capability)
			return err == nil && allowed
		},
		send: func(ctx context.Context, peer string, credential Credential) Reply {
			reply := e.exchange(ctx, peer, credential, directive.Text, e.timeout)
			if name != "" {
				reply.Output, reply.Detail = hidePasswords(reply.Output), "Console command "+name+": "+reply.Detail
			}
			return reply
		},
	})
}

func (e *Engine) admit() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	if now.Sub(e.window) >= time.Second {
		e.window = now
		e.submissions = 0
	}
	e.submissions++
	return e.submissions <= 20
}

// operation is one scheduled unit of work. permitted is evaluated on acceptance
// and again immediately before dispatch; done runs after the durable record.
type operation struct {
	directive Directive
	confirmed bool
	lifetime  time.Duration
	permitted func(context.Context) bool
	send      func(context.Context, string, Credential) Reply
	done      func(Reply)
	// unrecorded skips the durable record, never a check.
	unrecorded bool
}

// enqueue applies the shared shadow, control, credential and endpoint gates.
func (e *Engine) enqueue(ctx context.Context, serverID, actorID string, op operation) (database.RCONCommand, error) {
	var record database.RCONCommand
	directive := op.directive
	if !op.permitted(ctx) {
		return record, ErrPermission
	}
	server, err := e.store.Server(ctx, serverID)
	if err != nil {
		return record, err
	}
	create := e.store.CreateRCONCommand
	if op.unrecorded {
		create = func(context.Context, database.RCONCommand) error { return nil }
	}
	record = database.RCONCommand{ID: security.Token(), ServerID: serverID, ActorID: actorID, Action: directive.Action, State: "queued", Detail: "Accepted; queued commands may continue after this browser request completes", RequestedAt: time.Now().UnixMilli()}
	if err := Authorize(directive, e.shadow, true, op.confirmed); err != nil {
		record.State = "blocked"
		record.Detail = err.Error()
		record.FinishedAt = time.Now().UnixMilli()
		if save := create(ctx, record); save != nil {
			return record, ErrPersistence
		}
		return record, err
	}
	if e.vault == nil {
		return record, ErrLocked
	}
	settings, err := e.store.RCONSettings(ctx, serverID)
	if err != nil {
		return record, errors.New("configure RCON credentials before submitting a command")
	}
	if server.Address != settings.BoundHost || server.Port != settings.BoundPort {
		return record, errors.New("server endpoint changed; reconfigure RCON credentials")
	}
	if err := Authorize(directive, e.shadow, settings.AllowControl, op.confirmed); err != nil {
		record.State = "blocked"
		record.Detail = err.Error()
		record.FinishedAt = time.Now().UnixMilli()
		if save := create(ctx, record); save != nil {
			return record, ErrPersistence
		}
		return record, err
	}
	taskCtx, cancel := context.WithTimeout(e.ctx, op.lifetime)
	t := &task{id: record.ID, server: serverID, peer: net.JoinHostPort(settings.PeerIP, strconv.Itoa(settings.BoundPort)), priority: directive.Priority, ctx: taskCtx, cancel: cancel}
	t.run = func(runCtx context.Context) Reply {
		return e.dispatch(runCtx, record, op, settings.Revision, t.peer)
	}
	t.finish = func(reply Reply) {
		if !op.unrecorded {
			e.finish(record, reply)
		}
		if op.done != nil {
			op.done(reply)
		}
	}
	if err := e.scheduler.Enqueue(t, func() error { return create(ctx, record) }); err != nil {
		cancel()
		if errors.Is(err, ErrFull) || errors.Is(err, ErrStopped) {
			return record, err
		}
		return record, ErrPersistence
	}
	return record, nil
}
func (e *Engine) dispatch(ctx context.Context, record database.RCONCommand, op operation, revision, peer string) Reply {
	cancelled := func(detail string) Reply { return Reply{State: "cancelled", Detail: detail} }
	if ctx.Err() != nil {
		return cancelled("Command cancelled before dispatch")
	}
	if !op.permitted(ctx) {
		return cancelled("Actor permission or the reason for this command no longer applies")
	}
	server, err := e.store.Server(ctx, record.ServerID)
	if err != nil {
		return cancelled("Server no longer exists")
	}
	settings, err := e.store.RCONSettings(ctx, record.ServerID)
	if err != nil || settings.Revision != revision || settings.BoundHost != server.Address || settings.BoundPort != server.Port || peer != net.JoinHostPort(settings.PeerIP, strconv.Itoa(settings.BoundPort)) {
		return cancelled("RCON configuration or endpoint changed while queued")
	}
	if err := Authorize(op.directive, e.shadow, settings.AllowControl, op.confirmed); err != nil {
		return cancelled("Command policy no longer permits dispatch")
	}
	plain, err := e.vault.Open(settings.Credential, binding(settings))
	if err != nil {
		return Reply{State: "not_sent", Detail: "RCON credential could not be opened; verify the credential key"}
	}
	defer clear(plain)
	if ctx.Err() != nil {
		return cancelled("Command cancelled before dispatch")
	}
	if !op.unrecorded {
		if err := e.store.StartRCONCommand(ctx, record.ID); err != nil {
			return Reply{State: "not_sent", Detail: "Cannot durably record dispatch; no request sent"}
		}
	}
	return op.send(ctx, peer, Credential{Transport: settings.Transport, Secret: plain})
}
func (e *Engine) finish(record database.RCONCommand, reply Reply) {
	if e.ctx.Err() != nil {
		return
	}
	e.mu.Lock()
	now := time.Now()
	for id, cached := range e.cache {
		if now.Sub(cached.at) > 5*time.Minute {
			delete(e.cache, id)
		}
	}
	if len(e.cache) >= 64 {
		var oldestID string
		var oldest time.Time
		for id, cached := range e.cache {
			if oldestID == "" || cached.at.Before(oldest) {
				oldestID = id
				oldest = cached.at
			}
		}
		delete(e.cache, oldestID)
	}
	e.cache[record.ID] = cachedReply{reply: reply, at: now}
	e.mu.Unlock()
	record.State = reply.State
	record.Detail = reply.Detail
	ctx, cancel := context.WithTimeout(e.ctx, 3*time.Second)
	err := e.store.FinishRCONCommand(ctx, record)
	cancel()
	if err != nil {
		e.log.Warn("RCON outcome captured but durable completion could not be recorded", "command_id", record.ID)
		return
	}
	e.mu.Lock()
	if cached, ok := e.cache[record.ID]; ok {
		cached.recorded = true
		e.cache[record.ID] = cached
	}
	e.mu.Unlock()
}

type CommandView struct {
	database.RCONCommand
	Response           *Reply `json:"response,omitempty"`
	OutputExpired      bool   `json:"output_expired"`
	CompletionRecorded bool   `json:"completion_recorded"`
}

func (e *Engine) Command(ctx context.Context, serverID, id string) (CommandView, error) {
	record, err := e.store.RCONCommand(ctx, id)
	if err != nil {
		return CommandView{}, err
	}
	if record.ServerID != serverID {
		return CommandView{}, sql.ErrNoRows
	}
	result := CommandView{RCONCommand: record, CompletionRecorded: record.State != "queued" && record.State != "running"}
	e.mu.Lock()
	cached, ok := e.cache[id]
	if ok && time.Since(cached.at) > 5*time.Minute {
		delete(e.cache, id)
		ok = false
	}
	e.mu.Unlock()
	if ok {
		reply := cached.reply
		result.Response = &reply
		result.CompletionRecorded = cached.recorded
	} else if record.State == "response_received" {
		result.OutputExpired = true
	}
	return result, nil
}
func (e *Engine) Cancel(ctx context.Context, serverID, id, actorID string) (bool, error) {
	allowed, err := e.store.ServerAllowed(ctx, actorID, serverID, "rcon.execute")
	if err != nil || !allowed {
		return false, ErrPermission
	}
	return e.scheduler.Cancel(serverID, id), nil
}
func (e *Engine) KeyAvailable() bool { return e.vault != nil }
