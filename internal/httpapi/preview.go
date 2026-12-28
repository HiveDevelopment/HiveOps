package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/card"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/roster"
	"github.com/HiveSoftware/HiveOps/internal/site"
	"github.com/HiveSoftware/HiveOps/web"
)

// Chat programs and search engines read the title, description and picture of a page
// from the document itself, without running the website. So the server fills them in,
// always as a visitor without an account would see the page.

type preview struct {
	title, text string
	path        string // the one address of this page, where several show the same
	mapName     string
	kind        string
	hidden      bool // not for search engines
	missing     bool

	// Only on the picture.
	kicker string
	facts  []card.Fact
	rows   []card.Fact
}

var previewTexts = map[string]map[string]string{
	"de": {
		"Game servers": "Spielserver", "Players": "Spieler", "Leaderboard": "Bestenliste", "Chat commands": "Chat-Befehle", "About": "Über uns", "Kills": "Kills", "Deaths": "Tode",
		"Game servers, players and statistics.":           "Spielserver, Spieler und Statistiken.",
		"Find a player and see their statistics.":         "Finde einen Spieler und sieh dir die Statistiken an.",
		"The players with the most kills.":                "Die Spieler mit den meisten Kills.",
		"Most kills: %s":                                  "Meiste Kills: %s",
		"The commands for the game chat.":                 "Die Befehle für den Spielchat.",
		"%d kills · %d deaths · K/D %.2f":                 "%d Kills · %d Tode · K/D %.2f",
		"Player profile":                                  "Spielerprofil",
		"%s live":                                         "%s live",
		"Watch the current match in 3D.":                  "Sieh dir das laufende Match in 3D an.",
		"The current match, players and latest activity.": "Das laufende Match, die Spieler und was gerade los ist.",
	},
	"es": {
		"Game servers": "Servidores de juego", "Players": "Jugadores", "Leaderboard": "Clasificación", "Chat commands": "Comandos del chat", "About": "Acerca de", "Kills": "Bajas", "Deaths": "Muertes",
		"Game servers, players and statistics.":           "Servidores de juego, jugadores y estadísticas.",
		"Find a player and see their statistics.":         "Busca a un jugador y mira sus estadísticas.",
		"The players with the most kills.":                "Los jugadores con más bajas.",
		"Most kills: %s":                                  "Más bajas: %s",
		"The commands for the game chat.":                 "Los comandos para el chat del juego.",
		"%d kills · %d deaths · K/D %.2f":                 "%d bajas · %d muertes · K/D %.2f",
		"Player profile":                                  "Perfil de jugador",
		"%s live":                                         "%s en directo",
		"Watch the current match in 3D.":                  "Mira la partida actual en 3D.",
		"The current match, players and latest activity.": "La partida actual, los jugadores y la actividad reciente.",
	},
	"fr": {
		"Game servers": "Serveurs de jeu", "Players": "Joueurs", "Leaderboard": "Classement", "Chat commands": "Commandes du chat", "About": "À propos", "Kills": "Éliminations", "Deaths": "Morts",
		"Game servers, players and statistics.":           "Serveurs de jeu, joueurs et statistiques.",
		"Find a player and see their statistics.":         "Trouve un joueur et vois ses statistiques.",
		"The players with the most kills.":                "Les joueurs avec le plus d'éliminations.",
		"Most kills: %s":                                  "Le plus d'éliminations : %s",
		"The commands for the game chat.":                 "Les commandes pour le chat du jeu.",
		"%d kills · %d deaths · K/D %.2f":                 "%d éliminations · %d morts · K/D %.2f",
		"Player profile":                                  "Profil du joueur",
		"%s live":                                         "%s en direct",
		"Watch the current match in 3D.":                  "Regarde la partie en cours en 3D.",
		"The current match, players and latest activity.": "La partie en cours, les joueurs et l'activité récente.",
	},
}

