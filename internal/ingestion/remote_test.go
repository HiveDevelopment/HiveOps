package ingestion

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func TestRemoteLogResumeRotationAndIsolation(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "games.log")
	token := strings.Repeat("t", 40)
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "0:01 J;first;0;First\n0:02 say;first;0;First;hel")
	tokenPath := filepath.Join(t.TempDir(), "relay.token")
	write(tokenPath, token)
	h, err := NewLogRelay([]config.LogSource{{ServerID: "server", Path: path}}, token)
	if err != nil {
		t.Fatal(err)
	}
	var offline atomic.Bool
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(503)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer relay.Close()
	source := config.LogSource{ServerID: "server", URL: relay.URL + "/v1/logs/server", TokenFile: tokenPath}
	tailer, err := NewRemoteTailer(s, source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { tailer.Close() }()
	poll := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := tailer.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	events, _ := s.Events(context.Background(), "server")
	if len(events) != 1 {
		t.Fatal("partial consumed", len(events))
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("lo\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	poll()
	cp := tailer.checkpoint
	offline.Store(true)
	if _, err := tailer.Poll(context.Background()); err == nil {
		t.Fatal("outage ignored")
	}
	if tailer.checkpoint != cp {
		t.Fatal("outage advanced checkpoint")
	}
	offline.Store(false)
	tailer.Close()
	tailer, err = NewRemoteTailer(s, source)
	if err != nil {
		t.Fatal(err)
	}
	poll()
	events, _ = s.Events(context.Background(), "server")
	if len(events) != 2 || events[0].Kind != "ChatMessage" {
		t.Fatal("resume/chat mismatch", events)
	}
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	write(path, "0:03 J;second;1;Second\n")
	tailer.Close()
	tailer, err = NewRemoteTailer(s, source)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		poll()
	}
	events, _ = s.Events(context.Background(), "server")
	if len(events) != 4 {
		t.Fatal("rotation lost/duplicated records", len(events))
	}
	// Authenticated requests cannot use filesystem paths or recover unrelated siblings.
	secret := filepath.Join(dir, "private.txt")
	write(secret, "must not be served")
	file, id, err := openLog(secret)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	for _, test := range []struct {
		path, token string
		status      int
	}{
		{"/v1/logs/server", "wrong", 401}, {"/v1/logs/missing", token, 404},
		{"/v1/logs/server?identity=" + id, token, 409},
		{"/v1/logs/server/bytes?identity=x&offset=-1&length=1", token, 409},
		{"/v1/logs/server/bytes?offset=0&length=1", token, 400},
	} {
		req, _ := http.NewRequest("GET", relay.URL+test.path, nil)
		req.Header.Set("Authorization", "Bearer "+test.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != test.status || strings.Contains(string(data), "must not be served") {
			t.Fatalf("%s: %d", test.path, resp.StatusCode)
		}
	}
}

func TestRemoteFailureDuringAnchorDoesNotResetGeneration(t *testing.T) {
	s := testStore(t)
	path := filepath.Join(t.TempDir(), "games.log")
	os.WriteFile(path, []byte("0:01 J;one;0;One\n"), 0600)
	token := strings.Repeat("a", 40)
	key := filepath.Join(t.TempDir(), "token")
	os.WriteFile(key, []byte(token), 0600)
	h, _ := NewLogRelay([]config.LogSource{{ServerID: "server", Path: path}}, token)
	var reads atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/bytes") && reads.Add(1) == 2 {
			w.WriteHeader(503)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer relay.Close()
	tailer, err := NewRemoteTailer(s, config.LogSource{ServerID: "server", URL: relay.URL + "/v1/logs/server", TokenFile: key})
	if err != nil {
		t.Fatal(err)
	}
	defer tailer.Close()
	if _, err = tailer.Poll(context.Background()); err == nil {
		t.Fatal("anchor outage ignored")
	}
	if tailer.stream.Generation != 1 || tailer.checkpoint.Position != 0 {
		t.Fatal("network failure created false generation")
	}
	if _, err = tailer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tailer.stream.Generation != 1 {
		t.Fatal("retry changed generation")
	}
	events, _ := s.Events(context.Background(), "server")
	if len(events) != 1 {
		t.Fatal("retry lost/duplicated events")
	}
}

func TestRemoteRefusesRedirectsAndUntrustedTLS(t *testing.T) {
	key := filepath.Join(t.TempDir(), "token")
	os.WriteFile(key, []byte(strings.Repeat("a", 40)), 0600)
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected target request") }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer redirect.Close()
	for _, url := range []string{target.URL, redirect.URL} {
		tailer, err := NewRemoteTailer(testStore(t), config.LogSource{ServerID: "server", URL: url, TokenFile: key})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tailer.Poll(context.Background()); err == nil {
			t.Fatal("unsafe endpoint accepted")
		}
		tailer.Close()
	}
}

func TestRelayReadBoundsMethodsAndCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "games.log")
	if err := os.WriteFile(path, []byte("existing log bytes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f, id, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	token := strings.Repeat("b", 40)
	h, err := NewLogRelay([]config.LogSource{{ServerID: "server", Path: path}}, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/v1/logs/server", 405},
		{"GET", "/v1/logs/server/bytes?identity=" + id + "&offset=-1&length=1", 400},
		{"GET", "/v1/logs/server/bytes?identity=" + id + "&offset=0&length=65537", 400},
		{"GET", "/v1/logs/server/bytes?identity=" + id + "&offset=0&length=0", 400},
	} {
		r := httptest.NewRequest(test.method, test.path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatal(test.path, w.Code)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("GET", "/v1/logs/server", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 408 {
		t.Fatal("cancelled read proceeded", w.Code)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "existing log bytes\n" {
		t.Fatal("source changed")
	}
}

func TestRemoteAuthenticatedTLS(t *testing.T) {
	s := testStore(t)
	path := filepath.Join(t.TempDir(), "games.log")
	key := filepath.Join(t.TempDir(), "token")
	token := strings.Repeat("c", 40)
	if err := os.WriteFile(path, []byte("0:01 say;player;0;Player;TLS chat\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := NewLogRelay([]config.LogSource{{ServerID: "server", Path: path}}, token)
	if err != nil {
		t.Fatal(err)
	}
	relay := httptest.NewTLSServer(h)
	defer relay.Close()
	tailer, err := NewRemoteTailer(s, config.LogSource{ServerID: "server", URL: relay.URL + "/v1/logs/server", TokenFile: key})
	if err != nil {
		t.Fatal(err)
	}
	defer tailer.Close()
	// Trust only the fixture's certificate, retaining normal hostname verification.
	tailer.remote.client.Transport.(*http.Transport).TLSClientConfig = relay.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	if report, err := tailer.Poll(context.Background()); err != nil || report.Imported != 1 {
		t.Fatal("authenticated TLS read", report, err)
	}
}

func TestRelayServesTheStatisticsFileBesideTheLog(t *testing.T) {
	dir, token := t.TempDir(), "0123456789abcdef0123456789abcdef0123456789abcdef"
	sources := []config.LogSource{{ServerID: "server", Path: filepath.Join(dir, "games.log")}, {ServerID: "server", Path: filepath.Join(dir, "stats.log"), Stats: true}, {ServerID: "other", Path: filepath.Join(dir, "other.log")}}
	for i, text := range []string{"0:01 J;first;0;First\n", "0:01 HIVEOPS;S;1;R;first;win\n", ""} {
		if err := os.WriteFile(sources[i].Path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := NewLogRelay(sources, token)
	if err != nil {
		t.Fatal(err)
	}
	size := map[string]string{"/v1/logs/server": `"length":21`, "/v1/stats/server": `"length":29`}
	for path, status := range map[string]int{"/v1/logs/server": 200, "/v1/stats/server": 200, "/v1/stats/other": 404} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), size[path]) {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
}
