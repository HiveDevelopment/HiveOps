package rcon

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func scriptEngine(t *testing.T, shadow bool, answer func(string) string) (*Engine, func() int) {
	t.Helper()
	e, store := engineFixture(t, shadow)
	e.exchange = func(_ context.Context, _ string, _ Credential, text string, _ time.Duration) Reply {
		return Reply{State: "response_received", Output: answer(text)}
	}
	if err := e.Configure(context.Background(), "server", "owner", ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}); err != nil {
		t.Fatal(err)
	}
	return e, func() (n int) {
		if err := store.DB.QueryRow(`SELECT COUNT(*) FROM rcon_commands`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
}

func session(t *testing.T, e *Engine, unrecorded bool, run func(*Console)) error {
	t.Helper()
	done := make(chan struct{})
	err := e.Open(context.Background(), Session{ServerID: "server", ActorID: "owner", Action: "script", Unrecorded: unrecorded,
		Permitted: func(context.Context) bool { return true },
		Run:       func(_ context.Context, c *Console) Outcome { run(c); return Outcome{State: "done"} },
		Done:      func(Outcome) { close(done) }})
	if err != nil {
		return err
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish")
	}
	return nil
}

func TestScriptExchange(t *testing.T) {
	sent, result, installed := []string{}, "", true
	e, records := scriptEngine(t, false, func(text string) string {
		sent = append(sent, text)
		if text == "hiveops_result" {
			return "\"hiveops_result\" is: \"" + result + "^7\" default: \"^7\"\n"
		}
		if v, ok := strings.CutPrefix(text, `set hiveops_command "`); ok && installed && v != `"` {
			result = v[:8] + "|no|dead"
		}
		return ""
	})
	if err := session(t, e, false, func(c *Console) {
		ok, detail, err := c.Script("alert", 4, "abc12345", `a|b "c"; quit`)
		if ok || detail != "dead" || err != nil {
			t.Error(ok, detail, err)
		}
		if parts := strings.Split(sent[0], "|"); len(parts) != 5 || parts[1] != "alert" || parts[2] != "4" || parts[3] != "abc12345" || strings.ContainsAny(parts[4], ";\n") || strings.Count(sent[0], `"`) != 2 {
			t.Error(sent[0])
		}
		for _, bad := range []func() error{
			func() error { _, _, err := c.Script("Alert;", 4, "abc", ""); return err },
			func() error { _, _, err := c.Script("alert", 64, "abc", ""); return err },
			func() error { _, _, err := c.Script("alert", 4, `abc"`, ""); return err },
			func() error { return c.Probe("x;quit", func() {}) },
		} {
			if before := len(sent); !errors.Is(bad(), ErrNotSent) || len(sent) != before {
				t.Error("unchecked text was sent", sent)
			}
		}
		// An answer to an older request is not this one's, and nothing may wait.
		installed = false
		if _, _, err = c.Script("kill", 4, "abc12345", ""); !errors.Is(err, ErrNoScript) || sent[len(sent)-1] != `set hiveops_command ""` {
			t.Error(err, sent)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if records() != 1 {
		t.Fatal("the command has no record")
	}
}

func TestUnrecordedSessionsAreLimited(t *testing.T) {
	sent := []string{}
	answer := func(text string) string { sent = append(sent, text); return "" }
	e, records := scriptEngine(t, false, answer)
	if err := session(t, e, true, func(c *Console) {
		if err := c.WatchRadar(30); err != nil {
			t.Error(err)
		}
		for _, run := range []func() error{c.FastRestart, func() error { return c.Say("hi") }, func() error { _, err := c.Command("quit"); return err }} {
			if err := run(); !errors.Is(err, ErrNotSent) {
				t.Error("left its own settings", err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0] != "set hiveops_radar 30" || records() != 0 {
		t.Fatal(sent, records())
	}
	sent = nil
	shadowed, records := scriptEngine(t, true, answer)
	if err := session(t, shadowed, true, func(c *Console) { _ = c.WatchRadar(30) }); err == nil || len(sent) != 0 || records() != 0 {
		t.Fatal("shadow mode sent something", err, sent)
	}
}
