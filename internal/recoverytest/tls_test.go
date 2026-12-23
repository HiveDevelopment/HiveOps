package recoverytest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

type testCertificates struct{ ca, certificate, key []byte }

// Ordinary ephemeral PKI fixtures, generated with the standard library. No
// production CA, certificate, private key or trust store is read or modified.
func certificates(t *testing.T) *testCertificates {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal("cannot generate fixture CA")
	}
	serial := func() *big.Int {
		value, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			t.Fatal("cannot generate fixture serial")
		}
		return value.Add(value, big.NewInt(1))
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "HiveOps disposable CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal("cannot create fixture CA")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal("cannot generate fixture server key")
	}
	server := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "HiveOps disposable database"}, DNSNames: []string{"hiveops-fixture-db"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(12 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	serverDER, err := x509.CreateCertificate(rand.Reader, server, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal("cannot create fixture server certificate")
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal("cannot encode fixture server key")
	}
	return &testCertificates{ca: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER}), key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})}
}

func containerTestImage() string {
	if value := os.Getenv("HIVEOPS_CONTAINER_TEST_IMAGE"); value != "" {
		return value
	}
	return "hiveops-validation:local"
}

func (d *disposableDB) prepareTLS(run []string, certificates *testCertificates) ([]string, []string) {
	d.t.Helper()
	d.tlsVolume = "hiveops-database-tls-" + d.token
	d.must(nil, "volume", "create", "--label", "io.hiveops.restore-drill="+d.token, d.tlsVolume)
	user := "mysql"
	if d.provider == "postgresql" {
		user = "postgres"
	}
	uid := strings.TrimSpace(string(d.must(nil, "run", "--rm", "--network=none", "--entrypoint=id", d.image, "-u", user)))
	gid := strings.TrimSpace(string(d.must(nil, "run", "--rm", "--network=none", "--entrypoint=id", d.image, "-g", user)))
	if !regexp.MustCompile(`^[0-9]+$`).MatchString(uid) || !regexp.MustCompile(`^[0-9]+$`).MatchString(gid) {
		d.t.Fatal("invalid database image account identity")
	}
	for _, file := range []struct {
		name string
		data []byte
	}{{"ca.crt", certificates.ca}, {"server.crt", certificates.certificate}, {"server.key", certificates.key}} {
		d.must(file.data, "run", "--rm", "--interactive", "--network=none", "--user=0", "--entrypoint=sh", "--mount", "type=volume,source="+d.tlsVolume+",target=/tls", containerTestImage(), "-ec", "umask 077; cat > /tls/"+file.name+"; chown "+uid+":"+gid+" /tls/"+file.name+"; chmod 0644 /tls/*.crt")
	}
	run = append(run, "--mount", "type=volume,source="+d.tlsVolume+",target=/tls,readonly")
	if d.provider == "postgresql" {
		return run, []string{"postgres", "-c", "ssl=on", "-c", "ssl_cert_file=/tls/server.crt", "-c", "ssl_key_file=/tls/server.key", "-c", "ssl_ca_file=/tls/ca.crt"}
	}
	return run, []string{"--ssl-ca=/tls/ca.crt", "--ssl-cert=/tls/server.crt", "--ssl-key=/tls/server.key", "--require-secure-transport=ON"}
}

