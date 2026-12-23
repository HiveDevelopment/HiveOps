package iw4madmin

import (
	"slices"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

// How a server was paired, for the preview.
const (
	PairedByOwner   = "chosen"
	PairedByAddress = "same address"
	PairedByName    = "same name"
)

// modes are game mode names that owners put behind a server's name. A name with
// one and the same name without any are the same server.
var modes = strings.Fields("tdm war ffa dm dom sd snd ctf koth hq dd dem sab oneflag gtnw arena")

// nameParts splits a server name into its words and the game modes among them,
// without colours, capitals and punctuation.
func nameParts(name string) (words, mode string) {
	var clean strings.Builder
	runes := []rune(name)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '^' && i+1 < len(runes) && (runes[i+1] >= '0' && runes[i+1] <= '9' || runes[i+1] == ':' || runes[i+1] == ';') {
			i++
			continue
		}
		clean.WriteRune(runes[i])
	}
	var rest, found []string
	for _, word := range strings.FieldsFunc(strings.ToLower(clean.String()), func(r rune) bool { return r < 128 && !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if slices.Contains(modes, word) {
			found = append(found, word)
		} else {
			rest = append(rest, word)
		}
	}
	return strings.Join(rest, " "), strings.Join(found, " ")
}

// sameName finds the one server whose name says it is the same. With several, or
// when both names have a game mode and these differ, nobody can tell.
func sameName(name string, servers []database.Server) string {
	words, mode := nameParts(name)
	if words == "" {
		return ""
	}
	exact, close := []string{}, []string{}
	for _, s := range servers {
		w, m := nameParts(s.Name)
		switch {
		case w != words:
		case m == mode:
			exact = append(exact, s.ID)
		case m == "" || mode == "":
			close = append(close, s.ID)
		}
	}
	if len(exact) == 1 {
		return exact[0]
	}
	if len(exact) == 0 && len(close) == 1 {
		return close[0]
	}
	return ""
}
