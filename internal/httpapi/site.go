package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

// siteLook is what a visitor needs before the first page can be drawn.
func (a *API) siteLook(w http.ResponseWriter, _ *http.Request) {
	if a.site == nil {
		send(w, 200, map[string]any{"name": "", "title": "", "tagline": "", "preset": "hive", "accent": "", "mode": "dark", "lock_theme": false, "festive": "", "language": "en", "about": false, "pictures": false, "logo": "", "icon": ""})
		return
	}
	v := a.site.Settings()
	send(w, 200, map[string]any{"name": v.Name, "title": v.Title, "tagline": v.Tagline, "preset": v.Preset, "accent": v.Accent, "mode": v.Mode, "lock_theme": v.LockTheme, "festive": v.FestiveNow(time.Now()), "language": v.Language, "about": v.About && a.config.PublicWeb, "pictures": v.Pictures, "logo": a.imageURL("logo"), "icon": a.imageURL("icon")})
}

func (a *API) imageURL(kind string) string {
	v, ok := a.site.Image(kind)
	if !ok {
		return ""
	}
	return "/api/site/images/" + kind + "?v=" + v.Version
}

// siteImage needs no sign-in, because the login page shows the logo too.
func (a *API) siteImage(w http.ResponseWriter, r *http.Request) {
	var v site.Image
	ok := false
	if a.site != nil {
		v, ok = a.site.Image(r.PathValue("kind"))
	}
	if !ok {
		fail(w, 404, "picture not found")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if r.URL.Query().Get("v") == v.Version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	_, _ = w.Write(v.Data)
}

func (a *API) saveSiteImage(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "image/png" {
		fail(w, 415, "image/png required")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, site.MaxImageBytes))
	if err != nil {
		fail(w, 413, "the picture is too large")
		return
	}
	if len(data) == 0 {
		fail(w, 400, "the picture is empty")
		return
	}
	a.replaceSiteImage(w, r, data)
}

func (a *API) deleteSiteImage(w http.ResponseWriter, r *http.Request) { a.replaceSiteImage(w, r, nil) }

func (a *API) replaceSiteImage(w http.ResponseWriter, r *http.Request, data []byte) {
	if err := a.site.SaveImage(r.Context(), currentUser(r).ID, r.PathValue("kind"), data); err != nil {
		siteFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) publicAbout(w http.ResponseWriter, r *http.Request) {
	if a.site == nil || !a.site.Settings().About {
		fail(w, 404, "there is no about page")
		return
	}
	v := a.site.Settings()
	type rules struct {
		Server string   `json:"server"` // empty for every server
		Rules  []string `json:"rules"`
	}
	result := struct {
		Description string                 `json:"description"`
		Links       []site.Link            `json:"links"`
		Rules       []rules                `json:"rules"`
		Staff       []database.StaffMember `json:"staff"`
	}{v.Description, v.Links, []rules{}, []database.StaffMember{}}
	if v.ShowRules && a.chat != nil {
		servers, err := a.store.PublicServers(r.Context())
		if err != nil {
			fail(w, 503, "the about page is unavailable")
			return
		}
		published := map[string]bool{}
		for _, server := range servers {
			published[server.ID] = true
		}
		all := a.chat.Reasons(published)
		if len(all.Rules) > 0 {
			result.Rules = append(result.Rules, rules{"", all.Rules})
		}
		for _, server := range servers {
			if own := all.Servers[server.ID]; len(own) > 0 {
				result.Rules = append(result.Rules, rules{server.Name, own})
			}
		}
	}
	if v.PublicStaff {
		staff, err := a.store.PublicStaff(r.Context())
		if err != nil {
			fail(w, 503, "the about page is unavailable")
			return
		}
		result.Staff = staff
	}
	send(w, 200, result)
}

var bannerFile = regexp.MustCompile(`^([A-Za-z0-9_-]{1,64})\.svg$`)

// banner is an image other websites can show. It holds only what the public
// server list shows already.
func (a *API) banner(w http.ResponseWriter, r *http.Request) {
	m := bannerFile.FindStringSubmatch(r.PathValue("file"))
	if a.site == nil || !a.site.Settings().Banners || m == nil {
		fail(w, 404, "banner not found")
		return
	}
	policy, err := a.store.Publication(r.Context(), m[1])
	if err != nil || !policy.Published {
		fail(w, 404, "banner not found")
		return
	}
	server, err := a.store.Server(r.Context(), m[1])
	if err != nil {
		fail(w, 404, "banner not found")
		return
	}
	state := monitor.State{}
	if a.monitor != nil {
		state = a.monitor.Snapshot()[server.ID]
	}
	v := publicServerState(server.ID, server.Name, server.Game, state, time.Now())
	b := site.Banner{Name: v.Name, Game: "IW4x", Map: strings.TrimPrefix(v.Map, "mp_"), Mode: v.GameType, Online: v.Status == "online", Accent: a.site.Settings().Accent}
	b.Status = map[string]string{"online": "Online", "unreachable": "Offline", "stale": "Status unknown", "not_checked": "Status unknown"}[v.Status]
	if v.Clients != nil && v.Capacity != nil {
		b.Players = fmt.Sprintf("%d / %d", *v.Clients, *v.Capacity)
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	_, _ = w.Write(b.SVG())
}

func siteFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, site.ErrSettings), errors.Is(err, config.ErrEdit), errors.Is(err, database.ErrTagInput):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "permission denied")
	default:
		messageFailure(w, err)
	}
}

