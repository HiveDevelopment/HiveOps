package gamescript

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func liveText(number int, change ...string) string {
	return strings.NewReplacer(change...).Replace(fmt.Sprintf("L;1;%d;l1;mp_rust;war;1\nT;%d;100;200;-5\nP;0;abc12345;allies;1;2;300;m4_reflex_mp;^1Al;ice\nP;1;bot00001;axis;0;1;0;none;Bot\nS;1200/0,1,2,-3,90,-10,12/1,5,6,7,0,0,2\nS;1400\nK;1300;0;1;m4_mp;MOD_HEAD_SHOT;head\nE;%d\n", number, number*1000, number))
}

func TestParseLive(t *testing.T) {
	v, ok := parseLive(liveText(7))
	if !ok || v.number != 7 || v.Match != "l1" || v.Map != "mp_rust" || !v.TeamBased || v.Allies != 100 || v.Axis != 200 || v.Left != -1 || len(v.Players) != 2 || len(v.Frames) != 2 || len(v.Kills) != 1 {
		t.Fatalf("%v %+v", ok, v)
	}
	if p := v.Players[0]; p.PlayerID != id("abc12345") || p.Team != "allies" || p.Weapon != "m4_reflex_mp" || !strings.HasSuffix(p.Name, "Al;ice") || v.Players[1].PlayerID != "" || v.Players[1].Weapon != "" {
		t.Fatalf("%+v", v.Players)
	}
	if v.Frames[0].Players[0] != [7]int{0, 1, 2, -3, 90, -10, 12} || !v.Kills[0].Headshot || v.Kills[0].Attacker != 0 {
		t.Fatalf("%+v", v)
	}
	if _, ok = parseLive(strings.ReplaceAll(liveText(7), "\n", "\r\n")); !ok {
		t.Fatal("Windows line ends")
	}
	for _, change := range [][2]string{{"E;7\n", ""}, {"E;7", "E;6"}, {"L;1;", "L;2;"}, {"mp_rust", "../mp_rust"}, {"S;1200/0,", "S;1200/99,"}, {"90,-10,12", "90,-10"}, {"T;7000", "T;x"}, {"P;1;bot", "P;0;bot"}, {"K;1300;0;1", "K;1300;0;-1"}, {"S;1400", "Q;1400"}, {"S;1200/0,1,2", "S;1200/0,99999999999,2"}} {
		if _, ok := parseLive(liveText(7, change[0], change[1])); ok {
			t.Fatal("accepted", change)
		}
	}
	if _, ok := parseLive(""); ok {
		t.Fatal("accepted nothing")
	}
}

func TestLiveFolders(t *testing.T) {
	got := liveFolders([]config.LogSource{{ServerID: "a", Path: filepath.Join("game", "userraw", "logs", "games_mp.log")}, {ServerID: "b", Path: filepath.Join("b", "logs", "x.log")}, {ServerID: "b", Path: filepath.Join("stats", "stats_1.log"), Stats: true}, {ServerID: "c"}})
	if len(got) != 2 || got["a"] != filepath.Join("game", "userraw", "scriptdata", "hiveops") || got["b"] != "stats" {
		t.Fatal(got)
	}
}

