package iw4madmin

import (
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func TestServersPairByName(t *testing.T) {
	servers := []database.Server{
		{ID: "maps", Name: "HIVE Best Maps", Address: "10.0.0.9", Port: 1, Game: "iw4x"},
		{ID: "maps2", Name: "HIVE Best Maps 2", Address: "10.0.0.9", Port: 2, Game: "iw4x"},
		{ID: "tdm", Name: "Arena Town TDM", Address: "10.0.0.9", Port: 3, Game: "iw4x"},
		{ID: "ffa", Name: "Arena Town FFA", Address: "10.0.0.9", Port: 4, Game: "iw4x"},
		{ID: "rust", Name: "Rust TDM", Address: "10.0.0.9", Port: 5, Game: "iw4x"},
		{ID: "twin1", Name: "Twin", Address: "10.0.0.9", Port: 6, Game: "iw4x"},
		{ID: "twin2", Name: "twin", Address: "10.0.0.9", Port: 7, Game: "iw4x"},
		{ID: "other", Name: "Other Game", Address: "10.0.0.9", Port: 8, Game: "iw5"},
	}
	for name, want := range map[string]string{
		"[^:HIVE^7] - BEST MAPS - [^:TDM^7]":   "maps",
		"[^:HIVE^7] - BEST MAPS 2 - [^:TDM^7]": "maps2",
		"HIVE Best Maps 3":                     "",
		"HIVE Best":                            "",
		"^1Arena ^2Town | FFA":                 "ffa",
		"Rust":                                 "rust",
		"Rust FFA":                             "",
		"Twin":                                 "",
		"Other Game":                           "",
		"^7 - ":                                "",
		"TDM":                                  "",
	} {
		v := Snapshot{Servers: []Server{{ID: 1, Name: name, Endpoint: "127.0.0.1:9", Game: gameIW4}}}
		pairs, how, err := v.Match(servers, nil)
		if err != nil || pairs[1] != want || want != "" && how[1] != PairedByName {
			t.Errorf("%q: got %q (%s), want %q, %v", name, pairs[1], how[1], want, err)
		}
	}
	// An equal address and the owner's choice both win over a name.
	v := Snapshot{Servers: []Server{{ID: 1, Name: "Rust", Endpoint: "10.0.0.9:1", Game: gameIW4}, {ID: 2, Name: "Rust", Endpoint: "x", Game: gameIW4}}}
	pairs, how, err := v.Match(servers, Mapping{2: "ffa"})
	if err != nil || pairs[1] != "maps" || how[1] != PairedByAddress || pairs[2] != "ffa" || how[2] != PairedByOwner {
		t.Fatal(pairs, how, err)
	}
}