func TestContainerDatabaseTLS(t *testing.T) {
	selection := os.Getenv("HIVEOPS_CONTAINER_TLS_TEST")
	if selection == "" {
		t.Skip("opt-in owned database TLS/application-image drill")
	}
	if selection != "all" && selection != "postgresql" && selection != "mysql" && selection != "mariadb" {
		t.Fatal("select all/postgresql/mysql/mariadb")
	}
	for _, provider := range []string{"postgresql", "mysql", "mariadb"} {
		if selection != "all" && provider != selection {
			continue
		}
		t.Run(provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()
			cert := certificates(t)
			d := newConfiguredDisposable(t, ctx, provider, cert)
			volume := "hiveops-tls-client-" + d.token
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
				label, err := d.docker(nil, "volume", "inspect", "--format", `{{index .Labels "io.hiveops.restore-drill"}}`, volume)
				if err == nil && strings.TrimSpace(string(label)) == d.token {
					d.must(nil, "volume", "rm", volume)
				}
			})
			d.must(nil, "volume", "create", "--label", "io.hiveops.restore-drill="+d.token, volume)
			image := containerTestImage()
			uid := strings.TrimSpace(string(d.must(nil, "run", "--rm", "--network=none", "--entrypoint=id", image, "-u")))
			gid := strings.TrimSpace(string(d.must(nil, "run", "--rm", "--network=none", "--entrypoint=id", image, "-g")))
			if !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(uid) || !regexp.MustCompile(`^[0-9]+$`).MatchString(gid) {
				t.Fatal("invalid non-root application identity")
			}
			write := func(name string, value []byte) {
				d.must(value, "run", "--rm", "--interactive", "--network=none", "--user=0", "--entrypoint=sh", "--mount", "type=volume,source="+volume+",target=/private", image, "-ec", "umask 077; cat > /private/"+name+"; chown "+uid+":"+gid+" /private/"+name+"; mkdir -p /private/empty")
			}
			write("ca.crt", cert.ca)
			write("wrong-ca.crt", certificates(t).ca)
			settings, _ := json.Marshal(map[string]any{"database_provider": provider, "database_dsn_file": "database.dsn", "monitoring": false, "public_web": false})
			write("hiveops.json", settings)
			port := "3306"
			if provider == "postgresql" {
				port = "5432"
			}
			plain := strings.Replace(d.dsn("hiveops_source"), "127.0.0.1:"+d.port, "hiveops-fixture-db:"+port, 1)
			valid := plain + "&tls=true"
			if provider == "postgresql" {
				valid = strings.Replace(plain, "sslmode=disable", "sslmode=verify-full&sslrootcert=/private/ca.crt", 1)
			}
			common := []string{"--pull=never", "--label", "io.hiveops.restore-drill=" + d.token, "--network", d.network, "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--memory=256m", "--pids-limit=64", "--mount", "type=volume,source=" + volume + ",target=/private,readonly", "--env=HIVEOPS_CONFIG_FILE=/private/hiveops.json", "--env=SSL_CERT_DIR=/private/empty"}
			password := security.Token()
			assertEmpty := func() {
				t.Helper()
				var count []byte
				if provider == "postgresql" {
					count = d.inside([]byte("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='public';"), "psql", "--username=hiveops_admin", "--dbname=hiveops_source", "--tuples-only", "--no-align")
				} else {
					count = d.inside([]byte("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='hiveops_source';"), d.client(), "--defaults-extra-file=/tmp/hiveops-root.cnf", "--batch", "--skip-column-names")
				}
				if strings.TrimSpace(string(count)) != "0" {
					t.Fatal("refused TLS connection changed the fixture database")
				}
			}
			assertEmpty()
			setup := func(dsn, trust string, success bool) {
				t.Helper()
				write("database.dsn", []byte(dsn+"\n"))
				args := append([]string{"run", "--rm", "--interactive", "--env=SSL_CERT_FILE=" + trust}, common...)
				args = append(args, image, "--setup-admin", "--username", "tls-owner")
				output, err := d.privateCombined([]byte(password+"\n"), args...)
				if (err == nil) != success || bytes.Contains(output, []byte(password)) || bytes.Contains(output, []byte(d.appPassword)) {
					t.Fatal("TLS setup result unexpected or credential exposed")
				}
				if !success {
					assertEmpty()
				}
			}
			badCA := valid
			if provider == "postgresql" {
				badCA = strings.Replace(valid, "/private/ca.crt", "/private/wrong-ca.crt", 1)
			}
			setup(badCA, "/private/wrong-ca.crt", false)
			setup(strings.Replace(valid, "hiveops-fixture-db", "hiveops-fixture-wrong", 1), "/private/ca.crt", false)
			missingCA := strings.Replace(valid, "/private/ca.crt", "/private/missing-ca.crt", 1)
			setup(missingCA, "/private/missing-ca.crt", false)
			setup(plain, "/private/ca.crt", false)
			setup(valid, "/private/ca.crt", true)
			start := append([]string{"run", "--detach", "--publish=127.0.0.1::8080", "--health-interval=1s", "--health-start-period=1s", "--env=SSL_CERT_FILE=/private/ca.crt"}, common...)
			app = strings.TrimSpace(string(d.must(nil, append(start, image)...)))
			if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(app) {
				t.Fatal("invalid owned app identity")
			}
			endpoint := func() string {
				for attempts := 0; attempts < 60; attempts++ {
					state := strings.TrimSpace(string(d.must(nil, "inspect", "--format", "{{.State.Health.Status}}", app)))
					if state == "healthy" {
						binding := strings.TrimSpace(string(d.must(nil, "port", app, "8080/tcp")))
						host, _, err := net.SplitHostPort(binding)
						if err != nil || host != "127.0.0.1" {
							t.Fatal("TLS app port is not loopback only")
						}
						return "http://" + binding
					}
					select {
					case <-ctx.Done():
						t.Fatal("TLS readiness cancelled")
					case <-time.After(time.Second):
					}
				}
				t.Fatal("TLS app readiness timed out")
				return ""
			}
			base := endpoint()
			cookie := login(t, base, "tls-owner", password)
			request(t, base, "/api/servers", "POST", cookie, map[string]any{"name": "TLS fixture", "address": "127.0.0.1", "port": 9, "game": "iw4x"}, 201)
			if !bytes.Contains(request(t, base, "/api/diagnostics", "GET", cookie, nil, 200), []byte(`"shadow_mode":true`)) {
				t.Fatal("TLS startup changed default shadow mode")
			}
			d.must(nil, "stop", "--time=10", app)
			if strings.TrimSpace(string(d.must(nil, "inspect", "--format", "{{.State.ExitCode}}", app))) != "0" {
				t.Fatal("TLS app shutdown failed")
			}
			d.must(nil, "start", app)
			base = endpoint()
			request(t, base, "/api/auth/me", "GET", cookie, nil, 200)
			var servers []json.RawMessage
			if err := json.Unmarshal(request(t, base, "/api/servers", "GET", cookie, nil, 200), &servers); err != nil || len(servers) != 1 {
				t.Fatal("TLS database restart lost server history")
			}
			logs, err := d.privateCombined(nil, "logs", app)
			if err != nil || bytes.Contains(logs, []byte(password)) || bytes.Contains(logs, []byte(d.appPassword)) {
				t.Fatal("TLS app logs unavailable or exposed credentials")
			}
			var version []byte
			if provider == "postgresql" {
				version = d.inside([]byte("SELECT VERSION();"), "psql", "--username=hiveops_admin", "--dbname=postgres", "--tuples-only", "--no-align")
			} else {
				version = d.inside([]byte("SELECT VERSION();"), d.client(), "--defaults-extra-file=/tmp/hiveops-root.cnf", "--batch", "--skip-column-names")
			}
			t.Logf("PASS %s %s: verified TLS CA/hostname, rejected unknown/missing CA/wrong hostname/plaintext, persisted login/server after restart, shadow=true", provider, strings.TrimSpace(string(version)))
		})
	}
}
