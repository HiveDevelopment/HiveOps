package httpapi

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestAuthenticatedActivityStreamAndRevocation(t *testing.T) {
	ctx := context.Background()
	c := config.Config{Provider: "sqlite", DataDir: t.TempDir(), SessionTTL: time.Hour}
	s, err := database.Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, query := range []string{`INSERT INTO users(id,username,password_hash,role,created_at) VALUES ('owner','owner','unused','owner',1)`, `INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('server','Test','localhost',28960,'iw4x',1)`} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,?)`, security.HashToken("token"), "owner", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	cp, err := s.Source(ctx, "source", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 10
	next.Anchor = "anchor"
	if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: "first", ServerID: "server", SourceID: "source", Kind: "PlayerConnected", Payload: `{"raw_base64":"c2VjcmV0","fields":{"name":"First"}}`, IngestedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(New(s, c, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()
	requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(requestCtx, "GET", server.URL+"/api/activity/stream", nil)
	request.AddCookie(&http.Cookie{Name: "hiveops_session", Value: "token"})
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream unavailable %d", response.StatusCode)
	}
	reader := bufio.NewReader(response.Body)
	read := func() (string, error) {
		var b strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return "", err
			}
			b.WriteString(line)
			if line == "\n" {
				return b.String(), nil
			}
		}
	}
	first, err := read()
	if err != nil || !strings.Contains(first, "event: reset") || !strings.Contains(first, "First") || strings.Contains(first, "raw_base64") || strings.Contains(first, "c2VjcmV0") {
		t.Fatalf("initial stream %q %v", first, err)
	}
	cp = next
	next.Position = 20
	next.Anchor = "second"
	if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: "second", ServerID: "server", SourceID: "source", Position: 10, Kind: "PlayerConnected", Payload: `{"fields":{"name":"Second"}}`, IngestedAt: 2}}); err != nil {
		t.Fatal(err)
	}
	second, err := read()
	if err != nil || !strings.Contains(second, "event: activity") || !strings.Contains(second, "Second") {
		t.Fatalf("live event %q %v", second, err)
	}
	if _, err := s.DB.Exec(`DELETE FROM sessions WHERE user_id='owner'`); err != nil {
		t.Fatal(err)
	}
	for {
		message, err := read()
		if err != nil {
			t.Fatal(fmt.Errorf("stream did not announce session revocation: %w", err))
		}
		if strings.Contains(message, "event: session-expired") {
			break
		}
	}
}

func TestActivityStreamConnectionLimit(t *testing.T) {
	a := &API{streamSlots: make(chan struct{}, 1)}
	a.streamSlots <- struct{}{}
	w := httptest.NewRecorder()
	a.activityStream(w, httptest.NewRequest("GET", "/api/activity/stream", nil))
	if w.Code != 429 {
		t.Fatalf("stream limit returned %d", w.Code)
	}
}