func (a *API) siteSettings(w http.ResponseWriter, r *http.Request) {
	tags, err := a.store.Tags(r.Context(), true)
	if err != nil {
		siteFailure(w, err)
		return
	}
	send(w, 200, map[string]any{"settings": a.site.Settings(), "presets": site.Presets, "seasons": site.Seasons, "languages": lang.Codes, "choices": security.Choices, "tags": tags, "update": a.site.LastUpdate(), "two_factor_available": a.vault != nil})
}

func (a *API) saveSiteSettings(w http.ResponseWriter, r *http.Request) {
	var input site.Settings
	if !decodeLimit(w, r, &input, 64<<10) {
		return
	}
	u := currentUser(r)
	if input.RequireTwoFactor && !a.site.Settings().RequireTwoFactor {
		v, err := a.store.TwoFactor(r.Context(), u.ID)
		if err != nil {
			siteFailure(w, err)
			return
		}
		if a.vault == nil || !v.On() {
			fail(w, 409, "turn on two-factor login for your own account first, so you cannot lock yourself out")
			return
		}
	}
	if err := a.site.Save(r.Context(), u.ID, input); err != nil {
		siteFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) checkUpdate(w http.ResponseWriter, r *http.Request) {
	send(w, 200, a.site.CheckUpdate(r.Context()))
}

// Host settings live in the application file, so they apply after a restart.

func (a *API) hostSettings(w http.ResponseWriter, r *http.Request) {
	result := map[string]any{"available": false, "options": []config.Option{}, "can_restart": a.restart != nil, "https": a.config.TLSCert != "", "shadow": a.config.Shadow, "your_address": ""}
	if address := clientAddress(r, a.config.TrustedProxies); address.IsValid() {
		result["your_address"] = address.String()
	}
	if a.config.File != "" {
		options, err := config.ReadOptions(a.config.File)
		if err != nil {
			fail(w, 503, "the settings file cannot be read; check it on the host")
			return
		}
		result["available"], result["options"] = true, options
	}
	send(w, 200, result)
}

func (a *API) saveHostSettings(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Changes map[string]json.RawMessage `json:"changes"`
	}
	if !decodeLimit(w, r, &input, 32<<10) {
		return
	}
	if a.config.File == "" {
		fail(w, 409, "HiveOps was started without a settings file, so its options are set on the host")
		return
	}
	if len(input.Changes) == 0 {
		fail(w, 400, "nothing was changed")
		return
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	u := currentUser(r)
	err := config.SaveOptions(a.config.File, input.Changes, func(c config.Config) error {
		if !admitted(c, r) {
			return fmt.Errorf("%w: your own address is not on that list, so you would lock yourself out", config.ErrEdit)
		}
		// Recorded before the file changes, so no change goes unrecorded.
		return a.store.AuditOwner(r.Context(), u.ID, "host.settings", "host")
	})
	if err != nil {
		siteFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) restartNow(w http.ResponseWriter, r *http.Request) {
	if a.restart == nil {
		fail(w, 503, "HiveOps cannot restart itself here")
		return
	}
	// A broken file must not turn a restart into an outage.
	if a.config.File != "" {
		if _, err := config.LoadFile(a.config.File); err != nil {
			fail(w, 409, "the settings file has a problem, so HiveOps keeps running: "+err.Error())
			return
		}
	}
	if err := a.store.AuditOwner(r.Context(), currentUser(r).ID, "host.restart", "host"); err != nil {
		siteFailure(w, err)
		return
	}
	w.WriteHeader(202)
	a.restart()
}
