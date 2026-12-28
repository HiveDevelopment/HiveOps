package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/roster"
	"github.com/HiveSoftware/HiveOps/web"
)

func (a *API) publicCapabilities(w http.ResponseWriter, r *http.Request) {
	pages := map[string]plugin.Page{}
	if a.config.PublicWeb {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		pages = a.pluginPages(ctx, "")
	}
	send(w, 200, map[string]any{"enabled": a.config.PublicWeb, "pages": pages})
}

// takePublic limits the work that visitors without an account can cause.
func (a *API) takePublic() (release func(), ok bool) {
	a.publicMu.Lock()
	now := time.Now()
	if now.Sub(a.publicWindow) >= time.Second {
		a.publicWindow = now
		a.publicRequests = 0
	}
	a.publicRequests++
	limited := a.publicRequests > 120
	a.publicMu.Unlock()
	if limited {
		return nil, false
	}
	select {
	case a.publicSlots <- struct{}{}:
		return func() { <-a.publicSlots }, true
	default:
		return nil, false
	}
}

func (a *API) public(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.config.PublicWeb {
			fail(w, 404, "public webfront is disabled")
			return
		}
		release, ok := a.takePublic()
		if !ok {
			w.Header().Set("Retry-After", "1")
			fail(w, 429, "public service busy; retry shortly")
			return
		}
		defer release()
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

type publicServer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Game      string `json:"game"`
	Status    string `json:"status"`
	CheckedAt int64  `json:"checked_at"`
	Map       string `json:"map,omitempty"`
	GameType  string `json:"game_type,omitempty"`
	Clients   *int   `json:"clients,omitempty"`
	Capacity  *int   `json:"capacity,omitempty"`
	JoinURL   string `json:"join_url,omitempty"`
	BannerURL string `json:"banner_url,omitempty"`
	Live      bool   `json:"live,omitempty"` // whether its match can be watched
}

func publicServerState(id, name, game string, state monitor.State, now time.Time) publicServer {
	v := publicServer{ID: id, Name: name, Game: game, Status: "not_checked", CheckedAt: state.CheckedAt}
	if state.CheckedAt == 0 {
		return v
	}
	if now.Unix()-state.CheckedAt > 90 || state.CheckedAt > now.Unix()+5 {
		v.Status = "stale"
		return v
	}
	if state.Status != "online" {
		v.Status = "unreachable"
		return v
	}
	v.Status = "online"
	v.Map = state.Info["mapname"]
	v.GameType = state.Info["gametype"]
	number := func(key string) *int {
		n, err := strconv.Atoi(state.Info[key])
		if err != nil || n < 0 || n > 1024 {
			return nil
		}
		return &n
	}
	v.Clients = number("clients")
	v.Capacity = number("sv_maxclients")
	if v.Clients != nil && v.Capacity != nil && *v.Clients > *v.Capacity {
		v.Clients = nil
	}
	return v
}
func (a *API) publicServers(w http.ResponseWriter, r *http.Request) {
	page, size, paged, ok := publicPageRequest(w, r, 5, 25)
	if !ok {
		return
	}
	var servers []database.PublishedServer
	var envelope database.DirectoryPage[database.PublishedServer]
	var err error
	if paged {
		envelope, err = a.store.PublicServerPage(r.Context(), page, size)
		servers = envelope.Items
	} else {
		servers, err = a.store.PublicServers(r.Context())
	}
	if err != nil {
		fail(w, 503, "server directory unavailable")
		return
	}
	states := map[string]monitor.State{}
	if a.monitor != nil {
		states = a.monitor.Snapshot()
	}
	result := make([]publicServer, 0, len(servers))
	now := time.Now()
	for _, server := range servers {
		v := publicServerState(server.ID, server.Name, server.Game, states[server.ID], now)
		if server.Join {
			v.JoinURL = joinURL(server.Address, server.Port)
		}
		v.BannerURL = a.bannerURL(v.Map)
		if a.script != nil && a.script.PublicLive(server.ID) {
			policy, err := a.store.Publication(r.Context(), server.ID)
			v.Live = err == nil && a.showsLive(policy.Published, policy.Roster, server.ID)
		}
		result = append(result, v)
	}
	if paged {
		send(w, 200, database.DirectoryPage[publicServer]{Items: result, Page: envelope.Page, PageSize: envelope.PageSize, Total: envelope.Total, TotalPages: envelope.TotalPages, HasNext: envelope.HasNext})
	} else {
		send(w, 200, result)
	}
}

