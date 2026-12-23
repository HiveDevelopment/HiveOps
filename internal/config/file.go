package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type fileOption struct {
	env, kind string
	path      bool
}

// Application JSON contains settings and secret-file references only.
var fileOptions = map[string]fileOption{
	"listen":                {"HIVEOPS_LISTEN", "string", false},
	"database_provider":     {"HIVEOPS_DATABASE_PROVIDER", "string", false},
	"database_dsn_file":     {"HIVEOPS_DATABASE_DSN_FILE", "string", true},
	"data_dir":              {"HIVEOPS_DATA_DIR", "string", true},
	"secure_cookies":        {"HIVEOPS_SECURE_COOKIES", "bool", false},
	"shadow":                {"HIVEOPS_SHADOW", "bool", false},
	"public_web":            {"HIVEOPS_PUBLIC_WEB", "bool", false},
	"public_chat":           {"HIVEOPS_PUBLIC_CHAT", "bool", false},
	"monitoring":            {"HIVEOPS_MONITORING", "bool", false},
	"map_assets_dir":        {"HIVEOPS_MAP_ASSETS_DIR", "string", true},
	"country_database_file": {"HIVEOPS_COUNTRY_DATABASE_FILE", "string", true},
	"vpn_ranges_file":       {"HIVEOPS_VPN_RANGES_FILE", "string", true},
	"log_sources_file":      {"HIVEOPS_LOG_SOURCES_FILE", "string", true},
	"credential_key_file":   {"HIVEOPS_CREDENTIAL_KEY_FILE", "string", true},
	"import_batch_pause_ms": {"HIVEOPS_IMPORT_BATCH_PAUSE_MS", "int", false},
	"rcon_timeout_ms":       {"HIVEOPS_RCON_TIMEOUT_MS", "int", false},
	"rcon_min_interval_ms":  {"HIVEOPS_RCON_MIN_INTERVAL_MS", "int", false},
	"rcon_workers":          {"HIVEOPS_RCON_WORKERS", "int", false},
	"rcon_queue_size":       {"HIVEOPS_RCON_QUEUE_SIZE", "int", false},
	"tls_certificate_file":  {"HIVEOPS_TLS_CERTIFICATE_FILE", "string", true},
	"tls_key_file":          {"HIVEOPS_TLS_KEY_FILE", "string", true},
	"web_allowlist":         {"HIVEOPS_WEB_ALLOWLIST", "list", false},
	"trusted_proxies":       {"HIVEOPS_TRUSTED_PROXIES", "list", false},
}

func readApplicationFile(path string) (map[string]string, error) {
	infoBefore, statErr := os.Stat(path)
	if statErr != nil || !infoBefore.Mode().IsRegular() {
		return nil, errors.New("application configuration must be a readable regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open application configuration file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("application configuration must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return nil, errors.New("application configuration exceeds 64 KiB or cannot be read")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("application configuration must contain one JSON object")
	}
	values := make(map[string]string)
	seen := make(map[string]bool)
	base, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("invalid application configuration directory")
	}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, errors.New("invalid application configuration")
		}
		key, ok := token.(string)
		option, known := fileOptions[key]
		if !ok || !known || seen[key] {
			return nil, errors.New("unknown or duplicate application configuration option")
		}
		seen[key] = true
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, errors.New("invalid application configuration value")
		}
		var value string
		switch option.kind {
		case "string":
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, errors.New("application configuration option requires a string")
			}
		case "bool":
			var v bool
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, errors.New("application configuration option requires a Boolean")
			}
			value = strconv.FormatBool(v)
		case "int":
			var v int
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, errors.New("application configuration option requires an integer")
			}
			value = strconv.Itoa(v)
		case "list":
			var v []string
			if err := json.Unmarshal(raw, &v); err != nil || slices.ContainsFunc(v, func(s string) bool { return strings.Contains(s, ",") }) {
				return nil, errors.New("application configuration option requires a list of texts")
			}
			value = strings.Join(v, ",")
		}
		if option.path && value != "" && !filepath.IsAbs(value) {
			value = filepath.Join(base, value)
		}
		values[option.env] = value
	}
	if _, err := d.Token(); err != nil {
		return nil, errors.New("invalid application configuration")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("application configuration must contain one JSON object")
	}
	return values, nil
}