func TestLiveMatch(t *testing.T) {
	ctx := context.Background()
	f := setup(t, true, func(d *Document) {}) // reading files is allowed in shadow mode
	if got := f.LiveMatch("a", 0, false); got.State != "error" {
		t.Fatal("no local log", got)
	}
	if got := f.LiveMatch("b", 0, false); got.State != "error" || !strings.Contains(got.Detail, "not turned on") {
		t.Fatal(got)
	}
	// A service of its own that is not running, so nothing else reads the files.
	s, folder := &Service{store: f.store, live: map[string]*live{}}, t.TempDir()
	s.current.Store(f.current.Load())
	s.FollowLive([]config.LogSource{{ServerID: "a", Path: filepath.Join(folder, "stats.log"), Stats: true}})
	server, err := f.store.Server(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	write := func(number int, text string) {
		t.Helper()
		path := filepath.Join(folder, fmt.Sprintf("live_%d_%d.txt", server.Port, number%liveFiles))
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		at := began.Add(time.Duration(number) * time.Second)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	read := func(after int64) Live { s.readLive(ctx, "a"); return s.LiveMatch("a", after, false) }
	if got := read(0); got.State != "waiting" || !strings.Contains(got.Detail, "writes no live") {
		t.Fatal(got)
	}
	s.live["a"].started = false
	write(4, liveText(4))
	if got := read(0); got.State != "waiting" || len(got.Seconds) != 0 {
		t.Fatal("a file of unknown age was shown", got)
	}
	write(5, liveText(5))
	write(6, liveText(6)[:80])
	if got := read(0); got.State != "live" || len(got.Seconds) != 1 || got.Seconds[0].number != 5 || got.Seconds[0].ID != 1 {
		t.Fatal(got)
	}
	write(6, liveText(6)) // the rest of it, with the same time
	write(7, liveText(7))
	if got := read(1); len(got.Seconds) != 2 || got.Seconds[0].number != 6 || got.Seconds[1].ID != 3 {
		t.Fatal(got)
	}
	if got := read(3); got.State != "live" || len(got.Seconds) != 0 {
		t.Fatal(got)
	}
	if got := read(900); len(got.Seconds) != 3 {
		t.Fatal("a number from before a restart", got)
	}
	// Late, and then a script that counts from the start again.
	write(3, liveText(3))
	if got := read(3); len(got.Seconds) != 0 {
		t.Fatal(got)
	}
	s.live["a"].seconds[2].number = 5000
	write(9, liveText(1))
	if got := read(3); len(got.Seconds) != 1 || got.Seconds[0].ID != 4 {
		t.Fatal(got)
	}

	// Everybody else sees it only after the delay, whatever they ask for.
	if s.PublicLive("a") {
		t.Fatal("public by default")
	}
	for _, after := range []int64{0, 1, 3} {
		if got := s.LiveMatch("a", after, true); got.State != "waiting" || len(got.Seconds) != 0 || got.Delay != LiveDelay {
			t.Fatal(got)
		}
	}
	l := s.live["a"]
	for i := range l.seconds {
		l.seconds[i].arrived = time.Now().Add(-(LiveDelay + 1 - time.Duration(i)) * time.Second)
	}
	if got := s.LiveMatch("a", 0, true); got.State != "live" || len(got.Seconds) != 2 {
		t.Fatal(got)
	}
	if got := s.LiveMatch("a", 0, false); got.State != "stale" {
		t.Fatal(got)
	}
	for i := range l.seconds {
		l.seconds[i].arrived = time.Now().Add(-time.Hour)
	}
	if read(0); len(l.seconds) != 0 {
		t.Fatal("old seconds stay in memory")
	}
}

// Bots play in the match, so they are shown there, also where lists leave them out.
func TestLiveMarksBots(t *testing.T) {
	folder := t.TempDir()
	f := setup(t, true, func(*Document) {})
	f.store.SetRules(database.Rules{HideBots: true})
	f.FollowLive([]config.LogSource{{ServerID: "a", Path: filepath.Join(folder, "stats.log"), Stats: true}})
	server, err := f.store.Server(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	f.readLive(t.Context(), "a") // passes over what was there before
	if err = os.WriteFile(filepath.Join(folder, fmt.Sprintf("live_%d_1.txt", server.Port)), []byte(liveText(1)), 0600); err != nil {
		t.Fatal(err)
	}
	f.readLive(t.Context(), "a")
	seconds := f.live["a"].seconds
	if len(seconds) != 1 || len(seconds[0].Players) != 2 || len(seconds[0].Frames[0].Players) != 2 || len(seconds[0].Kills) == 0 {
		t.Fatalf("%+v", seconds)
	}
	if p := seconds[0].Players; p[0].Bot || p[0].PlayerID == "" || !p[1].Bot || p[1].PlayerID != "" {
		t.Fatalf("%+v", p)
	}
}

func TestLiveSettings(t *testing.T) {
	ctx := context.Background()
	f := setup(t, true, func(d *Document) { d.Live = map[string]LiveServer{"a": {Public: true, Delay: 20}} })
	if !f.PublicLive("a") || f.PublicLive("b") {
		t.Fatal("wrong servers are public")
	}
	v, err := f.Overview(ctx)
	if err != nil || v.Settings.Live["a"].Delay != 20 || v.LiveHealth["a"].Detail == "" {
		t.Fatal(v, err)
	}
	for _, bad := range []map[string]LiveServer{{"a": {Public: true, Delay: 5}}, {"a": {Delay: 301}}, {"b": {Public: true, Delay: 60}}} {
		d := v.Settings
		d.Live = bad
		if err := f.Save(ctx, "owner", d); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
