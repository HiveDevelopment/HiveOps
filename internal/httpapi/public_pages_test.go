package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func TestPublicDirectoryPagesPreserveScopeAndTraverseBeyondOldLimits(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for i := 0; i < 109; i++ {
		id := fmt.Sprintf("server-%03d", i)
		if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES (?, 'Same server name','127.0.0.1',?,'iw4x',1)`, id, 20000+i); err != nil {
			t.Fatal(err)
		}
		if i < 106 {
			if _, err := s.DB.Exec(`INSERT INTO server_publication VALUES (?,1,0,0,1,0)`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 0; i < 55; i++ {
		publicObservation(t, s, fmt.Sprint("event-", i), "server-000", fmt.Sprint("guid-", i), "Visible %_! name", 100)
	}
	publicObservation(t, s, "hidden-name", "server-108", "guid-0", "Secret private current name", 999)
	publicObservation(t, s, "hidden-only", "server-108", "hidden-only", "Secret identity", 1000)
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(path string, want int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var ids []string
	for page := 1; page <= 5; page++ {
		var result database.DirectoryPage[publicServer]
		if err := json.Unmarshal(request(fmt.Sprintf("/api/public/servers?page=%d&page_size=25", page), 200), &result); err != nil {
			t.Fatal(err)
		}
		if result.Total != 106 || result.TotalPages != 5 || result.HasNext != (page < 5) || result.Page != page {
			t.Fatal(result)
		}
		for _, v := range result.Items {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) != 106 {
		t.Fatal("server page truncation", len(ids))
	}
	for i, id := range ids {
		if id != fmt.Sprintf("server-%03d", i) {
			t.Fatal("unstable server order/hidden row", i, id)
		}
	}
	seen := map[string]bool{}
	previous := ""
	for page := 1; page <= 8; page++ {
		var result database.DirectoryPage[database.PublicPlayer]
		body := request(fmt.Sprintf("/api/public/players?page=%d&page_size=7&q=%s", page, url.QueryEscape("%_!")), 200)
		if strings.Contains(string(body), "Secret") || strings.Contains(string(body), "guid-") {
			t.Fatal("private names or identifiers leaked", string(body))
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if result.Total != 55 || result.TotalPages != 8 || result.HasNext != (page < 8) {
			t.Fatal(result)
		}
		for _, p := range result.Items {
			if seen[p.ID] || (previous != "" && p.ID >= previous) || p.Observations != 1 || p.LastObservedAt != 100 {
				t.Fatal("duplicate/tie/privacy failure", p)
			}
			seen[p.ID] = true
			previous = p.ID
		}
	}
	if len(seen) != 55 {
		t.Fatal("player page truncation", len(seen))
	}
	for _, path := range []string{"/api/public/servers?page=100000", "/api/public/players?page=100000", "/api/public/players?page=1&q=Secret"} {
		var result database.DirectoryPage[json.RawMessage]
		if err := json.Unmarshal(request(path, 200), &result); err != nil || len(result.Items) != 0 || result.HasNext {
			t.Fatal("empty page", result, err)
		}
	}
	var legacy []json.RawMessage
	if err := json.Unmarshal(request("/api/public/servers", 200), &legacy); err != nil || len(legacy) != 100 {
		t.Fatal("legacy server response", len(legacy), err)
	}
	if err := json.Unmarshal(request("/api/public/players", 200), &legacy); err != nil || len(legacy) != 50 {
		t.Fatal("legacy player response", len(legacy), err)
	}
	for _, query := range []string{"page=0", "page=-1", "page=1.5", "page=01", "page=100001", "page=99999999999999999999999999", "page=", "page=1&page=2", "page_size=0", "page_size=51", "page_size=1&page_size=2", "page=1e3", "page=%ZZ", "page_size=%", "page=1;page_size=2"} {
		request("/api/public/players?"+query, 400)
	}
	request("/api/public/servers?page_size=26", 400)
	request("/api/public/players?page=1&q="+strings.Repeat("a", 129), 400)
	if _, err := s.DB.Exec(`UPDATE server_publication SET published=0 WHERE server_id='server-000'`); err != nil {
		t.Fatal(err)
	}
	var empty database.DirectoryPage[database.PublicPlayer]
	if err := json.Unmarshal(request("/api/public/players?page=2", 200), &empty); err != nil || empty.Total != 0 || len(empty.Items) != 0 {
		t.Fatal("revoked page counted private identities", empty, err)
	}
	if _, err := s.DB.Exec(`UPDATE player_history_progress SET through_sequence=999,cursor_sequence=0`); err != nil {
		t.Fatal(err)
	}
	request("/api/public/players?page=1", 503)
}
