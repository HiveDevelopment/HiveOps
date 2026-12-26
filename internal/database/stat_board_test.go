package database

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func TestStatBoardsAreKeptAndRenewed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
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
	exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES('boss','boss','x','owner',1)`)
	for _, id := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES(?,?,?,1,'iw4x',1)`, id, id, id)
		exec(`INSERT INTO player_stats(server_id,player_id,guid,name,kills,deaths,first_at,last_at) VALUES(?,'p1','g1','One',10,1,1,1),(?,'p2','g2','Two',?,1,1,1)`, id, id, map[string]int{"a": 5, "b": 50}[id])
	}
	wait := s.CacheStats(ctx, 50*time.Millisecond)
	board := func(scope StatScope) string {
		t.Helper()
		v, err := s.Leaderboard(ctx, scope, "kills", false, "", 1, 10)
		if err != nil {
			t.Error(err)
		}
		out := ""
		for _, r := range v.Items {
			out += fmt.Sprint(r.Rank, r.Name, r.Kills, " ")
		}
		return out
	}
	owner := StatScope{Actor: "boss"}
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if got := board(owner); got != "1Two55 2One20 " {
				t.Error(got)
			}
		})
	}
	group.Wait()
	if got := board(StatScope{Actor: "boss", ServerID: "a"}); got != "1One10 2Two5 " {
		t.Fatal(got)
	}
	// What may be seen is never remembered.
	if got := board(StatScope{}); got != "" {
		t.Fatal("unpublished", got)
	}
	exec(`UPDATE player_stats SET kills=1000 WHERE player_id='p1' AND server_id='a'`)
	until := time.Now().Add(5 * time.Second)
	for board(owner) != "1One1010 2Two55 " {
		if time.Now().After(until) {
			t.Fatal("the board was never renewed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for i := range 3 * maxBoards {
		if _, err := s.board(ctx, []StatServer{{ID: fmt.Sprint(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.boards.entries) > maxBoards {
		t.Fatal("too many boards kept", len(s.boards.entries))
	}
	cancel()
	wait()
	if _, err := s.board(context.Background(), []StatServer{{ID: "later"}}); err == nil {
		t.Fatal("a load started after the end")
	}
}

// The directory is remembered, but never who may be shown in it.
func TestPublicDirectoryCache(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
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
	exec(`PRAGMA foreign_keys=OFF`)
	see := func(server, player, guid, name string, at int) {
		exec(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) VALUES(?,?,?,'iw4x',?,?,?,?)`, fmt.Sprint(player, at), player, server, guid, name, at, at)
	}
	for _, id := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES(?,?,?,1,'iw4x',1)`, id, id, id)
		exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES(?,1,1,1,1,1)`, id)
	}
	see("a", "p1", "g1", "Old_name", 1)
	see("a", "p1", "g1", "One 100%", 2)
	see("b", "p1", "g1", "Hidden_later", 3)
	see("a", "p2", "g2", "Zoë", 4)
	see("a", "p3", "g3", "g3", 5) // never had a name
	if _, err = s.PlayerHistoryReady(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE player_history_progress SET cursor_sequence=through_sequence`)
	wait := s.CacheStats(ctx, 50*time.Millisecond)
	list := func(search string, page, size int) string {
		t.Helper()
		v, err := s.PublicPlayerPage(ctx, search, page, size)
		if err != nil {
			t.Error(err)
		}
		out := fmt.Sprint(v.Total, v.HasNext)
		for _, p := range v.Items {
			out += " " + p.Name
		}
		return out
	}
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if got := list("", 1, 10); got != "2 false Zoë Hidden_later" {
				t.Error(got)
			}
		})
	}
	group.Wait()
	for search, want := range map[string]string{"ZOË": "1 false Zoë", "_l": "1 false Hidden_later", "%": "0 false", "old": "0 false"} {
		if got := list(search, 1, 10); got != want {
			t.Error(search, got)
		}
	}
	if got := list("", 2, 1) + "|" + list("", 3, 1); got != "2 false Hidden_later|2 false" {
		t.Error(got)
	}
	exec(`UPDATE server_publication SET profiles=0 WHERE server_id='b'`)
	if got := list("", 1, 10); got != "2 false Zoë One 100%" {
		t.Error("a hidden server still shows", got)
	}
	if got := list("0%", 1, 10); got != "1 false One 100%" {
		t.Error(got)
	}
	exec(`UPDATE server_publication SET published=0`)
	if got := list("", 1, 10); got != "0 false" {
		t.Error("hidden servers still show", got)
	}
	cancel()
	wait()
}

// The first player of a new community must not wait for the usual age of the list.
func TestEmptyDirectoryIsRenewedSoon(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	exec := func(query string) {
		t.Helper()
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`PRAGMA foreign_keys=OFF`)
	exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES('a','a','a',1,'iw4x',1)`)
	exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES('a',1,1,1,1,1)`)
	if _, err = s.PlayerHistoryReady(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE player_history_progress SET cursor_sequence=through_sequence`)
	wait := s.CacheStats(ctx, time.Hour)
	defer func() { cancel(); wait() }()
	count := func() int {
		t.Helper()
		list, err := s.PublicPlayers(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		board, err := s.Leaderboard(ctx, StatScope{}, "kills", false, "", 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(list) + len(board.Items)
	}
	if n := count(); n != 0 {
		t.Fatal(n)
	}
	exec(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) VALUES('e','p1','a','iw4x','g1','One',1,1)`)
	exec(`INSERT INTO player_stats(server_id,player_id,guid,name,kills,deaths,first_at,last_at) VALUES('a','p1','g1','One',1,1,1,1)`)
	for until := time.Now().Add(10 * time.Second); count() != 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the first player stays hidden")
		}
	}
}