func (a *API) siteSettingsOrNone() site.Settings {
	if a.site == nil {
		return site.Settings{Language: "en", Preset: "hive"}
	}
	return a.site.Settings()
}

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]{1,255}$`)

// origin is how the reader reached the website, or empty. A proxy in front says
// whether that was over HTTPS. Whoever makes it up only changes their own answer.
func (a *API) origin(r *http.Request) string {
	if !hostPattern.MatchString(r.Host) {
		return ""
	}
	if r.TLS != nil || a.config.SecureCookies || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// website answers the addresses of pages with the document that draws them, and
// everything else as a file.
func (a *API) website(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead || !web.IsPage(r.URL.Path) {
			files.ServeHTTP(w, r)
			return
		}
		v := a.previewOf(r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if v.hidden || v.missing {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
		if v.missing {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte(a.document(r, v)))
	})
}

func (a *API) document(r *http.Request, v preview) string {
	settings, origin := a.siteSettingsOrNone(), a.origin(r)
	name := settings.Name
	if name == "" {
		name = "HiveOps"
	}
	siteName := siteTitle(settings)
	full, title := siteName, v.title
	if title == "" {
		title = siteName
		if v.text != "" && settings.Title == "" {
			full += " · " + previewText(settings.Language, "Game servers")
		}
	} else {
		full = title + " · " + siteName
	}
	head := web.Index.Head
	if a.site != nil {
		if icon := a.imageURL("icon"); icon != "" {
			head = strings.ReplaceAll(head, "/branding/hive-icon.png", html.EscapeString(icon))
		}
	}
	head = strings.Replace(head, `content="#ff9f24"`, `content="`+html.EscapeString(settings.Colour())+`"`, 1)
	head = strings.Replace(head, `name="application-name" content="HiveOps"`, `name="application-name" content="`+html.EscapeString(name)+`"`, 1)

	var b strings.Builder
	b.WriteString(web.Index.Before + `<html lang="` + html.EscapeString(settings.Language) + `">` + head)
	b.WriteString("<title>" + html.EscapeString(full) + "</title>")
	meta := func(attribute, key, value string) {
		if value != "" {
			b.WriteString(`<meta ` + attribute + `="` + key + `" content="` + html.EscapeString(value) + `"/>`)
		}
	}
	if v.hidden || v.missing {
		meta("name", "robots", "noindex")
	}
	if v.text != "" {
		meta("name", "description", v.text)
		meta("property", "og:title", title)
		meta("property", "og:description", v.text)
		if title != siteName {
			meta("property", "og:site_name", siteName)
		}
		kind := v.kind
		if kind == "" {
			kind = "website"
		}
		meta("property", "og:type", kind)
		kindOfCard := "summary"
		if origin != "" {
			b.WriteString(`<link rel="canonical" href="` + html.EscapeString(origin+v.path) + `"/>`)
			meta("property", "og:url", origin+v.path)
			if !v.missing && !v.hidden {
				meta("property", "og:image", origin+a.cardURL(v))
				meta("property", "og:image:width", strconv.Itoa(card.Width))
				meta("property", "og:image:height", strconv.Itoa(card.Height))
				kindOfCard = "summary_large_image"
			}
		}
		meta("name", "twitter:card", kindOfCard)
	}
	b.WriteString(web.Index.After)
	return b.String()
}

func previewText(language, english string, args ...any) string {
	if text, ok := previewTexts[language][english]; ok {
		english = text
	}
	if len(args) == 0 {
		return english
	}
	return fmt.Sprintf(english, args...)
}

// previewOf never fails: what cannot be read in time is left out.
func (a *API) previewOf(r *http.Request) preview {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if !a.config.PublicWeb || parts[0] == "admin" || parts[0] == "login" {
		return preview{hidden: true}
	}
	settings := a.siteSettingsOrNone()
	t := func(english string, args ...any) string { return previewText(settings.Language, english, args...) }
	home := preview{text: settings.Tagline, path: "/"}
	if home.text == "" {
		home.text = t("Game servers, players and statistics.")
	}
	release, free := a.takePublic()
	if free {
		defer release()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
	defer cancel()
	query := r.URL.Query()
	// Each page of a list is an address of its own, but a search is not worth finding.
	list := func(v preview) preview {
		if page := query.Get("page"); page != "1" && pageDigits.MatchString(page) {
			v.path += "?page=" + page
		}
		v.hidden = query.Get("q") != ""
		return v
	}
	switch parts[0] {
	case "", "servers":
		if len(parts) > 1 {
			return a.previewServerPage(ctx, parts, settings.Language, free)
		}
		if !free {
			return home
		}
		if id := query.Get("server"); id != "" {
			if server, ok := a.previewServer(ctx, id); ok {
				home.title, home.mapName, home.path = server.Name, a.mapPicture(server.Map), "/servers/"+url.PathEscape(server.ID)
			}
			return home
		}
		home.mapName = a.anyMap(ctx)
		return list(home)
	case "players":
		if len(parts) > 1 {
			return a.previewPlayer(ctx, parts, settings.Language, free)
		}
		return list(preview{title: t("Players"), text: t("Find a player and see their statistics."), path: "/players"})
	case "leaderboard":
		return a.previewBoard(ctx, parts, settings.Language, free)
	case "commands":
		return preview{title: t("Chat commands"), text: t("The commands for the game chat."), path: "/commands"}
	case "about":
		if !settings.About {
			return home // the website shows the servers there
		}
		text, _, _ := strings.Cut(settings.Description, "\n")
		if text == "" {
			text = home.text
		}
		return preview{title: t("About"), text: short(text, 300), path: "/about"}
	case "live": // the address of a match before servers had a page
		return a.previewServerPage(ctx, parts, settings.Language, free)
	}
	return home
}

func (a *API) previewServerPage(ctx context.Context, parts []string, language string, free bool) preview {
	if len(parts) < 2 {
		return preview{text: previewText(language, "Game servers, players and statistics."), path: "/servers", missing: true}
	}
	v := preview{text: previewText(language, "The current match, players and latest activity."), path: "/servers/" + url.PathEscape(parts[1])}
	if !free {
		return v
	}
	policy, err := a.store.Publication(ctx, parts[1])
	if err != nil || !policy.Published {
		v.missing = err == nil || errors.Is(err, sql.ErrNoRows)
		return v
	}
	server, ok := a.previewServer(ctx, parts[1])
	if !ok {
		return v
	}
	v.title, v.mapName, v.kicker = server.Name, a.mapPicture(server.Map), previewText(language, "Game servers")
	if info, ok := web.MapInfo(v.mapName); ok {
		v.kicker = info.Name
	}
	if a.showsLive(policy.Published, policy.Roster, server.ID) && (len(parts) == 2 || parts[2] == "live") {
		v.title, v.text = previewText(language, "%s live", server.Name), previewText(language, "Watch the current match in 3D.")
	}
	return v
}

func (a *API) previewPlayer(ctx context.Context, parts []string, language string, free bool) preview {
	id := parts[1]
	v := preview{title: previewText(language, "Player profile"), text: previewText(language, "Find a player and see their statistics."), path: "/players/" + id, kind: "profile"}
	if !publicPlayerID.MatchString(id) {
		v.missing, v.path = true, "/players"
		return v
	}
	if !free {
		return v
	}
	player, err := a.store.PublicPlayer(ctx, id)
	if err != nil {
		v.missing = errors.Is(err, sql.ErrNoRows)
		return v
	}
	v.title = short(plainName(player.Name), 80)
	v.text = previewText(language, "Player profile")
	v.kicker = v.text
	if a.pluginPreview(ctx, plugin.PagePlayerStats, id, strings.Join(parts[2:], "/"), language, &v) {
		return v
	}
	if stats, err := a.store.PlayerStats(ctx, database.StatScope{}, id); err == nil && stats.Found {
		v.text = previewText(language, "%d kills · %d deaths · K/D %.2f", stats.Kills, stats.Deaths, stats.KD)
		v.facts = []card.Fact{{Label: previewText(language, "Kills"), Value: strconv.FormatInt(stats.Kills, 10)}, {Label: previewText(language, "Deaths"), Value: strconv.FormatInt(stats.Deaths, 10)}, {Label: "K/D", Value: strconv.FormatFloat(stats.KD, 'f', 2, 64)}}
	}
	return v
}

func (a *API) previewBoard(ctx context.Context, parts []string, language string, free bool) preview {
	v := preview{title: previewText(language, "Leaderboard"), text: previewText(language, "The players with the most kills."), path: "/leaderboard"}
	if !free {
		return v
	}
	part := strings.Join(parts[1:], "/")
	if part != "hiveops" { // that part is always the leaderboard of HiveOps itself
		own := v
		own.path = strings.TrimSuffix("/leaderboard/"+part, "/")
		if a.pluginPreview(ctx, plugin.PageLeaderboard, "", part, language, &own) {
			return own
		}
	}
	page, err := a.store.Leaderboard(ctx, database.StatScope{}, "kills", false, "", 1, 3)
	if err != nil || len(page.Items) == 0 {
		return v
	}
	names := []string{}
	for _, row := range page.Items {
		name := short(plainName(row.Name), 60)
		names = append(names, name)
		v.rows = append(v.rows, card.Fact{Label: name, Value: strconv.FormatInt(row.Kills, 10)})
	}
	v.kicker = previewText(language, "Kills")
	v.text = previewText(language, "Most kills: %s", strings.Join(names, ", "))
	return v
}

// pluginPreview asks the plugin that stands in for a page. It gets only the servers
// that show their players to everybody.
func (a *API) pluginPreview(ctx context.Context, page, player, part, language string, v *preview) bool {
	if a.plugins == nil || !a.plugins.Replacing() {
		return false
	}
	servers, err := a.store.StatServers(ctx, database.StatScope{})
	if err != nil {
		return false
	}
	owner, ok := a.plugins.Pages(servers)[page]
	if !ok {
		return false
	}
	answer, err := a.plugins.Data(ctx, owner.ID, plugin.Request{Path: plugin.PreviewPath, Public: true, Servers: servers,
		Query: url.Values{"page": {page}, "player": {player}, "part": {part}, "language": {language}}})
	if err != nil {
		return false
	}
	data, err := json.Marshal(answer)
	var p plugin.Preview
	if err != nil || json.Unmarshal(data, &p) != nil || p.Title == "" || p.Description == "" {
		return false
	}
	v.title, v.text, v.mapName = short(plainName(p.Title), 100), short(plainName(p.Description), 300), a.mapPicture(p.Map)
	v.kicker, v.facts, v.rows = short(plainName(p.Kicker), 80), pluginFacts(p.Facts, 4), pluginFacts(p.Rows, 3)
	return true
}

var colourCode = regexp.MustCompile(`\^[0-9:;]`)

// plainName leaves out the same as cleanName of the website.
func plainName(name string) string {
	return roster.PlainText(colourCode.ReplaceAllString(name, ""))
}

func short(text string, most int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= most {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:most-1])) + "…"
}

func (a *API) mapPicture(name string) string {
	if _, bundled := web.MapInfo(name); safeMapName.MatchString(name) && bundled {
		return name
	}
	return ""
}

func (a *API) previewServer(ctx context.Context, id string) (publicServer, bool) {
	servers, err := a.store.PublicServers(ctx)
	if err != nil {
		return publicServer{}, false
	}
	for _, v := range servers {
		if v.ID == id {
			return a.publicState(v), true
		}
	}
	return publicServer{}, false
}

func (a *API) publicState(v database.PublishedServer) publicServer {
	state := monitor.State{}
	if a.monitor != nil {
		state = a.monitor.Snapshot()[v.ID]
	}
	return publicServerState(v.ID, short(plainName(v.Name), 80), v.Game, state, time.Now())
}

func (a *API) anyMap(ctx context.Context) string {
	servers, err := a.store.PublicServers(ctx)
	if err != nil || a.monitor == nil {
		return ""
	}
	for _, v := range servers {
		if name := a.mapPicture(a.publicState(v).Map); name != "" {
			return name
		}
	}
	return ""
}

func (a *API) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	origin := a.origin(r)
	switch {
	case !a.config.PublicWeb:
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	case origin == "":
		_, _ = w.Write([]byte("User-agent: *\nDisallow:\n"))
	default:
		// Staff pages say themselves that they are not to be listed, which only
		// works while they may be read.
		_, _ = w.Write([]byte("User-agent: *\nDisallow:\n\nSitemap: " + origin + "/sitemap.xml\n"))
	}
}

func (a *API) sitemap(w http.ResponseWriter, r *http.Request) {
	origin := a.origin(r)
	if !a.config.PublicWeb || origin == "" {
		http.NotFound(w, r)
		return
	}
	pages := []string{"/", "/players", "/leaderboard", "/commands"}
	if a.siteSettingsOrNone().About {
		pages = append(pages, "/about")
	}
	if release, ok := a.takePublic(); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		servers, err := a.store.PublicServers(ctx)
		cancel()
		release()
		for _, server := range servers {
			if err == nil {
				pages = append(pages, "/servers/"+url.PathEscape(server.ID))
			}
		}
	}
	var b strings.Builder
	b.WriteString(xml.Header + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, page := range pages {
		b.WriteString("<url><loc>" + html.EscapeString(origin+page) + "</loc></url>")
	}
	b.WriteString("</urlset>\n")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}
