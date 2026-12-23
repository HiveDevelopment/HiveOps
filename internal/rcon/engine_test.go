package rcon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func engineFixture(t *testing.T, shadow bool) (*Engine, *database.Store) {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: shadow, CredentialKey: bytes.Repeat([]byte{9}, 32), RCONInterval: time.Millisecond, RCONWorkers: 1}
	store, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.DB.Close() })
	for _, role := range []string{"owner", "admin", "viewer"} {
		if _, err = store.DB.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`, role, role, "unused", role, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`, "server", "Fixture", "127.0.0.1", 28960, "iw4x", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`INSERT INTO server_access(user_id,server_id,manage,rcon_read,rcon_execute) VALUES ('admin','server',1,1,1)`); err != nil {
		t.Fatal(err)
	}
	engine, err := New(ctx, store, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)
	return engine, store
}
func waitCommand(t *testing.T, e *Engine, id string) CommandView {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v, err := e.Command(context.Background(), "server", id)
		if err != nil {
			t.Fatal(err)
		}
		if v.CompletionRecorded {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("command did not finish")
	return CommandView{}
}
func TestEngineShadowCredentialsAndOutputRetention(t *testing.T) {
	e, store := engineFixture(t, true)
	ctx := context.Background()
	var sends atomic.Int32
	e.exchange = func(context.Context, string, Credential, string, time.Duration) Reply {
		sends.Add(1)
		return Reply{State: "response_received", Output: "fixture response", Detail: "Response received"}
	}
	input := ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}
	if err := e.Configure(ctx, "server", "admin", input); !errors.Is(err, ErrPermission) {
		t.Fatal("admin credential bypass", err)
	}
	if err := e.Configure(ctx, "server", "owner", input); err != nil {
		t.Fatal(err)
	}
	settings, err := store.RCONSettings(ctx, "server")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(settings.Credential, input.Secret) || !strings.HasPrefix(settings.Credential, "v1:") {
		t.Fatal("plaintext credential persisted")
	}
	meta, err := e.Metadata(ctx, "server")
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(meta)
	if bytes.Contains(wire, []byte(input.Secret)) || bytes.Contains(wire, []byte(settings.Credential)) {
		t.Fatal("credential exposed in metadata")
	}
	blocked, err := e.Submit(ctx, "server", "owner", Request{Action: "map", Map: "mp_rust", Confirm: true})
	if !errors.Is(err, ErrShadow) || blocked.State != "blocked" {
		t.Fatal(blocked, err)
	}
	if sends.Load() != 0 {
		t.Fatal("shadow mutation dispatched")
	}
	if _, err = e.Submit(ctx, "server", "viewer", Request{Action: "status"}); !errors.Is(err, ErrPermission) {
		t.Fatal("viewer execution bypass")
	}
	record, err := e.Submit(ctx, "server", "admin", Request{Action: "status"})
	if err != nil {
		t.Fatal(err)
	}
	result := waitCommand(t, e, record.ID)
	if sends.Load() != 1 || result.Response == nil || result.Response.Output != "fixture response" {
		t.Fatal(result)
	}
	e.mu.Lock()
	cached := e.cache[record.ID]
	cached.at = time.Now().Add(-6 * time.Minute)
	e.cache[record.ID] = cached
	e.mu.Unlock()
	result, err = e.Command(ctx, "server", record.ID)
	if err != nil || !result.OutputExpired || result.Response != nil {
		t.Fatal("retention", result, err)
	}
	var payload string
	if err = store.DB.QueryRow(`SELECT detail FROM rcon_commands WHERE id=?`, record.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "fixture response") {
		t.Fatal("output persisted")
	}
}

