package chat

import (
	"context"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func TestPresetReasonsAndRuleNumbers(t *testing.T) {
	v := defaults()
	v.Rules = []string{"Be kind", "No cheating"}
	v.Reasons = append(v.Reasons, Reason{" lag ", "Too much lag"})
	c, err := compile(v, []database.ChatServer{{ServerID: "a", Rules: []string{"Rust only"}}, {ServerID: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range [][3]string{
		{"a", "AFK", "Away from keyboard"}, {"a", "lag", "Too much lag"}, {"a", "afk again", "afk again"},
		{"a", "Rule2", "No cheating"}, {"a", "broke rule3 twice", "Rust only"}, {"b", "rule3", "rule3"}, {"", "rule3", "rule3"}, {"a", "rule0", "rule0"}, {"a", "rules", "rules"},
	} {
		if got := c.reason(test[0], test[1]); got != test[2] {
			t.Errorf("%q on %q: got %q want %q", test[1], test[0], got, test[2])
		}
	}
	for name, reasons := range map[string][]Reason{"twice": {{"a", "x"}, {"A", "y"}}, "empty": {{"a", " "}}, "lines": {{"a", "x\ny"}}} {
		v.Reasons = reasons
		if _, err = compile(v, nil); err == nil {
			t.Error(name, "accepted")
		}
	}
}

func TestNoteLinkAndRangeCommands(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	ctx := context.Background()
	f.expect(3, "!addnote owner hi", "refused", "needs the Moderator rank")
	f.expect(2, "!addnote alice", "refused", "Usage: !addnote <player> <note>")
	f.expect(2, "!an alice seen before", "done", "tellraw 2 Note added to Alice")
	notes, err := f.store.PlayerNotes(ctx, f.owner, id("c3"))
	if err != nil || len(notes) != 1 || notes[0].Note != "seen before" {
		t.Fatal(notes, err)
	}
	f.expect(2, "!uc alice", "done", "Unlinked Alice")
	f.expect(2, "!wv alice", "done", "VPN allowed for Alice")
	f.expect(2, "!dv alice", "done", "VPN no longer allowed for Alice")
	if ok, err := f.store.Exempt(ctx, "a", id("c3"), database.ExemptVPN); err != nil || ok {
		t.Fatal(ok, err)
	}
	f.expect(5, "!bs 198.51.100.0/24 x", "refused", "needs the Senior Admin rank")
	f.expect(2, "!bs 198.51.100.0/24", "refused", "Usage: !bansubnet")
	f.expect(2, "!bs 1.0.0.0/2 x", "refused", "no wider than /8")
	f.expect(2, "!bs 198.51.100.0/24 rule9", "done", "Banned that range on this server")
	f.expect(2, "!ubs 198.51.101.0/24", "refused", "not banned on this server")
	f.expect(2, "!ubs 198.51.100.0/24", "done", "Lifted that range ban")
	f.expect(2, "!warn alice afk", "done", "Warned Alice")
	page, err := f.store.Penalties(ctx, f.owner, "a", id("c3"), "", false, 1, 5, now())
	if err != nil || page.Items[0].Reason != "Away from keyboard" {
		t.Fatal(page, err)
	}
	// Notes and addresses are not copied into command history.
	var n int
	if err = f.store.DB.QueryRow(`SELECT COUNT(*) FROM chat_commands WHERE arguments LIKE '%198.51%' OR detail LIKE '%198.51%' OR arguments LIKE '%seen before%'`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
