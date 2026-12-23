package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

type extras struct {
	list  []Extra
	names []string
}

func (e extras) Commands(server string) []Extra {
	if server != "a" {
		return nil
	}
	return e.list
}
func (e extras) Listed(server string) []string {
	if server != "a" {
		return nil
	}
	return e.names
}

func TestPluginCommandsPassTheSameChecks(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	f.expect(2, "!plugins", "done", "No plugins are on for this server")
	f.expect(3, "!p", "refused", "needs the Administrator rank")
	hello := func(_ context.Context, c Caller) error {
		if c.Arguments == "bad" {
			return Refuse("Not like that")
		}
		return c.Tell("Hello " + c.Name + " on " + c.ServerName + " " + c.Arguments)
	}
	f.Extras(extras{[]Extra{
		{Name: "hello", Text: "Say hello", Broadcast: true, Run: hello},
		{Name: "staffhello", Rank: database.RankTrusted, Text: "Say hello to staff", Private: true, Run: hello},
		{Name: "kick", Run: hello},
		{Name: "login", Rank: database.RankTrusted, Run: hello},
	}, []string{"Greeter 1.0 by Tests"}})
	f.expect(2, "!p", "done", "Plugins: Greeter 1.0 by Tests")
	f.expect(3, "!hello you", "done", "tellraw 3 Hello Alice on Server a you")
	f.expect(3, "@hello", "done", "sayraw Hello Alice")
	f.expect(3, "!hello bad", "refused", "Not like that")
	f.expect(3, "!staffhello", "refused", "needs the Trusted rank")
	f.expect(3, "!kick alison x", "refused", "needs the Moderator rank")
	f.expect(3, "!help hello", "done", "Say hello")
	f.expect(2, "!runas alice hello", "refused", "Only information commands")
	f.says(2, "!staffhello secret")
	page, err := f.store.ChatCommands(context.Background(), f.owner, "a", 1, 1)
	if err != nil || page.Items[0].Command != "staffhello" || strings.Contains(page.Items[0].Arguments, "secret") {
		t.Fatal(page, err)
	}
	if !f.Reserved("kick") || !f.Reserved("p") || f.Reserved("hello") {
		t.Fatal("reserved words")
	}
	// A plugin cannot take the name of the renamed login command to skip it.
	f.save(func(d *Document) {
		d.RequireLogin = true
		d.Commands = map[string]Override{"login": {Name: "signin", Alias: "li", Rank: database.RankTrusted}}
	})
	f.expect(5, "!login", "refused", "Log in first")

	count := func(servers map[string]string) (found int, only string) {
		for _, v := range f.HelpFor(servers).Commands {
			if v.Name == "hello" {
				found++
				only = strings.Join(v.Only, ",")
			}
		}
		return
	}
	if n, only := count(map[string]string{"a": "Server a", "b": "Server b"}); n != 1 || only != "Server a" {
		t.Fatal(n, only)
	}
	if n, _ := count(map[string]string{"b": "Server b"}); n != 0 {
		t.Fatal("a command of a hidden server is listed")
	}
}

func TestPluginCommandsAreOnlyRecordedInShadowMode(t *testing.T) {
	t.Parallel()
	f := setup(t, true)
	f.Extras(extras{list: []Extra{{Name: "hello", Run: func(context.Context, Caller) error { t.Error("ran in shadow mode"); return nil }}}})
	f.expect(3, "!hello", "shadow", "")
}
