package config

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cleanConfigEnvironment(t *testing.T) {
	t.Helper()
	for _, option := range fileOptions {
		t.Setenv(option.env, "")
	}
	for _, key := range []string{"HIVEOPS_CONFIG_FILE", "HIVEOPS_CREDENTIAL_KEY", "HIVEOPS_DATABASE_DSN"} {
		t.Setenv(key, "")
	}
}

func writeConfigFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestApplicationFilePrecedencePathsAndShadowDefaults(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "app.json")
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{17}, 32))
	writeConfigFixture(t, filepath.Join(dir, "credential.key"), key+"\n")
	writeConfigFixture(t, filepath.Join(dir, "sources.json"), `{"sources":[{"server_id":"fixture","path":"game.log"}]}`)
	body := `{"listen":"127.0.0.1:9090","data_dir":"db","database_provider":"sqlite","public_web":false,"public_chat":false,"secure_cookies":true,"monitoring":false,"credential_key_file":"credential.key","log_sources_file":"sources.json","map_assets_dir":"art","import_batch_pause_ms":0,"rcon_timeout_ms":500,"rcon_min_interval_ms":700,"rcon_workers":2,"rcon_queue_size":3}`
	writeConfigFixture(t, path, body)
	t.Chdir(t.TempDir())
	c, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Shadow || c.PublicWeb || c.PublicChat || c.Monitoring || !c.SecureCookies || c.Listen != "127.0.0.1:9090" || c.DataDir != filepath.Join(dir, "db") || c.MapAssetsDir != filepath.Join(dir, "art") || c.RCONTimeout != 500*time.Millisecond || c.RCONInterval != 700*time.Millisecond || c.RCONWorkers != 2 || c.RCONQueueSize != 3 || c.ImportPause != 0 || len(c.CredentialKey) != 32 || len(c.LogSources) != 1 || c.LogSources[0].Path != filepath.Join(dir, "game.log") {
		t.Fatalf("unexpected effective settings (error=%v)", err)
	}
	if _, err := os.Stat(c.DataDir); !os.IsNotExist(err) {
		t.Fatal("loading config created data directory")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIVEOPS_CONFIG_FILE", path)
	t.Setenv("HIVEOPS_LISTEN", "127.0.0.1:9999")
	t.Setenv("HIVEOPS_PUBLIC_WEB", "true")
	t.Setenv("HIVEOPS_DATA_DIR", "environment-relative")
	t.Setenv("HIVEOPS_LOG_SOURCES_FILE", filepath.Join(dir, "sources.json"))
	t.Setenv("HIVEOPS_CREDENTIAL_KEY", key)
	c, err = Load()
	if err != nil || !c.Shadow || !c.PublicWeb || c.Listen != "127.0.0.1:9999" || c.DataDir != "environment-relative" {
		t.Fatal("environment precedence failed", err)
	}
	if os.Getenv("HIVEOPS_PUBLIC_CHAT") != "" || os.Getenv("HIVEOPS_SHADOW") != "" {
		t.Fatal("loader mutated the process environment")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("loader modified configuration")
	}
	other := filepath.Join(dir, "other.json")
	writeConfigFixture(t, other, `{"shadow":false}`)
	c, err = LoadFile(other)
	if err != nil || c.Shadow {
		t.Fatal("explicit config path did not override environment file", err)
	}
	t.Setenv("HIVEOPS_SHADOW", "true")
	c, err = LoadFile(other)
	if err != nil || !c.Shadow {
		t.Fatal("environment shadow ceiling failed", err)
	}
	t.Setenv("HIVEOPS_CREDENTIAL_KEY_FILE", filepath.Join(dir, "credential.key"))
	if _, err := LoadFile(path); err == nil {
		t.Fatal("conflicting environment keys accepted")
	}
}

func TestApplicationFileRejectsInvalidOrSensitiveInputWithoutEchoingIt(t *testing.T) {
	cleanConfigEnvironment(t)
	path := filepath.Join(t.TempDir(), "app.json")
	for _, body := range []string{`null`, `[]`, ``, `{} {}`, `{"shadow":true,"shadow":false}`, `{"\u0073hadow":true,"shadow":false}`, `{"SHADOW":false}`, `{"secret-password":"sensitive"}`, `{"database_dsn":"sensitive"}`, `{"credential_key":"sensitive"}`, `{"shadow":"sensitive"}`, `{"shadow":null}`, `{"data_dir":{}}`, `{"data_dir":""}`, `{"rcon_workers":1.5}`, `{"rcon_workers":1e1}`, `{"rcon_workers":0}`, `{"rcon_queue_size":129}`, `{"rcon_timeout_ms":249}`, `{"rcon_min_interval_ms":30001}`, `{"import_batch_pause_ms":1001}`, `{"database_provider":"sensitive"}`, `{"listen":"sensitive"}`, `{"listen":123}`, `{"shadow":true,}`, strings.Repeat(" ", 65537)} {
		writeConfigFixture(t, path, body)
		_, err := LoadFile(path)
		if err == nil {
			t.Fatal("invalid application file accepted")
		}
		if strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), "secret-password") {
			t.Fatal("configuration error reflected private input")
		}
	}
	writeConfigFixture(t, path, "{}"+strings.Repeat(" ", 65534))
	if _, err := LoadFile(path); err != nil {
		t.Fatal("configuration at the size bound rejected", err)
	}
	if _, err := LoadFile(filepath.Dir(path)); err == nil {
		t.Fatal("directory accepted")
	}
	if _, err := LoadFile(path + "-missing"); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestApplicationFileDatabaseSecretReferences(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "app.json")
	dsn := "user:sensitive-password@tcp(localhost:3306)/fixture"
	writeConfigFixture(t, filepath.Join(dir, "dsn.txt"), dsn+"\r\n")
	for _, provider := range []string{"mysql", "mariadb", "postgresql"} {
		writeConfigFixture(t, path, `{"database_provider":"`+provider+`","database_dsn_file":"dsn.txt"}`)
		c, err := LoadFile(path)
		if err != nil || c.Provider != provider || c.DSN != dsn || !c.Shadow {
			t.Fatal("DSN reference resolution failed", err)
		}
	}
	t.Setenv("HIVEOPS_DATABASE_DSN", "environment-DSN")
	writeConfigFixture(t, path, `{"database_provider":"postgresql","database_dsn_file":"nonexistent"}`)
	c, err := LoadFile(path)
	if err != nil || c.DSN != "environment-DSN" {
		t.Fatal("environment DSN did not override file reference", err)
	}
	t.Setenv("HIVEOPS_DATABASE_DSN_FILE", filepath.Join(dir, "dsn.txt"))
	if _, err := LoadFile(path); err == nil {
		t.Fatal("conflicting environment DSNs accepted")
	}
	t.Setenv("HIVEOPS_DATABASE_DSN", "")
	c, err = LoadFile(path)
	if err != nil || c.DSN != dsn {
		t.Fatal("environment DSN file did not override JSON", err)
	}
}
