package roster

import (
	"encoding/json"
	"strings"
	"testing"
)

const fixtureStatus = "map: mp_rust\nnum score ping guid name lastmsg address qport rate\n--- ----- ---- ---- ---- ------- ------- ----- ----\n0 -10 45 abc12345 ^2Same Name 0 192.0.2.1:28960 1 25000\n1 200 CNCT bot1 Same Name 0 loopback 2 25000\n"

func TestStatusProjectionAndMissingPing(t *testing.T) {
	name, players, err := ParseStatus(fixtureStatus)
	if err != nil || name != "mp_rust" || len(players) != 2 || players[0].Name != "Same Name" || players[0].Score != -10 || players[1].Ping != nil {
		t.Fatal(name, players, err)
	}
	encoded, _ := json.Marshal(players)
	for _, private := range []string{"abc12345", "192.0.2.1", "GUID", "guid"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("private status field leaked")
		}
	}
}
func TestMalformedStatusFailsClosed(t *testing.T) {
	for _, text := range []string{"", strings.Replace(fixtureStatus, "map: mp_rust\n", "", 1), fixtureStatus + "2 truncated row", fixtureStatus + "0 1 1 newguid Name 0 unknown 0 0\n", strings.Replace(fixtureStatus, "200 CNCT", "99999999999999 CNCT", 1), strings.Repeat("a", 65537)} {
		if _, _, err := ParseStatus(text); err == nil {
			t.Fatal("malformed or partial roster accepted")
		}
	}
	_, players, err := ParseStatus("map: mp_rust\nnum score ping guid name lastmsg address qport rate\n")
	if err != nil || len(players) != 0 {
		t.Fatal("valid empty roster rejected")
	}
}
func FuzzStatus(f *testing.F) {
	f.Add(fixtureStatus)
	f.Add("map: mp_rust\n")
	f.Fuzz(func(t *testing.T, s string) {
		_, players, err := ParseStatus(s)
		if err == nil && len(players) > 64 {
			t.Fatal("unbounded roster")
		}
	})
}
