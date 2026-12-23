package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

// From files on disk to the web answers: a game log on one server, and a game
// log beside the script's statistics file on another.
func TestStatisticsFromFilesToPages(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"open", "closed"} {
		exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, 20000+i)
	}
	exec(`INSERT INTO server_publication VALUES ('open',1,0,0,1,0),('closed',1,0,0,0,0)`)
	exec(`INSERT INTO users VALUES ('viewer','viewer','unused','viewer',1),('owner','owner','unused','owner',1)`)
	if err := s.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "closed"}}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO sessions VALUES (?,'viewer',?)`, security.HashToken("viewer-token"), time.Now().Add(time.Hour).Unix())
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	kill := "K;aaa;1;axis;Al;bbb;2;allies;Bo;ak47_mp;40;MOD_HEAD_SHOT;head\n"
	hit := "D;aaa;1;axis;Al;bbb;2;allies;Bo;ak47_mp;60;MOD_RIFLE_BULLET;torso_upper\n"
	sources := []config.LogSource{
		{ServerID: "open", Path: write("open.log", "0:00 InitGame: \\g_gametype\\war\\mapname\\mp_rust\n0:01 "+hit+"0:02 "+kill)},
		{ServerID: "closed", Path: write("closed.log", "0:00 InitGame\n0:02 "+kill)},
		{ServerID: "closed", Stats: true, Path: write("closed.stats", "0:01 HIVEOPS;S;1;M;tok;mp_nuked;dom\n0:01 HIVEOPS;S;1;N;ccc;Only in; the file\n0:02 HIVEOPS;S;1;"+kill+"0:02 say;aaa;1;Al;not chat\n0:03 HIVEOPS;S;1;F;bbb;ak47_mp;200;50\n0:09 HIVEOPS;S;1;R;bbb;win\n")},
	}
	run, stop := context.WithCancel(ctx)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	tailers, done := ingestion.NewSupervisor(s, sources, quiet), make(chan struct{}, 2)
	processor := pipeline.New(s, quiet)
	go func() { tailers.Run(run); done <- struct{}{} }()
	go func() { processor.Run(run); done <- struct{}{} }()
	defer func() { stop(); <-done; <-done }()
	h := NewWithWorkers(s, cfg, quiet, Workers{Tailers: tailers, Processor: processor})
	request := func(path string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Cookie", "hiveops_session=viewer-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s want %d got %d: %s", path, want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	bo := identity.ID("iw4x", "bbb")
	stats := func(path string) (v database.PlayerStats) {
		t.Helper()
		if err := json.Unmarshal([]byte(request(path, 200)), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	deadline := time.Now().Add(15 * time.Second)
	for stats("/api/public/players/"+bo+"/stats").Kills != 1 || stats("/api/players/"+bo+"/stats").Wins == nil {
		if time.Now().After(deadline) {
			t.Fatal("statistics did not arrive")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if v := stats("/api/public/players/" + bo + "/stats"); v.Damage != 100 || v.Hits != 2 || v.Headshots != 1 || v.Wins != nil || v.Accuracy != nil || len(v.Servers) != 1 || v.Recent[0].GameType != "war" {
		t.Fatalf("public %+v", v)
	}
	if v := stats("/api/players/" + bo + "/stats?server_id=closed"); v.Kills != 1 || *v.Wins != 1 || *v.Accuracy != 25 || v.Recent[0].Map != "mp_nuked" {
		t.Fatalf("staff %+v", v)
	}
	if v := stats("/api/public/players/" + bo + "/stats?server_id=closed"); v.Found {
		t.Fatal("unpublished statistics", v)
	}
	body := request("/api/public/leaderboard?sort=kd&order=asc", 200)
	if !strings.Contains(body, `"total":2`) || !strings.Contains(body, `"has_accuracy":false`) || strings.Contains(body, "closed") || strings.Contains(body, `"bbb"`) {
		t.Fatal(body)
	}
	if body = request("/api/leaderboard?q=bo", 200); !strings.Contains(body, `"total":1`) || !strings.Contains(body, `"has_results":true`) || strings.Contains(body, "Server open") {
		t.Fatal(body)
	}
	for _, path := range []string{"sort=guid", "order=up", "sort=kd&sort=kills", "page=0", "page_size=101", "q=" + strings.Repeat("a", 129)} {
		request("/api/public/leaderboard?"+path, 400)
	}
	request("/api/public/players/nonsense/stats", 404)
	request("/api/leaderboard?server_id=open", 403)
	var state map[string]ingestion.SourceStatus
	if err := json.Unmarshal([]byte(request("/api/log-sources", 200)), &state); err != nil || len(state) != 1 || state["closed"].StatsFile == nil || state["closed"].StatsFile.Imported != 6 {
		t.Fatal(state, err)
	}
	// Nothing in the statistics file becomes chat, activity or a match.
	if body = request("/api/activity", 200); strings.Contains(body, "StatsStreamReset") || strings.Contains(body, "ChatMessage") {
		t.Fatal(body)
	}
	if v, err := s.SearchPlayers(ctx, database.User{ID: "viewer"}, database.PlayerFilter{Text: "only in"}, 1, 10); err != nil || v.Total != 1 {
		t.Fatal("players named in the file", v, err)
	}
	if v := stats("/api/players/" + identity.ID("iw4x", "aaa") + "/stats"); v.Deaths != 1 {
		t.Fatalf("counted twice %+v", v)
	}
}
