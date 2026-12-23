package httpapi

import (
	"bufio"
	"context"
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

func TestScopedStreamAndGrantRevocation(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir()}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, role := range []string{"owner", "viewer"} {
		if _, err := s.DB.Exec(`INSERT INTO users VALUES (?,?,?, ?,1)`, role, role, "unused", role); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"a", "b"} {
		if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,?,?,'iw4x',1)`, id, "Server "+id, "127.0.0.1", 28960+i); err != nil {
			t.Fatal(err)
		}
		cp, err := s.Source(ctx, "source-"+id, id)
		if err != nil {
			t.Fatal(err)
		}
		next := cp
		next.Position = 1
		next.Anchor = "anchor"
		if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: "event-" + id, ServerID: id, SourceID: cp.SourceID, Kind: "Unparsed", Payload: `{"fields":{"message":"private-` + id + `"}}`, IngestedAt: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "a"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken("stream-token"), "viewer", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()
	requestCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(requestCtx, "GET", server.URL+"/api/activity/stream", nil)
	req.AddCookie(&http.Cookie{Name: "hiveops_session", Value: "stream-token"})
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	read := func() (string, error) {
		var b strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return b.String(), err
			}
			b.WriteString(line)
			if line == "\n" {
				return b.String(), nil
			}
		}
	}
	initial, err := read()
	if err != nil || !strings.Contains(initial, "private-a") || strings.Contains(initial, "private-b") {
		t.Fatal("stream scope", initial, err)
	}
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", nil); err != nil {
		t.Fatal(err)
	}
	for {
		event, err := read()
		if err != nil {
			t.Fatal("stream did not signal revocation", err)
		}
		if strings.Contains(event, "private-") {
			t.Fatal("revoked stream emitted activity", event)
		}
		if strings.Contains(event, "session-expired") {
			break
		}
	}
}