var safeJoinHost = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func joinURL(host string, port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil && !safeJoinHost.MatchString(host) {
		return ""
	}
	return "iw4x://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (a *API) bannerURL(name string) string {
	if _, bundled := web.MapInfo(name); (a.config.MapAssetsDir != "" || bundled) && safeMapName.MatchString(name) {
		return "/api/public/maps/" + name
	}
	return ""
}

func (a *API) publicServerDetails(w http.ResponseWriter, r *http.Request) {
	policy, policyErr := a.store.Publication(r.Context(), r.PathValue("id"))
	if errors.Is(policyErr, sql.ErrNoRows) || (policyErr == nil && !policy.Published) {
		fail(w, 404, "server not found")
		return
	}
	if policyErr != nil {
		fail(w, 503, "server unavailable")
		return
	}

	server, err := a.store.Server(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "server not found")
		return
	}
	if err != nil {
		fail(w, 503, "server unavailable")
		return
	}
	history, err := a.store.Population(r.Context(), server.ID, time.Now().Add(-24*time.Hour).UnixMilli())
	if err != nil {
		fail(w, 503, "population history unavailable")
		return
	}
	activity, err := a.store.CommunityActivity(r.Context(), server.ID, a.config.PublicChat && policy.Chat)
	if err != nil {
		fail(w, 503, "community activity unavailable")
		return
	}
	state := monitor.State{}
	if a.monitor != nil {
		state = a.monitor.Snapshot()[server.ID]
	}
	view := publicServerState(server.ID, server.Name, server.Game, state, time.Now())
	view.BannerURL = a.bannerURL(view.Map)
	view.Live = a.showsLive(policy.Published, policy.Roster, server.ID)
	if policy.Join {
		view.JoinURL = joinURL(server.Address, server.Port)
	}
	current := roster.Snapshot{Status: "disabled", Players: []roster.Player{}}
	if a.roster != nil && policy.Roster {
		current = a.roster.Public(r.Context(), server)
	}
	if a.monitor != nil && current.Status == "ready" {
		if state.Status != "online" || state.Info["mapname"] != current.Map {
			current = roster.Snapshot{Status: "waiting", Players: []roster.Player{}}
		}
	}
	current.Players = append([]roster.Player{}, current.Players...)
	allowedProfiles := map[string]bool{}
	if policy.Profiles {
		ids := make([]string, 0, len(activity)+len(current.Players))
		for _, event := range activity {
			if event.PlayerID != "" {
				ids = append(ids, event.PlayerID)
			}
		}
		for _, player := range current.Players {
			if player.ProfileID != "" {
				ids = append(ids, player.ProfileID)
			}
		}
		allowedProfiles, err = a.store.PublishedPlayerIDs(r.Context(), ids)
		if err != nil {
			fail(w, 503, "profile links unavailable")
			return
		}
	}
	for i := range activity {
		if !allowedProfiles[activity[i].PlayerID] {
			activity[i].PlayerID = ""
		}
	}
	for i := range current.Players {
		if !allowedProfiles[current.Players[i].ProfileID] {
			current.Players[i].ProfileID = ""
		}
	}
	// Discard a response if publication changed while its data was collected.
	latest, err := a.store.Publication(r.Context(), server.ID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !latest.Published) {
		fail(w, 404, "server not found")
		return
	}
	if err != nil || latest != policy {
		fail(w, 503, "publication changed; refresh shortly")
		return
	}
	send(w, 200, map[string]any{"server": view, "leaderboard": policy.Profiles, "roster": current, "history": history, "activity": activity, "chat_enabled": a.config.PublicChat && policy.Chat, "sample_interval_seconds": 60, "history_hours": 24})
}
func (a *API) publicPlayers(w http.ResponseWriter, r *http.Request) {
	search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(search) > 128 {
		fail(w, 400, "search must be at most 128 bytes")
		return
	}
	page, size, paged, ok := publicPageRequest(w, r, 25, 50)
	if !ok {
		return
	}
	if paged {
		result, err := a.store.PublicPlayerPage(r.Context(), search, page, size)
		if err != nil {
			fail(w, 503, "player directory unavailable")
			return
		}
		send(w, 200, result)
		return
	}
	players, err := a.store.PublicPlayers(r.Context(), search)
	if err != nil {
		fail(w, 503, "player directory unavailable")
		return
	}
	send(w, 200, players)
}

var publicPlayerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (a *API) publicPlayer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !publicPlayerID.MatchString(id) {
		fail(w, 404, "profile not found")
		return
	}
	player, err := a.store.PublicPlayer(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "profile not found")
		return
	}
	if err != nil {
		fail(w, 503, "profile unavailable")
		return
	}
	send(w, 200, player)
}
