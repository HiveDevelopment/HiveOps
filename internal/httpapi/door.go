package httpapi

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func withUser(r *http.Request, u database.User) context.Context {
	return context.WithValue(r.Context(), userKey{}, u)
}

func listed(networks []netip.Prefix, address netip.Addr) bool {
	for _, network := range networks {
		if network.Contains(address) {
			return true
		}
	}
	return false
}

// clientAddress believes X-Forwarded-For only from a trusted proxy, and reads it
// from the end, because everything before the last trusted hop can be made up.
func clientAddress(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	address := peer.Addr().Unmap().WithZone("")
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && listed(trusted, address); i-- {
		text := strings.TrimSpace(hops[i])
		if text == "" && len(hops) == 1 {
			break // the proxy did not say who asked
		}
		next, err := netip.ParseAddr(text)
		if err != nil {
			return netip.Addr{}
		}
		address = next.Unmap().WithZone("")
	}
	return address
}

func admitted(c config.Config, r *http.Request) bool {
	return len(c.WebAllowlist) == 0 || listed(c.WebAllowlist, clientAddress(r, c.TrustedProxies))
}

// onlyListed closes the whole website to other addresses. The health probe holds
// no information and stays reachable for the host.
func (a *API) onlyListed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" && !admitted(a.config, r) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			fail(w, 403, "this website is not open to your address")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Certificates serves an HTTPS certificate and picks up a renewed one.
type Certificates struct {
	certificate, key string
	log              *slog.Logger
	mu               sync.Mutex
	current          *tls.Certificate
	stamp            [2]time.Time
	checked          time.Time
}

func NewCertificates(certificate, key string, log *slog.Logger) (*Certificates, error) {
	c := &Certificates{certificate: certificate, key: key, log: log}
	pair, err := tls.LoadX509KeyPair(certificate, key)
	if err != nil {
		return nil, errors.New("cannot read the HTTPS certificate and key")
	}
	c.current, c.stamp, c.checked = &pair, c.times(), time.Now()
	return c, nil
}

func (c *Certificates) times() (v [2]time.Time) {
	for i, path := range []string{c.certificate, c.key} {
		if info, err := os.Stat(path); err == nil {
			v[i] = info.ModTime()
		}
	}
	return v
}

// Get looks for changed files at most once a minute. A pair that does not load,
// such as one that is half replaced, leaves the old certificate in use.
func (c *Certificates) Get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.checked) >= time.Minute {
		c.checked = time.Now()
		if stamp := c.times(); stamp != c.stamp {
			if pair, err := tls.LoadX509KeyPair(c.certificate, c.key); err == nil {
				c.current, c.stamp = &pair, stamp
				c.log.Info("HTTPS certificate reloaded")
			} else {
				c.log.Warn("the changed HTTPS certificate cannot be used; the previous one stays in use")
			}
		}
	}
	return c.current, nil
}

// OnlyCertificate is for the local health probe: the certificate names a public
// host, so the probe compares it with the file instead of checking the name.
func OnlyCertificate(certificate tls.Certificate) http.RoundTripper {
	return &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 || certificate.Leaf == nil || !state.PeerCertificates[0].Equal(certificate.Leaf) {
			return errors.New("another certificate answered")
		}
		return nil
	}}}
}
