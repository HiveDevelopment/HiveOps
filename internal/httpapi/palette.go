package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

const (
	palettePlayers = 8
	paletteOthers  = 4
)

type foundCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// palette holds the best matches of each kind. A kind the reader may not search is
// left out entirely, and one that could not be read is named in Unavailable.
type palette struct {
	Players     []database.FoundName    `json:"players"`
	MorePlayers bool                    `json:"more_players"`
	Servers     []database.FoundServer  `json:"servers"` // published ones only
	Commands    []foundCommand          `json:"commands"`
	Penalties   []database.FoundPenalty `json:"penalties,omitempty"`
	Reports     []database.FoundReport  `json:"reports,omitempty"`
	Chat        []database.ChatMessage  `json:"chat,omitempty"`
	Accounts    []database.User         `json:"accounts,omitempty"`
	Unavailable []string                `json:"unavailable"`
}

func (p *palette) read(kind string, read func() error) {
	if err := read(); err != nil && !slices.Contains(p.Unavailable, kind) {
		p.Unavailable = append(p.Unavailable, kind)
	}
}

func paletteText(w http.ResponseWriter, r *http.Request) (string, bool) {
	text, ok := single(w, r, "q", 128)
	if ok && (utf8.RuneCountInString(text) < 2 || !utf8.ValidString(text)) {
		fail(w, 400, "type at least 2 characters to search")
		return "", false
	}
	return text, ok
}

// publicResults finds only what the community pages already show to everybody.
func (a *API) publicResults(ctx context.Context, text string) palette {
	v := palette{Players: []database.FoundName{}, Servers: []database.FoundServer{}, Commands: []foundCommand{}, Unavailable: []string{}}
	v.read("players", func() error {
		list, err := a.store.PublicPaletteNames(ctx, text, palettePlayers+1)
		v.Players = append(v.Players, list...)
		return err
	})
	v.read("servers", func() (err error) {
		list, err := a.store.PublicPaletteServers(ctx, text, palettePlayers)
		v.Servers = append(v.Servers, list...)
		return err
	})
	v.read("commands", func() error {
		help, _, err := a.publicHelp(ctx)
		v.Commands = matchCommands(help, text)
		return err
	})
	return v
}

func (v *palette) trim() {
	if len(v.Players) > palettePlayers {
		v.Players, v.MorePlayers = v.Players[:palettePlayers], true
	}
}

// matchCommands puts matching names before matching descriptions.
func matchCommands(help chat.Help, text string) []foundCommand {
	text = strings.ToLower(text)
	word := strings.TrimPrefix(text, strings.ToLower(help.Prefix))
	type match struct {
		foundCommand
		order int
	}
	found := []match{}
	for _, c := range help.Commands {
		name, order := strings.ToLower(c.Name), -1
		switch {
		case name == word || c.Alias != "" && strings.ToLower(c.Alias) == word:
			order = 0
		case word != "" && strings.HasPrefix(name, word):
			order = 1
		case word != "" && strings.Contains(name, word):
			order = 2
		case strings.Contains(strings.ToLower(c.Description), text):
			order = 3
		}
		if order >= 0 {
			found = append(found, match{foundCommand{help.Prefix + c.Name, c.Description}, order})
		}
	}
	slices.SortStableFunc(found, func(a, b match) int { return cmp.Compare(a.order, b.order) })
	result := []foundCommand{}
	for _, v := range found[:min(len(found), paletteOthers)] {
		result = append(result, v.foundCommand)
	}
	return result
}

func (a *API) publicSearch(w http.ResponseWriter, r *http.Request) {
	text, ok := paletteText(w, r)
	if !ok {
		return
	}
	v := a.publicResults(r.Context(), text)
	v.trim()
	send(w, 200, v)
}

// staffSearch adds what this account may read to what every visitor can find. Each
// kind needs the same permission as its own page, and every query applies the
// account's current server grants.
func (a *API) staffSearch(w http.ResponseWriter, r *http.Request) {
	text, ok := paletteText(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	u := currentUser(r)
	may := func(permission string) bool { return a.store.Allowed(u.Role, permission) }
	v := palette{Players: []database.FoundName{}, Servers: []database.FoundServer{}, Commands: []foundCommand{}, Unavailable: []string{}}
	if a.config.PublicWeb {
		v = a.publicResults(ctx, text)
	}
	if may("players.read") {
		v.read("players", func() error {
			own, err := a.store.PaletteNames(ctx, u.ID, text, palettePlayers+1)
			// The staff profile replaces the community one of the same player.
			for _, p := range v.Players {
				if !slices.ContainsFunc(own, func(o database.FoundName) bool { return o.ID == p.ID }) {
					own = append(own, p)
				}
			}
			v.Players = append([]database.FoundName{}, own...)
			return err
		})
	}
	v.trim()
	if a.chat != nil {
		v.read("commands", func() error {
			help, _, err := a.staffHelp(ctx, u.ID)
			if err == nil {
				v.Commands = matchCommands(help, text)
			}
			return err
		})
	}
	if may("penalties.read") {
		v.read("penalties", func() (err error) {
			v.Penalties, err = a.store.PalettePenalties(ctx, u, text, paletteOthers)
			return
		})
	}
	if may("reports.read") {
		v.read("reports", func() (err error) {
			v.Reports, err = a.store.PaletteReports(ctx, u.ID, text, paletteOthers)
			return
		})
	}
	if may("chat.read") && len(strings.Fields(text)) <= 8 {
		v.read("chat", func() error {
			page, err := a.store.SearchChat(ctx, u.ID, database.ChatFilter{Text: text}, 1, paletteOthers)
			v.Chat = page.Items
			return err
		})
	}
	if may("staff.manage") {
		v.read("accounts", func() (err error) {
			v.Accounts, err = a.store.PaletteAccounts(ctx, u.ID, text, paletteOthers)
			return
		})
	}
	send(w, 200, v)
}
