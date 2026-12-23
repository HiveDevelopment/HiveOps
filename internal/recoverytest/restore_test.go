package recoverytest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/httpapi"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

type tableProof struct {
	Rows   int    `json:"rows"`
	SHA256 string `json:"sha256"`
}
type drillResult struct {
	Provider                                                                                                                                              string                `json:"provider"`
	Image                                                                                                                                                 string                `json:"image"`
	ImageID                                                                                                                                               string                `json:"image_id"`
	ServerVersion                                                                                                                                         string                `json:"server_version"`
	DumpSHA256                                                                                                                                            string                `json:"dump_sha256"`
	Tables                                                                                                                                                map[string]tableProof `json:"tables"`
	Contract, NativeRestore, SessionRevocation, CommandReconciliation, LoginAndScopes, CredentialStatus, CheckpointResume, SourceUnchanged, ShadowDefault bool
}

func fingerprint(t *testing.T, ctx context.Context, s *database.Store) map[string]tableProof {
	t.Helper()
	tables, err := database.RecoveryTables(database.CurrentSchemaVersion)
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]tableProof)
	for _, table := range tables {
		rows, err := s.DB.QueryContext(ctx, `SELECT * FROM `+table)
		if err != nil {
			t.Fatal("cannot read fixture table", table)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal("cannot read fixture column names")
		}
		var canonical []string
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				t.Fatal("cannot scan fixture table")
			}
			data, err := json.Marshal(values)
			if err != nil {
				rows.Close()
				t.Fatal("cannot encode fixture row")
			}
			canonical = append(canonical, string(data))
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal("fixture row read failed")
		}
		sort.Strings(canonical)
		encoded, _ := json.Marshal(canonical)
		sum := sha256.Sum256(encoded)
		result[table] = tableProof{Rows: len(canonical), SHA256: hex.EncodeToString(sum[:])}
	}
	return result
}
func rawConnection(t *testing.T, ctx context.Context, d *disposableDB, name string) *database.Store {
	t.Helper()
	driver := "mysql"
	if d.provider == "postgresql" {
		driver = "pgx"
	}
	ready, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	for {
		db, err := sql.Open(driver, d.dsn(name))
		if err == nil {
			err = db.PingContext(ready)
		}
		if err == nil {
			db.SetMaxOpenConns(4)
			t.Cleanup(func() { db.Close() })
			return &database.Store{DB: db, Provider: d.provider}
		}
		if db != nil {
			db.Close()
		}
		select {
		case <-ready.Done():
			t.Fatal("fixture database connection timed out")
		case <-time.After(500 * time.Millisecond):
		}
	}
}
func contract(t *testing.T, ctx context.Context, d *disposableDB) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "go", "test", "-p", "1", "./internal/database", "-run", "^TestProviderContract$", "-count=1", "-v")
	cmd.Dir = root
	for _, value := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(value), "HIVEOPS_") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	key := map[string]string{"postgresql": "POSTGRESQL", "mysql": "MYSQL", "mariadb": "MARIADB"}[d.provider]
	cmd.Env = append(cmd.Env, "HIVEOPS_TEST_"+key+"_DSN="+d.dsn("hiveops_contract"))
	output, err := cmd.CombinedOutput()
	if err != nil {
		sanitized := strings.ReplaceAll(strings.ReplaceAll(string(output), d.appPassword, "[redacted]"), d.rootPassword, "[redacted]")
		t.Log(sanitized)
		t.Fatal("real provider contract failed")
	}
	// The second package adds its own servers to what the first one leaves.
	if strings.Count(string(output), "--- PASS: TestProviderContract/"+d.provider+" ") != 2 {
		t.Fatal("provider contract did not execute")
	}
}
func request(t *testing.T, base, path, method, cookie string, body any, want int) []byte {
	t.Helper()
	var input io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal("cannot encode fixture request")
		}
		input = bytes.NewReader(data)
	}
	r, err := http.NewRequest(method, base+path, input)
	if err != nil {
		t.Fatal("cannot construct fixture request")
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-HiveOps-Request", "1")
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal("fixture HTTP request failed")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil || response.StatusCode != want {
		t.Fatalf("fixture %s %s status=%d want=%d", method, path, response.StatusCode, want)
	}
	return data
}
func login(t *testing.T, base, user, password string) string {
	t.Helper()
	data, _ := json.Marshal(map[string]string{"username": user, "password": password})
	r, _ := http.NewRequest("POST", base+"/api/auth/login", bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-HiveOps-Request", "1")
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal("fixture login failed")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("restored login rejected")
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name == "hiveops_session" {
			return cookie.Name + "=" + cookie.Value
		}
	}
	t.Fatal("login session absent")
	return ""
}
func TestExternalBackupRestore(t *testing.T) {
	selection := os.Getenv("HIVEOPS_EXTERNAL_RESTORE_TEST")
	if selection == "" {
		t.Skip("opt-in Docker-owned restore drill; no external DSNs accepted")
	}
	if selection != "all" && selection != "postgresql" && selection != "mysql" && selection != "mariadb" {
		t.Fatal("select all/postgresql/mysql/mariadb")
	}
	var results []drillResult
	for _, provider := range []string{"postgresql", "mysql", "mariadb"} {
		if selection != "all" && selection != provider {
			continue
		}
		t.Run(provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			d := newDisposable(t, ctx, provider)
			contract(t, ctx, d)
			sourceRaw := rawConnection(t, ctx, d, "hiveops_source")
			sourceRaw.DB.Close()
			cfg := config.Config{Provider: provider, DSN: d.dsn("hiveops_source"), Shadow: true, Monitoring: false, PublicWeb: false, PublicChat: false, SessionTTL: time.Hour, RCONWorkers: 1, RCONQueueSize: 4, RCONTimeout: time.Second, RCONInterval: 500 * time.Millisecond}
			keyFile := filepath.Join(d.dir, "separate.key")
			if err := security.GenerateCredentialKeyFile(keyFile); err != nil {
				t.Fatal("cannot create fixture key")
			}
			key, err := security.ReadCredentialKey("", keyFile)
			if err != nil {
				t.Fatal("cannot read fixture key")
			}
			cfg.CredentialKey = key
			source, err := database.Open(ctx, cfg)
			if err != nil {
				t.Fatal("fixture schema initialization failed")
			}
			defer source.DB.Close()
			password := security.Token()
			hash, err := security.HashPassword(password)
			if err != nil {
				t.Fatal("cannot hash fixture password")
			}
			for _, role := range []string{"owner", "viewer"} {
				if _, err := source.DB.ExecContext(ctx, source.Bind(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`), role, role, hash, role, 1); err != nil {
					t.Fatal("cannot create fixture account")
				}
			}
			peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal("cannot create loopback fixture peer")
			}
			defer peer.Close()
			peer.SetReadDeadline(time.Now().Add(2 * time.Minute))
			port := peer.LocalAddr().(*net.UDPAddr).Port
			if _, err := source.DB.ExecContext(ctx, source.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`), "server", "RESTORE SIMULATOR café 日本語", "127.0.0.1", port, "iw4x", 1); err != nil {
				t.Fatal("cannot register fixture endpoint")
			}
			if err := source.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "server"}}); err != nil {
				t.Fatal("cannot seed fixture grants")
			}
			if err := source.ReplacePublication(ctx, "owner", "server", database.Publication{Published: true, Profiles: true}); err != nil {
				t.Fatal("cannot seed publication")
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			engine, err := rcon.New(ctx, source, cfg, log)
			if err != nil {
				t.Fatal("fixture engine failed")
			}
			secret := security.Token()
			if err := engine.Configure(ctx, "server", "owner", rcon.ConfigureRequest{Transport: "legacy", Secret: secret, AcceptLegacy: true}); err != nil {
				engine.Close()
				t.Fatal("fixture credential save failed")
			}
			engine.Close()
			snapshot := filepath.Join(d.dir, "original.log")
			privateText(t, snapshot, "0:01 J;abc123;0;Fixture café 日本語\n0:02 say;abc123;0;Fixture café 日本語;literal %_! and quotes ' preserved\n")
			if report, err := ingestion.Import(ctx, source, "server", snapshot); err != nil || report.Imported != 2 {
				t.Fatal("fixture source import failed")
			}
			processor := pipeline.New(source, log)
			if _, err := processor.ProcessBatch(ctx); err != nil {
				t.Fatal("fixture event processing failed")
			}
			for _, state := range []string{"queued", "running"} {
				if _, err := source.DB.ExecContext(ctx, source.Bind(`INSERT INTO rcon_commands(id,server_id,actor_id,action,state,detail,requested_at,started_at,finished_at) VALUES (?,?,?,?,?,?,?,?,?)`), state, "server", "owner", "map", state, "fixture", 1, 0, 0); err != nil {
					t.Fatal("cannot seed pending work")
				}
			}
			sourceHTTP := httptest.NewServer(httpapi.New(source, cfg, log))
			defer sourceHTTP.Close()
			oldOwner := login(t, sourceHTTP.URL, "owner", password)
			login(t, sourceHTTP.URL, "viewer", password)
			before := fingerprint(t, ctx, source)
			target := rawConnection(t, ctx, d, "hiveops_restored")
			countQuery := `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()`
			if provider == "postgresql" {
				countQuery = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='public'`
			}
			var count int
			if err := target.DB.QueryRowContext(ctx, countQuery).Scan(&count); err != nil || count != 0 {
				t.Fatal("restore target is not a new empty fixture database")
			}
			dump := d.dumpAndRestore()
			sum := sha256.Sum256(dump)
			dumpHash := hex.EncodeToString(sum[:])
			if !reflect.DeepEqual(before, fingerprint(t, ctx, target)) {
				t.Fatal("native dump/restore changed table contents")
			}
			if _, err := target.ReconcileRestoredCopy(ctx, 9, dumpHash); err == nil {
				t.Fatal("wrong schema accepted for reconciliation")
			}
			if !reflect.DeepEqual(before, fingerprint(t, ctx, target)) {
				t.Fatal("failed reconciliation changed target")
			}
			report, err := target.ReconcileRestoredCopy(ctx, database.CurrentSchemaVersion, dumpHash)
			if err != nil || report.SessionsRevoked != 2 || report.QueuedCancelled != 1 || report.RunningUnknown != 1 {
				t.Fatal("restore safety reconciliation failed")
			}
			afterSafety := fingerprint(t, ctx, target)
			for table, proof := range before {
				if table != "sessions" && table != "rcon_commands" && table != "audit_log" && afterSafety[table] != proof {
					t.Fatal("reconciliation changed source data table", table)
				}
			}
			copyCfg := cfg
			copyCfg.DSN = d.dsn("hiveops_restored")
			restored, err := database.Open(ctx, copyCfg)
			if err != nil {
				t.Fatal("restored application database did not start")
			}
			defer restored.DB.Close()
			restoredEngine, err := rcon.New(ctx, restored, copyCfg, log)
			if err != nil {
				t.Fatal("restored engine failed")
			}
			defer restoredEngine.Close()
			cloneHTTP := httptest.NewServer(httpapi.NewWithWorkers(restored, copyCfg, log, httpapi.Workers{RCON: restoredEngine}))
			defer cloneHTTP.Close()
			request(t, cloneHTTP.URL, "/api/auth/me", "GET", oldOwner, nil, 401)
			owner := login(t, cloneHTTP.URL, "owner", password)
			viewer := login(t, cloneHTTP.URL, "viewer", password)
			request(t, cloneHTTP.URL, "/api/players", "GET", viewer, nil, 200)
			request(t, cloneHTTP.URL, "/api/servers/server/events", "GET", viewer, nil, 200)
			request(t, cloneHTTP.URL, "/api/servers/server", "PUT", viewer, map[string]any{}, 403)
			request(t, cloneHTTP.URL, "/api/public/servers?page=1", "GET", "", nil, 404)
			if !bytes.Contains(request(t, cloneHTTP.URL, "/api/diagnostics", "GET", owner, nil, 200), []byte(`"shadow_mode":true`)) {
				t.Fatal("shadow mode disabled")
			}
			var command struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(request(t, cloneHTTP.URL, "/api/servers/server/rcon/commands", "POST", owner, map[string]any{"action": "status"}, 202), &command); err != nil {
				t.Fatal("status not accepted")
			}
			buffer := make([]byte, 4096)
			n, remote, err := peer.ReadFromUDP(buffer)
			if err != nil || !bytes.Contains(buffer[:n], []byte(secret+" status")) {
				t.Fatal("restored encrypted credential failed against loopback peer")
			}
			peer.WriteToUDP(append([]byte{255, 255, 255, 255}, []byte("print\nRestored provider fixture")...), remote)
			responseReady := false
			for attempt := 0; attempt < 40; attempt++ {
				body := request(t, cloneHTTP.URL, "/api/servers/server/rcon/commands/"+command.ID, "GET", owner, nil, 200)
				if bytes.Contains(body, []byte("Restored provider fixture")) {
					responseReady = true
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if !responseReady {
				t.Fatal("restored status response unavailable")
			}
			request(t, cloneHTTP.URL, "/api/servers/server/rcon/commands", "POST", owner, map[string]any{"action": "map", "map": "mp_rust", "confirm": true}, 409)
			if report, err := ingestion.Import(ctx, restored, "server", snapshot); err != nil || report.Imported != 0 {
				t.Fatal("restored checkpoint duplicated imported records")
			}
			cp, err := restored.Source(ctx, "post-restore", "server")
			if err != nil {
				t.Fatal("cannot create post-restore source")
			}
			next := cp
			next.Position = 1
			if err := restored.AppendEvents(ctx, cp, next, []database.Event{{ID: "post-restore", ServerID: "server", SourceID: cp.SourceID, Position: 0, Kind: "Unparsed", Payload: `{"raw_base64":"eA=="}`, IngestedAt: 3}}); err != nil {
				t.Fatal("restored sequence/auto-increment failed")
			}
			if !reflect.DeepEqual(before, fingerprint(t, ctx, source)) {
				t.Fatal("restore drill changed original database")
			}
			request(t, sourceHTTP.URL, "/api/auth/me", "GET", oldOwner, nil, 200)
			versionQuery := `SELECT VERSION()`
			var version string
			if err := source.DB.QueryRowContext(ctx, versionQuery).Scan(&version); err != nil {
				t.Fatal("cannot record provider version")
			}
			imageID := strings.TrimSpace(string(d.must(nil, "inspect", "--format", "{{.Image}}", d.id)))
			results = append(results, drillResult{Provider: provider, Image: d.image, ImageID: imageID, ServerVersion: version, DumpSHA256: dumpHash, Tables: before, Contract: true, NativeRestore: true, SessionRevocation: true, CommandReconciliation: true, LoginAndScopes: true, CredentialStatus: true, CheckpointResume: true, SourceUnchanged: true, ShadowDefault: true})
			t.Logf("PASS %s %s: native restore, full table fingerprints, login/scopes, separate-key status, checkpoint resume; shadow=true", provider, version)
		})
	}
	if output := os.Getenv("HIVEOPS_EXTERNAL_RESTORE_REPORT"); output != "" && !t.Failed() {
		file, err := security.CreatePrivateFile(output)
		if err != nil {
			t.Fatal("report destination must not exist")
		}
		err = json.NewEncoder(file).Encode(results)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatal("cannot save validation report")
		}
	}
}
