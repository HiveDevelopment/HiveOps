package chat

import (
	"strings"
	"testing"
)

func TestGameScriptCommands(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	f.expect(2, "!kill alice", "refused", "not turned on for this server")
	on := false
	f.Script(func(server string) bool { return on && server == "a" })
	on = true
	f.expect(2, "!kill alice", "refused", "game script did not answer")
	answers := map[string]string{}
	asked := ""
	f.peer.mu.Lock()
	f.peer.slots[6] = [2]string{"bot00001", "Botty"}
	f.peer.dvars["hiveops_result"] = ""
	f.peer.script = func(verb, slot, guid, argument string) string {
		asked = strings.Join([]string{verb, slot, guid, argument}, "|")
		if v := answers[verb]; v != "" {
			return v
		}
		return "ok|done"
	}
	f.peer.mu.Unlock()
	try := func(slot int, message, state, want string) {
		t.Helper()
		f.peer.mu.Lock()
		asked = ""
		f.peer.mu.Unlock()
		got, _ := f.says(slot, message)
		f.peer.mu.Lock()
		defer f.peer.mu.Unlock()
		if got != state || asked != want {
			t.Fatalf("%s\n got %q %q\nwant %q %q", message, got, asked, state, want)
		}
	}
	try(2, "!kill alice", "done: Killed Alice", "kill|3|c3|-")
	try(2, "!kill botty", "done: Killed Botty", "kill|6|bot|-")
	try(2, "!g2p owner", "done: Teleported to Owner", "to|2|b2|1,a1")
	try(2, "!p2m alice", "done: Teleported Alice to them", "to|3|c3|2,b2")
	try(2, "!goto 100.7 -20 5", "done: Teleported to 100 -20 5", "goto|2|b2|100,-20,5")
	try(2, "!gw alice AK47", "done: Gave Alice ak47_mp", "give|3|c3|ak47_mp")
	try(2, "!gw admin ak47_mp", "done: Gave Admin ak47_mp", "give|2|b2|ak47_mp")
	try(2, `!alert alice Stop | "that"; now`, "done: Alerted Alice", "alert|3|c3|"+`Stop   that now`)
	f.expect(2, "!kill owner", "refused", "higher rank than Owner")
	f.expect(2, "!p2m owner", "refused", "higher rank than Owner")
	f.expect(2, "!g2p admin", "refused", "on yourself")
	f.expect(2, "!goto 1 2", "refused", "Usage: !goto <x> <y> <z>")
	f.expect(2, "!goto NaN 2 3", "refused", "Usage: !goto")
	f.expect(2, "!gw alice ak47;quit", "refused", "Usage: !giveweapon")
	f.expect(3, "!noclip", "refused", "needs the Senior Admin rank")
	f.peer.mu.Lock()
	answers["lock"], answers["noclip"], answers["kill"], answers["give"] = "ok|off", "ok|on", "no|dead", "no|weapon"
	f.peer.mu.Unlock()
	f.expect(2, "!lc alice", "done: Alice can move again", "tellraw 2 Alice can move again")
	f.expect(2, "!noclip", "done: Noclip is on", "Noclip is on")
	f.expect(2, "!kill alice", "refused", "Alice is not alive")
	f.expect(2, "!gw alice nosuchgun", "refused", "could not be given that weapon")
	on = false
	f.expect(2, "!hide", "refused", "not turned on for this server")
}

func TestGameScriptIsSilentInShadowMode(t *testing.T) {
	t.Parallel()
	f := setup(t, true)
	f.Script(func(string) bool { return true })
	if state, sent := f.says(2, "!kill alice"); sent != "" || strings.HasPrefix(state, "done") {
		t.Fatal(state, sent)
	}
}

func TestNewCommandsGiveWayToChosenNames(t *testing.T) {
	v := defaults()
	v.Commands = map[string]Override{"kick": {Name: "kill", Alias: "nc", Rank: definitionRank("kick")}}
	if _, err := compile(v, nil); err == nil {
		t.Fatal("two commands share a word")
	}
	v.giveWay()
	c, err := compile(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	for word, origin := range map[string]string{"kill": "kick", "nc": "kick", "kill2": "kill", "kpl": "kill", "noclip": "noclip", "hide": "hide"} {
		if c.byName[word] == nil || c.byName[word].Origin != origin {
			t.Fatal(word, c.byName[word])
		}
	}
}

func definitionRank(origin string) int {
	for _, d := range definitions {
		if d.Origin == origin {
			return d.Default
		}
	}
	return -1
}