func TestEngineRechecksQueuedPermissionAndNeverReplays(t *testing.T) {
	e, store := engineFixture(t, false)
	ctx := context.Background()
	started := make(chan struct{})
	release := make(chan struct{})
	var sends atomic.Int32
	e.exchange = func(ctx context.Context, _ string, _ Credential, _ string, _ time.Duration) Reply {
		if sends.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return Reply{State: "unknown", Detail: "No valid response"}
	}
	if err := e.Configure(ctx, "server", "owner", ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}); err != nil {
		t.Fatal(err)
	}
	first, err := e.Submit(ctx, "server", "owner", Request{Action: "status"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no dispatch")
	}
	second, err := e.Submit(ctx, "server", "admin", Request{Action: "map", Map: "mp_rust", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(`UPDATE users SET role='viewer' WHERE id='admin'`); err != nil {
		t.Fatal(err)
	}
	close(release)
	if result := waitCommand(t, e, first.ID); result.State != "unknown" {
		t.Fatal(result)
	}
	if result := waitCommand(t, e, second.ID); result.State != "cancelled" {
		t.Fatal(result)
	}
	if sends.Load() != 1 {
		t.Fatal("unauthorized dispatch or retry")
	}
}

func TestEngineRechecksQueuedServerGrant(t *testing.T) {
	e, store := engineFixture(t, false)
	ctx := context.Background()
	started := make(chan struct{})
	release := make(chan struct{})
	var sends atomic.Int32
	e.exchange = func(ctx context.Context, _ string, _ Credential, _ string, _ time.Duration) Reply {
		if sends.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return Reply{State: "unknown", Detail: "No valid response"}
	}
	if err := e.Configure(ctx, "server", "owner", ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}); err != nil {
		t.Fatal(err)
	}
	first, err := e.Submit(ctx, "server", "owner", Request{Action: "status"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no dispatch")
	}
	second, err := e.Submit(ctx, "server", "admin", Request{Action: "map", Map: "mp_rust", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReplaceServerAccess(ctx, "owner", "admin", nil); err != nil {
		t.Fatal(err)
	}
	close(release)
	if result := waitCommand(t, e, first.ID); result.State != "unknown" {
		t.Fatal(result)
	}
	if result := waitCommand(t, e, second.ID); result.State != "cancelled" {
		t.Fatal(result)
	}
	if sends.Load() != 1 {
		t.Fatal("unauthorized dispatch or retry")
	}
}

func TestRecoveryDoesNotReplay(t *testing.T) {
	e, store := engineFixture(t, true)
	ctx := context.Background()
	for _, state := range []string{"queued", "running"} {
		if err := store.CreateRCONCommand(ctx, database.RCONCommand{ID: state, ServerID: "server", ActorID: "owner", Action: "map", State: state, RequestedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	e.Close()
	for id, want := range map[string]string{"queued": "cancelled", "running": "unknown"} {
		record, err := store.RCONCommand(ctx, id)
		if err != nil || record.State != want {
			t.Fatal(record, err)
		}
	}
}

func TestConsoleCommandsNeedTheirOwnPermission(t *testing.T) {
	e, store := engineFixture(t, false)
	ctx := context.Background()
	e.exchange = func(_ context.Context, _ string, _ Credential, command string, _ time.Duration) Reply {
		return Reply{State: "response_received", Output: "ran " + command + "\nrcon_password is hunter2"}
	}
	if err := e.Configure(ctx, "server", "owner", ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}); err != nil {
		t.Fatal(err)
	}
	request := Request{Action: "console", Command: "set sv_hostname Private Name", Confirm: true}
	if _, err := e.Submit(ctx, "server", "admin", request); !errors.Is(err, ErrPermission) {
		t.Fatal("rcon_execute alone allowed the console", err)
	}
	request.Confirm = false
	if _, err := e.Submit(ctx, "server", "owner", request); err == nil {
		t.Fatal("no confirmation needed")
	}
	request.Confirm = true
	record, err := e.Submit(ctx, "server", "owner", request)
	if err != nil {
		t.Fatal(err)
	}
	result := waitCommand(t, e, record.ID)
	if result.Response == nil || !strings.Contains(result.Response.Output, "ran set sv_hostname Private Name") || strings.Contains(result.Response.Output, "hunter2") {
		t.Fatal(result.Response)
	}
	var detail string
	if err = store.DB.QueryRow(`SELECT detail FROM rcon_commands WHERE id=?`, record.ID).Scan(&detail); err != nil || strings.Contains(detail, "Private Name") {
		t.Fatal(detail, err)
	}
	for _, bad := range []string{"", "a;b", "a\nb", "set RCON_Password x", strings.Repeat("x", 600)} {
		if _, err := Compile(Request{Action: "console", Command: bad}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err = Compile(Request{Action: "status", Command: "quit"}); err == nil {
		t.Fatal("status took a command")
	}
}
