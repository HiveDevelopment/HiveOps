package config

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsFileEditsAreSafe(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "app.json")
	original := `{"listen":"127.0.0.1:9191","data_dir":"db","public_web":true,"rcon_workers":2}`
	writeConfigFixture(t, path, original)
	yes := func(Config) error { return nil }
	unchanged := func(what string) {
		t.Helper()
		if data, err := os.ReadFile(path); err != nil || string(data) != original {
			t.Fatal(what, string(data), err)
		}
		if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
			t.Fatal("left files behind", files)
		}
	}
	for name, value := range map[string]string{"listen": `"0.0.0.0:80"`, "shadow": "false", "database_dsn_file": `"x"`, "rcon_workers": "99", "public_web": `"yes"`, "web_allowlist": `["nonsense"]`, "trusted_proxies": `"10.0.0.0/8"`, "monitoring": `true,"shadow":false`} {
		if err := SaveOptions(path, map[string]json.RawMessage{name: json.RawMessage(value)}, yes); !errors.Is(err, ErrEdit) {
			t.Fatal(name, err)
		}
		unchanged(name)
	}
	refused := errors.New("refused")
	if err := SaveOptions(path, map[string]json.RawMessage{"public_web": json.RawMessage("false")}, func(Config) error { return refused }); err != refused {
		t.Fatal(err)
	}
	unchanged("refused")
	changes := map[string]json.RawMessage{"public_web": json.RawMessage("false"), "rcon_workers": json.RawMessage("null"), "web_allowlist": json.RawMessage(`["10.0.0.7/8", "2001:db8::1"]`)}
	if err := SaveOptions(path, changes, yes); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFile(path)
	if err != nil || c.PublicWeb || c.RCONWorkers != 4 || c.Listen != "127.0.0.1:9191" || c.DataDir != filepath.Join(dir, "db") || len(c.WebAllowlist) != 2 || c.WebAllowlist[0] != netip.MustParsePrefix("10.0.0.0/8") || !c.Shadow || c.File != path {
		t.Fatal(c, err)
	}
	if data, err := os.ReadFile(path + ".previous"); err != nil || string(data) != original {
		t.Fatal(string(data), err)
	}
	t.Setenv("HIVEOPS_PUBLIC_WEB", "true")
	if err = SaveOptions(path, changes, yes); !errors.Is(err, ErrEdit) {
		t.Fatal("changed an overridden option", err)
	}
	options, err := ReadOptions(path)
	if err != nil || len(options) != len(Editable) || options[0].Fixed != "HIVEOPS_PUBLIC_WEB" || string(options[0].Value) != "false" {
		t.Fatal(options, err)
	}
}

func TestHTTPSNeedsAMatchingPair(t *testing.T) {
	cleanConfigEnvironment(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "app.json")
	for _, body := range []string{`{"tls_certificate_file":"a.pem"}`, `{"tls_certificate_file":"a.pem","tls_key_file":"b.pem"}`} {
		writeConfigFixture(t, path, body)
		if _, err := LoadFile(path); err == nil {
			t.Fatal("accepted", body)
		}
	}
}
