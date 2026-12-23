package config

import (
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// Version is shown to staff, and to players through the {{VERSION}} token.
const Version = "0.3.0-dev"

type Config struct {
	Listen        string
	Provider      string
	DSN           string
	DataDir       string
	SecureCookies bool
	Shadow        bool
	PublicWeb     bool
	PublicChat    bool
	MapAssetsDir  string
	CountryFile   string
	VPNFile       string
	Monitoring    bool
	SessionTTL    time.Duration
	LogSources    []LogSource
	ImportPause   time.Duration
	CredentialKey []byte
	RCONTimeout   time.Duration
	RCONInterval  time.Duration
	RCONWorkers   int
	RCONQueueSize int

	File           string // the application file in use, if any
	TLSCert        string
	TLSKey         string
	WebAllowlist   []netip.Prefix // empty lets every address in
	TrustedProxies []netip.Prefix // whose X-Forwarded-For is believed
}

// ParseNetworks reads addresses and ranges separated by commas.
func ParseNetworks(text string) ([]netip.Prefix, error) {
	result := []netip.Prefix{}
	for _, part := range strings.Split(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		network, err := netip.ParsePrefix(part)
		if address, e := netip.ParseAddr(part); e == nil {
			address = address.Unmap()
			network, err = netip.PrefixFrom(address, address.BitLen()), nil
		}
		if err != nil || network.Addr().Zone() != "" || network.Addr().Is4In6() {
			return nil, fmt.Errorf("must list addresses or ranges such as 203.0.113.7 or 10.0.0.0/8")
		}
		result = append(result, network.Masked())
	}
	if len(result) > 200 {
		return nil, fmt.Errorf("can hold at most 200 entries")
	}
	return result, nil
}

func Load() (Config, error) { return LoadFile("") }

// DefaultFile is read from the working directory when no other file is named.
const DefaultFile = "hiveops.json"

// An explicit path wins over HIVEOPS_CONFIG_FILE, and that over DefaultFile. Nonempty environment values
// override the file without changing the process environment.
func LoadFile(path string) (Config, error) {
	if path == "" {
		path = os.Getenv("HIVEOPS_CONFIG_FILE")
	}
	if path == "" {
		// Anything there but unreadable is an error, not a silent start without it.
		if _, err := os.Lstat(DefaultFile); !errors.Is(err, os.ErrNotExist) {
			path = DefaultFile
		}
	}
	values := map[string]string{}
	if path != "" {
		var err error
		values, err = readApplicationFile(path)
		if err != nil {
			return Config{}, err
		}
	}
	setting := func(key, fallback string) string {
		if value := os.Getenv(key); value != "" {
			return value
		}
		if value, ok := values[key]; ok {
			return value
		}
		return fallback
	}

	c := Config{File: path, Listen: setting("HIVEOPS_LISTEN", "127.0.0.1:8080"), Provider: strings.ToLower(setting("HIVEOPS_DATABASE_PROVIDER", "sqlite")), DataDir: setting("HIVEOPS_DATA_DIR", "data"), SessionTTL: 12 * time.Hour}
	var err error
	c.SecureCookies, err = strconv.ParseBool(setting("HIVEOPS_SECURE_COOKIES", "false"))
	if err != nil {
		return c, fmt.Errorf("HIVEOPS_SECURE_COOKIES must be a boolean")
	}
	c.Shadow, err = strconv.ParseBool(setting("HIVEOPS_SHADOW", "true"))
	if err != nil {
		return c, fmt.Errorf("HIVEOPS_SHADOW must be a boolean")
	}
	c.PublicWeb, err = strconv.ParseBool(setting("HIVEOPS_PUBLIC_WEB", "true"))
	if err != nil {
		return c, fmt.Errorf("HIVEOPS_PUBLIC_WEB must be a boolean")
	}
	c.PublicChat, err = strconv.ParseBool(setting("HIVEOPS_PUBLIC_CHAT", "true"))
	if err != nil {
		return c, fmt.Errorf("HIVEOPS_PUBLIC_CHAT must be a boolean")
	}
	if c.WebAllowlist, err = ParseNetworks(setting("HIVEOPS_WEB_ALLOWLIST", "")); err != nil {
		return c, fmt.Errorf("HIVEOPS_WEB_ALLOWLIST %w", err)
	}
	if c.TrustedProxies, err = ParseNetworks(setting("HIVEOPS_TRUSTED_PROXIES", "")); err != nil {
		return c, fmt.Errorf("HIVEOPS_TRUSTED_PROXIES %w", err)
	}
	c.TLSCert, c.TLSKey = setting("HIVEOPS_TLS_CERTIFICATE_FILE", ""), setting("HIVEOPS_TLS_KEY_FILE", "")
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return c, fmt.Errorf("HTTPS needs both a certificate file and a key file")
	}
	if c.TLSCert != "" {
		if _, err = tls.LoadX509KeyPair(c.TLSCert, c.TLSKey); err != nil {
			return c, fmt.Errorf("the HTTPS certificate and key cannot be used together; both must be readable PEM files")
		}
		// Browsers send these cookies only over HTTPS, which is now the only way in.
		c.SecureCookies = true
	}
	c.MapAssetsDir = setting("HIVEOPS_MAP_ASSETS_DIR", "")
	c.CountryFile = setting("HIVEOPS_COUNTRY_DATABASE_FILE", "")
	c.VPNFile = setting("HIVEOPS_VPN_RANGES_FILE", "")
	c.Monitoring, err = strconv.ParseBool(setting("HIVEOPS_MONITORING", "true"))
	if err != nil {
		return c, fmt.Errorf("HIVEOPS_MONITORING must be a boolean")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return c, fmt.Errorf("HIVEOPS_LISTEN must be host:port")
	}
	switch c.Provider {
	case "sqlite", "postgresql", "mysql", "mariadb":
	default:
		return c, fmt.Errorf("HIVEOPS_DATABASE_PROVIDER is unsupported")
	}
	if c.DataDir == "" {
		return c, fmt.Errorf("HIVEOPS_DATA_DIR must not be empty")
	}
	c.DSN = os.Getenv("HIVEOPS_DATABASE_DSN")
	dsnFile := setting("HIVEOPS_DATABASE_DSN_FILE", "")
	if c.DSN != "" && os.Getenv("HIVEOPS_DATABASE_DSN_FILE") != "" {
		return c, fmt.Errorf("set only one environment database DSN option")
	}
	if c.DSN == "" && dsnFile != "" {
		c.DSN, err = security.ReadDatabaseDSNFile(dsnFile)
		if err != nil {
			return c, err
		}
	}
	if c.Provider == "sqlite" && c.DSN != "" {
		return c, fmt.Errorf("SQLite uses HIVEOPS_DATA_DIR; custom SQLite DSNs are not supported")
	}
	if c.Provider != "sqlite" && c.DSN == "" {
		return c, fmt.Errorf("HIVEOPS_DATABASE_DSN is required for %s", c.Provider)
	}
	pause, err := strconv.Atoi(setting("HIVEOPS_IMPORT_BATCH_PAUSE_MS", "10"))
	if err != nil || pause < 0 || pause > 1000 {
		return c, fmt.Errorf("HIVEOPS_IMPORT_BATCH_PAUSE_MS must be 0-1000")
	}
	c.ImportPause = time.Duration(pause) * time.Millisecond
	keyFile := setting("HIVEOPS_CREDENTIAL_KEY_FILE", "")
	if os.Getenv("HIVEOPS_CREDENTIAL_KEY") != "" && os.Getenv("HIVEOPS_CREDENTIAL_KEY_FILE") == "" {
		keyFile = ""
	}
	c.CredentialKey, err = security.ReadCredentialKey(os.Getenv("HIVEOPS_CREDENTIAL_KEY"), keyFile)
	if err != nil {
		return c, err
	}
	timeout, e := strconv.Atoi(setting("HIVEOPS_RCON_TIMEOUT_MS", "2000"))
	if e != nil || timeout < 250 || timeout > 5000 {
		return c, fmt.Errorf("HIVEOPS_RCON_TIMEOUT_MS must be 250-5000")
	}
	c.RCONTimeout = time.Duration(timeout) * time.Millisecond
	interval, e := strconv.Atoi(setting("HIVEOPS_RCON_MIN_INTERVAL_MS", "1000"))
	if e != nil || interval < 500 || interval > 30000 {
		return c, fmt.Errorf("HIVEOPS_RCON_MIN_INTERVAL_MS must be 500-30000")
	}
	c.RCONInterval = time.Duration(interval) * time.Millisecond
	c.RCONWorkers, e = strconv.Atoi(setting("HIVEOPS_RCON_WORKERS", "4"))
	if e != nil || c.RCONWorkers < 1 || c.RCONWorkers > 32 {
		return c, fmt.Errorf("HIVEOPS_RCON_WORKERS must be 1-32")
	}
	c.RCONQueueSize, e = strconv.Atoi(setting("HIVEOPS_RCON_QUEUE_SIZE", "32"))
	if e != nil || c.RCONQueueSize < 1 || c.RCONQueueSize > 128 {
		return c, fmt.Errorf("HIVEOPS_RCON_QUEUE_SIZE must be 1-128")
	}
	if path := setting("HIVEOPS_LOG_SOURCES_FILE", ""); path != "" {
		c.LogSources, err = loadLogSources(path)
		if err != nil {
			return c, err
		}
	}
	return c, nil
}
