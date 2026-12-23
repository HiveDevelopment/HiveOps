package recoverytest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

// Capture both streams only in memory; callers must never print native output.
func (d *disposableDB) privateCombined(input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(d.ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = bytes.NewReader(input)
	return cmd.CombinedOutput()
}

// No supplied database DSNs are accepted. Each subtest owns its database,
// network, data/secret volumes and app container, independently of installations.
func TestContainerDatabaseFiles(t *testing.T) {
	selection := os.Getenv("HIVEOPS_CONTAINER_DATABASE_TEST")
	if selection == "" {
		t.Skip("opt-in application-image database/secret-file drill")
	}
	if selection != "all" && selection != "postgresql" && selection != "mysql" && selection != "mariadb" {
		t.Fatal("select all/postgresql/mysql/mariadb")
	}
	image := os.Getenv("HIVEOPS_CONTAINER_TEST_IMAGE")
	if image == "" {
		image = "hiveops-validation:local"
	}
	for _, provider := range []string{"postgresql", "mysql", "mariadb"} {
		if selection != "all" && selection != provider {
			continue
		}
		t.Run(provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()
			d := newDisposable(t, ctx, provider)
			dataVolume, secretVolume := "hiveops-app-data-"+d.token, "hiveops-app-secret-"+d.token
			app := ""
			t.Cleanup(func() {
				cleanup, stop := context.WithTimeout(context.Background(), 45*time.Second)
				defer stop()
				d.ctx = cleanup
				if app != "" {
					label, err := d.docker(nil, "inspect", "--format", `{{index .Config.Labels "io.hiveops.restore-drill"}}`, app)
					if err == nil && strings.TrimSpace(string(label)) == d.token {
						d.must(nil, "rm", "--force", "--volumes", app)
					}
				}
				for _, volume := range []string{dataVolume, secretVolume} {
					label, err := d.docker(nil, "volume", "inspect", "--format", `{{index .Labels "io.hiveops.restore-drill"}}`, volume)
					if err == nil && strings.TrimSpace(string(label)) == d.token {
						d.must(nil, "volume", "rm", volume)
					}
				}
			})
			for _, volume := range []string{dataVolume, secretVolume} {
				d.must(nil, "volume", "create", "--label", "io.hiveops.restore-drill="+d.token, volume)
			}
			uid := strings.TrimSpace(string(d.must(nil, "run", "--rm", "--network=none", "--entrypoint=id", image, "-u")))
			gid := strings.TrimSpace(string(d.must(nil, "run", "--rm", "--network=none", "--entrypoint=id", image, "-g")))
			if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(uid) || !regexp.MustCompile(`^[0-9]+$`).MatchString(gid) {
				t.Fatal("application image must use a non-root numeric identity")
			}
			// The root provisioner only sees this disposable secret volume. Secrets
			// arrive through stdin, never through argv, image layers or environment.
			provision := func(input []byte, script string) {
				d.must(input, "run", "--interactive", "--rm", "--network=none", "--user=0", "--entrypoint=sh", "--mount", "type=volume,source="+secretVolume+",target=/private", image, "-ec", script)
			}
			port := "3306"
			if provider == "postgresql" {
				port = "5432"
			}
			dsn := strings.Replace(d.dsn("hiveops_source"), "127.0.0.1:"+d.port, "hiveops-fixture-db:"+port, 1)
			provision([]byte(dsn+"\n"), "umask 077; cat > /private/database.dsn; hiveops --generate-credential-key /private/key; chown "+uid+":"+gid+" /private/database.dsn /private/key")
			settings, _ := json.Marshal(map[string]any{"database_provider": provider, "database_dsn_file": "database.dsn", "credential_key_file": "key", "monitoring": false, "public_web": false})
			provision(settings, "umask 077; cat > /private/hiveops.json; chown "+uid+":"+gid+" /private/hiveops.json")
			provision([]byte("0:01 J;abc123;0;Container Database Fixture\n0:02 say;abc123;0;Container Database Fixture;persist external history\n"), "umask 077; cat > /private/games.log; chown "+uid+":"+gid+" /private/games.log")
			common := []string{"--pull=never", "--label", "io.hiveops.restore-drill=" + d.token, "--network", d.network, "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--memory=256m", "--pids-limit=64", "--mount", "type=volume,source=" + dataVolume + ",target=/data", "--mount", "type=volume,source=" + secretVolume + ",target=/private,readonly", "--env", "HIVEOPS_CONFIG_FILE=/private/hiveops.json"}
			oneoff := func(input []byte, args ...string) ([]byte, error) {
				command := append([]string{"run", "--rm", "--interactive"}, common...)
				command = append(command, image)
				return d.privateCombined(input, append(command, args...)...)
			}
			check := func(wantOK bool) {
				output, err := oneoff(nil, "--check-config")
				if (err == nil) != wantOK || bytes.Contains(output, []byte(d.appPassword)) {
					t.Fatal("secret-file validation failed or exposed credentials")
				}
			}
			check(true)
			provision(nil, "chmod 0644 /private/database.dsn")
			check(false)
			provision(nil, "chmod 0600 /private/database.dsn; chmod 0644 /private/key")
			check(false)
			provision(nil, "chmod 0600 /private/key; mv /private/key /private/key.saved")
			check(false)
			provision(nil, "mv /private/key.saved /private/key; chmod 000 /private/database.dsn")
			check(false)
			provision(nil, "chmod 0600 /private/database.dsn")
			check(true)
			password := security.Token()
			if _, err := oneoff([]byte(password+"\n"), "--setup-admin", "--username", "container-owner"); err != nil {
				t.Fatal("container owner setup against external provider failed")
			}
			start := append([]string{"run", "--detach", "--publish=127.0.0.1::8080", "--health-interval=1s", "--health-start-period=1s"}, common...)
			app = strings.TrimSpace(string(d.must(nil, append(start, image)...)))
			if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(app) {
				t.Fatal("invalid app container identity")
			}
			endpoint := func() string {
				for attempts := 0; attempts < 60; attempts++ {
					state := strings.TrimSpace(string(d.must(nil, "inspect", "--format", "{{.State.Health.Status}}", app)))
					if state == "healthy" {
						binding := strings.TrimSpace(string(d.must(nil, "port", app, "8080/tcp")))
						host, _, err := net.SplitHostPort(binding)
						if err != nil || host != "127.0.0.1" {
							t.Fatal("app binding must be loopback only")
						}
						return "http://" + binding
					}
					select {
					case <-ctx.Done():
						t.Fatal("app readiness cancelled")
					case <-time.After(time.Second):
					}
				}
				t.Fatal("app readiness timed out")
				return ""
			}
			base := endpoint()
			d.must(nil, "exec", app, "sh", "-c", "if printf x >> /private/database.dsn 2>/dev/null; then exit 1; fi")
			cookie := login(t, base, "container-owner", password)
			if !bytes.Contains(request(t, base, "/api/diagnostics", "GET", cookie, nil, 200), []byte(`"shadow_mode":true`)) {
				t.Fatal("container default shadow mode disabled")
			}
			var server struct{ ID string }
			json.Unmarshal(request(t, base, "/api/servers", "POST", cookie, map[string]any{"name": "Container External Fixture", "address": "127.0.0.1", "port": 9, "game": "iw4x"}, 201), &server)
			if server.ID == "" {
				t.Fatal("server registration failed")
			}
			rconPath := "/api/servers/" + server.ID + "/rcon"
			secret := security.Token()
			request(t, base, rconPath, "PUT", cookie, map[string]any{"transport": "legacy", "secret": secret, "accept_legacy": true}, 200)
			d.must(nil, "exec", app, "hiveops", "--import-log", "/private/games.log", "--server-id", server.ID)
			verify := func() {
				var events []json.RawMessage
				if err := json.Unmarshal(request(t, base, "/api/servers/"+server.ID+"/events", "GET", cookie, nil, 200), &events); err != nil || len(events) != 2 {
					t.Fatal("container external history not preserved")
				}
				metadata := request(t, base, rconPath, "GET", cookie, nil, 200)
				if !bytes.Contains(metadata, []byte(`"key_available":true`)) || !bytes.Contains(metadata, []byte(`"configured":true`)) || bytes.Contains(metadata, []byte(secret)) {
					t.Fatal("mounted credential key/settings unavailable or secret exposed")
				}
				request(t, base, rconPath+"/commands", "POST", cookie, map[string]any{"action": "map", "map": "mp_rust", "confirm": true}, 409)
			}
			verify()
			d.must(nil, "stop", "--time=10", app)
			if strings.TrimSpace(string(d.must(nil, "inspect", "--format", "{{.State.ExitCode}}", app))) != "0" {
				t.Fatal("external-provider app shutdown failed")
			}
			d.must(nil, "start", app)
			base = endpoint()
			verify()
			d.must(nil, "exec", app, "hiveops", "--import-log", "/private/games.log", "--server-id", server.ID)
			verify()
			store := rawConnection(t, ctx, d, "hiveops_source")
			var version string
			if err := store.DB.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
				t.Fatal("cannot record external provider version")
			}
			logs, logErr := d.privateCombined(nil, "logs", app)
			if logErr != nil {
				t.Fatal("cannot inspect owned application logs")
			}
			if bytes.Contains(logs, []byte(d.appPassword)) || bytes.Contains(logs, []byte(password)) || bytes.Contains(logs, []byte(secret)) {
				t.Fatal("application logs exposed fixture secrets")
			}
			imageID := strings.TrimSpace(string(d.must(nil, "inspect", "--format", "{{.Image}}", app)))
			t.Log(fmt.Sprintf("PASS %s %s image=%s: private read-only DSN/key files, unsafe/missing/unreadable file rejection, login/history/restart/checkpoints, shadow=true", provider, version, imageID))
		})
	}
}
