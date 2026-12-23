package ingestion

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type heard struct {
	lines []Line
	gaps  int
}

func (h *heard) Live(l Line) { h.lines = append(h.lines, l) }
func (h *heard) Gap(string)  { h.gaps++ }

func TestOnlyLinesTypedWhileFollowingAreLive(t *testing.T) {
	s, ctx, path := testStore(t), context.Background(), filepath.Join(t.TempDir(), "games.log")
	write := func(text string, flags int) {
		t.Helper()
		f, err := os.OpenFile(path, flags|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	h := &heard{}
	open := func() *Tailer {
		t.Helper()
		tailer, err := NewTailer(s, "server", path)
		if err != nil {
			t.Fatal(err)
		}
		tailer.listener = h
		return tailer
	}
	poll := func(tailer *Tailer) {
		t.Helper()
		if _, err := tailer.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(messages ...string) {
		t.Helper()
		got := []string{}
		for _, l := range h.lines {
			got = append(got, l.Kind+":"+l.Message)
		}
		if strings.Join(got, "|") != strings.Join(messages, "|") {
			t.Fatal(got, messages)
		}
		h.lines = nil
	}
	write("0:01 say;abc;1;Al;!old\n", os.O_APPEND)
	tailer := open()
	poll(tailer)
	expect()
	write("0:02 say;ABC;1;Al;\x15!new; one\n0:03 sayteam;abc;1;Al;!team\n0:04 J;abc;2;Al\n0:05 Q;abc;2;Al\n0:06 say;abc;x;Al;!bad\n", os.O_APPEND)
	poll(tailer)
	if len(h.lines) != 4 || h.lines[0].GUID != "ABC" || h.lines[0].Slot != 1 || h.lines[0].EventID == "" || !h.lines[1].Team {
		t.Fatal(h.lines)
	}
	expect("chat:!new; one", "chat:!team", "join:", "quit:")
	write("0:06 InitGame: \\g_gametype\\war\n0:06 K;vic;2;axis;V;att;1;allies;A;m4_mp;30;MOD_RIFLE_BULLET;torso\n", os.O_APPEND)
	poll(tailer)
	if len(h.lines) != 2 || h.lines[1].GUID != "att" || h.lines[1].Victim != "vic" {
		t.Fatal(h.lines)
	}
	expect("match:", "kill:")
	// Lines written while HiveOps was not running are history after a restart.
	tailer.Close()
	write("0:07 say;abc;1;Al;!missed\n", os.O_APPEND)
	tailer = open()
	defer tailer.Close()
	poll(tailer)
	expect()
	write("0:08 say;abc;1;Al;!back\n", os.O_APPEND)
	poll(tailer)
	expect("chat:!back")
	// So are lines that waited longer than a live reader would leave them.
	tailer.tailAt = time.Now().Add(-time.Minute)
	write("0:09 say;abc;1;Al;!late\n", os.O_APPEND)
	poll(tailer)
	expect()
	if h.gaps != 1 {
		t.Fatal("gap not reported", h.gaps)
	}
	write("0:10 say;abc;1;Al;!again\n", os.O_APPEND)
	poll(tailer)
	expect("chat:!again")
	// A truncated file starts over and may repeat old lines.
	write("0:01 say;abc;1;Al;!rewritten\n", os.O_TRUNC)
	poll(tailer)
	poll(tailer)
	expect()
	if h.gaps != 2 {
		t.Fatal("rewrite not reported", h.gaps)
	}
	// Team chat still never becomes a stored chat message.
	events, err := s.Events(ctx, "server")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Kind == "ChatMessage" && strings.Contains(event.Payload, "sayteam") {
			t.Fatal("team chat published")
		}
	}
}
