package recoverytest

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

type disposableDB struct {
	t                                                                         *testing.T
	ctx                                                                       context.Context
	provider, image, id, network, token, appPassword, rootPassword, port, dir string
	tlsVolume                                                                 string
}

func (d *disposableDB) docker(input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(d.ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = bytes.NewReader(input)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &bytes.Buffer{}
	err := cmd.Run()
	return output.Bytes(), err // Never forward native tool stderr or SQL.
}
func (d *disposableDB) must(input []byte, args ...string) []byte {
	d.t.Helper()
	out, err := d.docker(input, args...)
	if err != nil {
		d.t.Fatalf("disposable %s operation %s failed (details withheld to protect credentials)", d.provider, args[0])
	}
	return out
}
func (d *disposableDB) owned() bool {
	out, err := d.docker(nil, "inspect", "--format", `{{index .Config.Labels "io.hiveops.restore-drill"}}`, d.id)
	return err == nil && strings.TrimSpace(string(out)) == d.token
}
func (d *disposableDB) inside(input []byte, args ...string) []byte {
	d.t.Helper()
	if !d.owned() {
		d.t.Fatal("refusing command against an unowned container")
	}
	return d.must(input, append([]string{"exec", "-i", d.id}, args...)...)
}
func (d *disposableDB) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	d.ctx = ctx
	if d.id != "" {
		if d.owned() {
			if _, err := d.docker(nil, "rm", "--force", "--volumes", d.id); err != nil {
				d.t.Error("owned database container cleanup failed")
			}
		}
	}
	if d.network != "" {
		out, err := d.docker(nil, "network", "inspect", "--format", `{{index .Labels "io.hiveops.restore-drill"}}`, d.network)
		if err == nil && strings.TrimSpace(string(out)) == d.token {
			if _, err := d.docker(nil, "network", "rm", d.network); err != nil {
				d.t.Error("owned network cleanup failed")
			}
		}
	}
	if d.tlsVolume != "" {
		label, err := d.docker(nil, "volume", "inspect", "--format", `{{index .Labels "io.hiveops.restore-drill"}}`, d.tlsVolume)
		if err == nil && strings.TrimSpace(string(label)) == d.token {
			if _, err := d.docker(nil, "volume", "rm", d.tlsVolume); err != nil {
				d.t.Error("owned TLS volume cleanup failed")
			}
		}
	}
}
func privateText(t *testing.T, path, text string) {
	t.Helper()
	f, err := security.CreatePrivateFile(path)
	if err != nil {
		t.Fatal("cannot create private fixture file")
	}
	_, writeErr := f.WriteString(text)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatal("cannot write private fixture file")
	}
}
func newDisposable(t *testing.T, ctx context.Context, provider string) *disposableDB {
	return newConfiguredDisposable(t, ctx, provider, nil)
}
func newConfiguredDisposable(t *testing.T, ctx context.Context, provider string, certificates *testCertificates) *disposableDB {
	t.Helper()
	images := map[string]string{"postgresql": "postgres:17-alpine", "mysql": "mysql:8.4", "mariadb": "mariadb:11.4"}
	d := &disposableDB{t: t, ctx: ctx, provider: provider, image: images[provider], token: strings.ToLower(security.Token()), appPassword: security.Token(), rootPassword: security.Token(), dir: t.TempDir()}
	t.Cleanup(d.cleanup)
	d.network = "hiveops-restore-" + d.token
	d.must(nil, "network", "create", "--label", "io.hiveops.restore-drill="+d.token, d.network)
	envPath := filepath.Join(d.dir, "database.env")
	port := "3306"
	var env string
	switch provider {
	case "postgresql":
		port = "5432"
		env = "POSTGRES_USER=hiveops_admin\nPOSTGRES_PASSWORD=" + d.rootPassword + "\nPOSTGRES_DB=postgres\n"
	case "mysql":
		env = "MYSQL_ROOT_PASSWORD=" + d.rootPassword + "\nMYSQL_DATABASE=hiveops_source\nMYSQL_USER=hiveops_app\nMYSQL_PASSWORD=" + d.appPassword + "\n"
	case "mariadb":
		env = "MARIADB_ROOT_PASSWORD=" + d.rootPassword + "\nMARIADB_DATABASE=hiveops_source\nMARIADB_USER=hiveops_app\nMARIADB_PASSWORD=" + d.appPassword + "\n"
	}
	privateText(t, envPath, env)
	run := []string{"run", "--detach", "--rm", "--pull=never", "--memory=1g", "--cpus=2", "--pids-limit=256", "--label", "io.hiveops.restore-drill=" + d.token, "--network", d.network, "--network-alias=hiveops-fixture-db", "--network-alias=hiveops-fixture-wrong", "--publish", "127.0.0.1::" + port, "--env-file", envPath}
	var serverOptions []string
	if certificates != nil {
		run, serverOptions = d.prepareTLS(run, certificates)
	}
	run = append(run, d.image)
	out := d.must(nil, append(run, serverOptions...)...)
	d.id = strings.TrimSpace(string(out))
	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(d.id) {
		t.Fatal("invalid new container identity")
	}
	out = d.must(nil, "port", d.id, port+"/tcp")
	host, bound, err := net.SplitHostPort(strings.TrimSpace(string(out)))
	if err != nil || host != "127.0.0.1" {
		t.Fatal("database is not bound exclusively to loopback")
	}
	d.port = bound
	if provider != "postgresql" {
		rootFile := filepath.Join(d.dir, "root.cnf")
		privateText(t, rootFile, "[client]\nuser=root\npassword="+d.rootPassword+"\n")
		appFile := filepath.Join(d.dir, "app.cnf")
		appSettings := "[client]\nuser=hiveops_app\npassword=" + d.appPassword + "\n"
		if certificates != nil {
			appSettings += "ssl-ca=/tls/ca.crt\n"
		}
		privateText(t, appFile, appSettings)
		for _, file := range []struct{ host, target string }{{rootFile, "/tmp/hiveops-root.cnf"}, {appFile, "/tmp/hiveops-app.cnf"}} {
			d.must(nil, "cp", file.host, d.id+":"+file.target)
			d.inside(nil, "chmod", "0600", file.target)
		}
	}
	readyCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		var err error
		if provider == "postgresql" {
			_, err = d.docker([]byte("SELECT 1;"), "exec", "-i", d.id, "pg_isready", "--host=127.0.0.1", "--username=hiveops_admin", "--dbname=postgres")
		} else {
			_, err = d.docker([]byte("SELECT 1;"), "exec", "-i", d.id, d.client(), "--defaults-extra-file=/tmp/hiveops-app.cnf", "--protocol=TCP", "--host=127.0.0.1", "--batch", "hiveops_source")
		}
		if err == nil {
			break
		}
		select {
		case <-readyCtx.Done():
			t.Fatal("disposable database readiness timed out")
		case <-time.After(500 * time.Millisecond):
		}
	}
	if provider == "postgresql" {
		d.inside([]byte("CREATE ROLE hiveops_app LOGIN PASSWORD '"+d.appPassword+"'; CREATE DATABASE hiveops_source OWNER hiveops_app; CREATE DATABASE hiveops_restored OWNER hiveops_app; CREATE DATABASE hiveops_contract OWNER hiveops_app;"), "psql", "--no-psqlrc", "--set=ON_ERROR_STOP=1", "--username=hiveops_admin", "--dbname=postgres")
	} else {
		d.inside([]byte("CREATE DATABASE hiveops_restored CHARACTER SET utf8mb4 COLLATE utf8mb4_bin; CREATE DATABASE hiveops_contract CHARACTER SET utf8mb4 COLLATE utf8mb4_bin; GRANT ALL ON hiveops_restored.* TO 'hiveops_app'@'%'; GRANT ALL ON hiveops_contract.* TO 'hiveops_app'@'%';"), d.client(), "--defaults-extra-file=/tmp/hiveops-root.cnf", "--batch")
	}
	if certificates != nil && provider == "postgresql" {
		d.inside(nil, "sh", "-ec", `printf 'hostnossl all all 0.0.0.0/0 reject\nhostnossl all all ::/0 reject\n' > /tmp/hiveops-hba; cat "$PGDATA/pg_hba.conf" >> /tmp/hiveops-hba; cat /tmp/hiveops-hba > "$PGDATA/pg_hba.conf"`)
		d.inside([]byte("SELECT pg_reload_conf();"), "psql", "--username=hiveops_admin", "--dbname=postgres", "--set=ON_ERROR_STOP=1")
	}
	return d
}
func (d *disposableDB) client() string {
	if d.provider == "mariadb" {
		return "mariadb"
	}
	return "mysql"
}
func (d *disposableDB) dsn(database string) string {
	if d.provider == "postgresql" {
		return fmt.Sprintf("postgres://hiveops_app:%s@127.0.0.1:%s/%s?sslmode=disable", d.appPassword, d.port, database)
	}
	return fmt.Sprintf("hiveops_app:%s@tcp(127.0.0.1:%s)/%s?timeout=5s&readTimeout=10s&writeTimeout=10s", d.appPassword, d.port, database)
}
func (d *disposableDB) dumpAndRestore() []byte {
	d.nativeDump()
	d.nativeRestore()
	return d.readDump()
}
func (d *disposableDB) nativeDump() {
	if d.provider == "postgresql" {
		d.inside(nil, "pg_dump", "--format=custom", "--no-owner", "--no-acl", "--username=hiveops_app", "--dbname=hiveops_source", "--file=/tmp/hiveops.dump")
	} else {
		tool := "mysqldump"
		if d.provider == "mariadb" {
			tool = "mariadb-dump"
		}
		args := []string{tool, "--defaults-extra-file=/tmp/hiveops-app.cnf", "--single-transaction", "--skip-lock-tables", "--routines", "--events", "--triggers", "--hex-blob", "--default-character-set=utf8mb4", "--result-file=/tmp/hiveops.dump", "hiveops_source"}
		if d.provider == "mysql" {
			args = append(args[:2], append([]string{"--no-tablespaces", "--set-gtid-purged=OFF"}, args[2:]...)...)
		}
		d.inside(nil, args...)
	}
}
func (d *disposableDB) nativeRestore() {
	if d.provider == "postgresql" {
		d.inside(nil, "pg_restore", "--exit-on-error", "--no-owner", "--no-acl", "--role=hiveops_app", "--username=hiveops_admin", "--dbname=hiveops_restored", "/tmp/hiveops.dump")
	} else {
		d.inside(nil, "sh", "-c", "exec "+d.client()+" --defaults-extra-file=/tmp/hiveops-app.cnf --binary-mode --default-character-set=utf8mb4 hiveops_restored < /tmp/hiveops.dump")
	}
}
func (d *disposableDB) readDump() []byte {
	// Dumps stay private; no SQL or hash values are emitted to the test transcript.
	path := filepath.Join(d.dir, "database.dump")
	d.must(nil, "cp", d.id+":/tmp/hiveops.dump", path)
	if err := os.Chmod(path, 0600); err != nil {
		d.t.Fatal("cannot protect dump artifact")
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || len(data) > 16<<20 {
		d.t.Fatal("invalid fixture dump size")
	}
	return data
}
