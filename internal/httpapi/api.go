package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/gamescript"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/notify"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/protection"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/roster"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"github.com/HiveSoftware/HiveOps/internal/site"
	"github.com/HiveSoftware/HiveOps/web"
)

type API struct {
	store            *database.Store
	config           config.Config
	log              *slog.Logger
	started          time.Time
	loginMu          sync.Mutex
	passwordMu       sync.Mutex
	passwordWindow   time.Time
	passwordAttempts int
	mutationMu       sync.Mutex
	loginWindow      time.Time
	loginAttempts    int
	loginSlots       chan struct{}
	streamSlots      chan struct{}
	publicSlots      chan struct{}
	publicMu         sync.Mutex
	publicWindow     time.Time
	publicRequests   int
	dummyHash        string
	monitor          *monitor.Manager
	tailers          *ingestion.Supervisor
	processor        *pipeline.Processor
	rcon             *rcon.Engine
	roster           *roster.Manager
	moderation       *moderation.Manager
	chat             *chat.Service
	protection       *protection.Service
	script           *gamescript.Service
	plugins          *plugin.Service
	notify           *notify.Service
	site             *site.Service
	vault            *security.Vault
	restart          func()
	cards            *cards
	keyMu            sync.Mutex
	keyWindow        time.Time
	keyRequests      int
}

type Workers struct {
	Monitor    *monitor.Manager
	Tailers    *ingestion.Supervisor
	Processor  *pipeline.Processor
	RCON       *rcon.Engine
	Roster     *roster.Manager
	Moderation *moderation.Manager
	Chat       *chat.Service
	Protection *protection.Service
	Notify     *notify.Service
	Script     *gamescript.Service
	Plugins    *plugin.Service
	Site       *site.Service
	Restart    func()
}

func New(s *database.Store, c config.Config, log *slog.Logger, monitors ...*monitor.Manager) http.Handler {
	workers := Workers{}
	if len(monitors) > 0 {
		workers.Monitor = monitors[0]
	}
	return NewWithWorkers(s, c, log, workers)
}

func NewWithWorkers(s *database.Store, c config.Config, log *slog.Logger, workers Workers) http.Handler {
	dummy, _ := security.HashPassword(security.Token())
	a := &API{store: s, config: c, log: log, started: time.Now(), loginSlots: make(chan struct{}, 2), streamSlots: make(chan struct{}, 32), dummyHash: dummy}
	a.monitor = workers.Monitor
	a.tailers = workers.Tailers
	a.processor = workers.Processor
	a.rcon = workers.RCON
	a.roster = workers.Roster
	a.moderation = workers.Moderation
	a.chat = workers.Chat
	a.protection = workers.Protection
	a.notify = workers.Notify
	a.script = workers.Script
	a.plugins = workers.Plugins
	a.site = workers.Site
	a.restart = workers.Restart
	a.vault, _ = security.NewVault(c.CredentialKey)
	a.cards = newCards()
	a.publicSlots = make(chan struct{}, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/public", a.publicCapabilities)
	mux.HandleFunc("GET /api/public/servers", a.public(a.publicServers))
	mux.HandleFunc("GET /api/public/servers/{id}", a.public(a.publicServerDetails))
	mux.HandleFunc("GET /api/public/maps/{map}", a.public(a.publicMapArt))
	mux.HandleFunc("GET /api/public/overhead/{map}", a.public(a.radarMap))
	mux.HandleFunc("GET /api/public/map-drawings/{map}", a.public(a.mapDrawing))
	mux.HandleFunc("GET /api/public/live-figures", a.public(a.liveFigures))
	mux.HandleFunc("GET /api/public/servers/{id}/live", a.public(a.publicLiveMatch))
	mux.HandleFunc("GET /api/public/weapons/{weapon}", a.public(a.weaponArt))
	mux.HandleFunc("GET /api/maps/{map}", a.auth(a.publicMapArt))
	mux.HandleFunc("GET /api/weapons/{weapon}", a.auth(a.weaponArt))
	mux.HandleFunc("GET /api/public/players", a.public(a.publicPlayers))
	mux.HandleFunc("GET /api/public/players/{id}", a.public(a.publicPlayer))
	mux.HandleFunc("GET /api/public/players/{id}/stats", a.public(a.publicPlayerStats))
	mux.HandleFunc("GET /api/public/leaderboard", a.public(a.publicLeaderboard))
	mux.HandleFunc("GET /api/public/plugin-data/{plugin}/{path...}", a.public(a.pluginsReady(a.publicPluginData)))
	mux.HandleFunc("GET /api/public/search", a.public(a.publicSearch))
	mux.HandleFunc("GET /api/public/commands", a.public(a.publicCommands))
	mux.HandleFunc("GET /api/public/announcements", a.public(a.publicAnnouncements))
	mux.HandleFunc("GET /api/public/about", a.public(a.publicAbout))
	mux.HandleFunc("GET /api/public/players/{id}/picture", a.public(a.publicPicture))
	mux.HandleFunc("GET /banners/{file}", a.public(a.banner))
	mux.HandleFunc("GET /api/site", a.siteLook)
	mux.HandleFunc("GET /api/site/images/{kind}", a.siteImage)
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/game-code", a.codeLogin)
	mux.HandleFunc("POST /api/auth/logout", a.auth(a.logout))
	mux.HandleFunc("GET /api/auth/me", a.auth(a.me))
	mux.HandleFunc("POST /api/account/password", a.auth(a.changePassword))
	mux.HandleFunc("POST /api/account/game-code", a.auth(a.chatReady(a.gameCode)))
	mux.HandleFunc("GET /api/account/security", a.auth(a.accountSecurity))
	mux.HandleFunc("POST /api/account/two-factor", a.auth(a.startTwoFactor))
	mux.HandleFunc("POST /api/account/two-factor/confirm", a.auth(a.confirmTwoFactor))
	mux.HandleFunc("POST /api/account/two-factor/remove", a.auth(a.removeTwoFactor))
	mux.HandleFunc("POST /api/account/keys", a.auth(a.require("api.use", a.addKey)))
	mux.HandleFunc("DELETE /api/account/keys/{key}", a.auth(a.deleteKey))
	mux.HandleFunc("PUT /api/account/picture", a.auth(a.siteReady(a.setPicture)))
	mux.HandleFunc("GET /api/site-settings", a.auth(a.require("site.configure", a.siteReady(a.siteSettings))))
	mux.HandleFunc("PUT /api/site-settings", a.auth(a.require("site.configure", a.siteReady(a.saveSiteSettings))))
	mux.HandleFunc("PUT /api/site-settings/images/{kind}", a.auth(a.require("site.configure", a.siteReady(a.saveSiteImage))))
	mux.HandleFunc("DELETE /api/site-settings/images/{kind}", a.auth(a.require("site.configure", a.siteReady(a.deleteSiteImage))))
	mux.HandleFunc("POST /api/site-settings/update-check", a.auth(a.require("site.configure", a.siteReady(a.checkUpdate))))
	mux.HandleFunc("GET /api/host-settings", a.auth(a.require("site.configure", a.hostSettings)))
	mux.HandleFunc("PUT /api/host-settings", a.auth(a.require("site.configure", a.saveHostSettings)))
	mux.HandleFunc("POST /api/restart", a.auth(a.require("site.configure", a.restartNow)))
	mux.HandleFunc("GET /api/tags", a.auth(a.require("players.read", a.tags)))
	mux.HandleFunc("POST /api/tags", a.auth(a.require("site.configure", a.addTag)))
	mux.HandleFunc("DELETE /api/tags/{tag}", a.auth(a.require("site.configure", a.deleteTag)))
	mux.HandleFunc("PUT /api/players/{player}/tags/{tag}", a.auth(a.require("players.tag", a.tagPlayer(true))))
	mux.HandleFunc("DELETE /api/players/{player}/tags/{tag}", a.auth(a.require("players.tag", a.tagPlayer(false))))
	mux.HandleFunc("GET /api/players/{player}/picture", a.auth(a.require("players.read", a.picture)))
	mux.HandleFunc("GET /api/chat", a.auth(a.require("chat.read", a.searchChat)))
	mux.HandleFunc("GET /api/chat/context", a.auth(a.require("chat.read", a.chatContext)))
	mux.HandleFunc("GET /api/staff-list", a.auth(a.require("staff.read", a.staffList)))
	mux.HandleFunc("DELETE /api/staff/{id}/two-factor", a.auth(a.require("staff.manage", a.resetTwoFactor)))
	mux.HandleFunc("GET /api/diagnostics", a.auth(a.diagnostics))
	mux.HandleFunc("GET /api/server-states", a.auth(a.serverStates))
	mux.HandleFunc("GET /api/overview", a.auth(a.overview))
	mux.HandleFunc("GET /api/activity", a.auth(a.require("activity.read", a.activity)))
	mux.HandleFunc("GET /api/activity/stream", a.auth(a.require("activity.read", a.activityStream)))
	mux.HandleFunc("GET /api/search", a.auth(a.staffSearch))
	mux.HandleFunc("GET /api/players", a.auth(a.require("players.read", a.players)))
	mux.HandleFunc("GET /api/players/{player}", a.auth(a.require("players.read", a.playerProfile)))
	mux.HandleFunc("GET /api/players/{player}/stats", a.auth(a.require("players.read", a.playerStats)))
	mux.HandleFunc("GET /api/leaderboard", a.auth(a.require("players.read", a.leaderboard)))
	mux.HandleFunc("GET /api/player-sessions", a.auth(a.require("players.sessions", a.playerSessions)))
	mux.HandleFunc("GET /api/player-sessions/{session}/matches", a.auth(a.require("players.sessions", a.sessionMatches)))
	mux.HandleFunc("GET /api/penalties", a.auth(a.require("penalties.read", a.penalties)))
	mux.HandleFunc("POST /api/penalties", a.auth(a.issuePenalty))
	mux.HandleFunc("POST /api/penalties/{penalty}/lift", a.auth(a.liftPenalty))
	mux.HandleFunc("GET /api/penalty-reasons", a.auth(a.require("moderation.warn", a.chatReady(a.penaltyReasons))))
	mux.HandleFunc("GET /api/players/{player}/notes", a.auth(a.require("notes.read", a.playerNotes)))
	mux.HandleFunc("POST /api/players/{player}/notes", a.auth(a.require("moderation.kick", a.addNote)))
	mux.HandleFunc("DELETE /api/notes/{note}", a.auth(a.require("moderation.kick", a.removeNote)))
	mux.HandleFunc("GET /api/players/{player}/connections", a.auth(a.require("players.addresses", a.protectionReady(a.playerConnections))))
	mux.HandleFunc("PUT /api/players/{player}/exemptions", a.auth(a.require("moderation.ban", a.setExemption)))
	mux.HandleFunc("GET /api/exemptions", a.auth(a.require("moderation.ban", a.exemptions)))
	mux.HandleFunc("GET /api/address-bans", a.auth(a.require("moderation.ban", a.addressBans)))
	mux.HandleFunc("POST /api/address-bans", a.auth(a.require("moderation.ban", a.addAddressBan)))
	mux.HandleFunc("POST /api/address-bans/{ban}/lift", a.auth(a.require("moderation.ban", a.liftAddressBan)))
	mux.HandleFunc("GET /api/protection/events", a.auth(a.require("moderation.kick", a.protectionEvents)))
	mux.HandleFunc("GET /api/protection/settings", a.auth(a.require("protection.configure", a.protectionReady(a.protectionSettings))))
	mux.HandleFunc("PUT /api/protection/settings", a.auth(a.require("protection.configure", a.protectionReady(a.saveProtectionSettings))))
	mux.HandleFunc("GET /api/detections", a.auth(a.require("detections.read", a.detections)))
	mux.HandleFunc("GET /api/script-settings", a.auth(a.require("script.configure", a.scriptReady(a.scriptSettings))))
	mux.HandleFunc("PUT /api/script-settings", a.auth(a.require("script.configure", a.scriptReady(a.saveScriptSettings))))
	mux.HandleFunc("GET /api/plugin-pages", a.auth(a.require("players.read", a.staffPluginPages)))
	mux.HandleFunc("GET /api/plugin-data/{plugin}/{path...}", a.auth(a.require("players.read", a.pluginsReady(a.pluginData))))
	mux.HandleFunc("POST /api/plugin-data/{plugin}/{path...}", a.auth(a.require("players.read", a.pluginsReady(a.changePluginData))))
	mux.HandleFunc("GET /api/overhead/{map}", a.auth(a.require("players.read", a.radarMap)))
	mux.HandleFunc("GET /api/plugins", a.auth(a.require("plugins.configure", a.pluginsReady(a.pluginList))))
	mux.HandleFunc("PUT /api/plugins/{id}", a.auth(a.require("plugins.configure", a.pluginsReady(a.savePlugin))))
	mux.HandleFunc("POST /api/plugin-files", a.auth(a.require("plugins.configure", a.pluginsReady(a.approvePlugin))))
	mux.HandleFunc("DELETE /api/plugins/{id}", a.auth(a.require("plugins.configure", a.pluginsReady(a.removePlugin))))
	mux.HandleFunc("GET /plugin-files/{plugin}/{version}/{path...}", a.pluginsReady(a.pluginFile))
	mux.HandleFunc("GET /api/radar", a.auth(a.require("radar.read", a.scriptReady(a.radarServers))))
	mux.HandleFunc("GET /api/radar/maps/{map}", a.auth(a.require("radar.read", a.radarMap)))
	mux.HandleFunc("GET /api/map-drawings/{map}", a.auth(a.require("radar.read", a.mapDrawing)))
	mux.HandleFunc("GET /api/live-figures", a.auth(a.require("radar.read", a.liveFigures)))
	mux.HandleFunc("GET /api/servers/{id}/live", a.auth(a.require("radar.read", a.requireServer("servers.read", a.scriptReady(a.liveMatch)))))
	mux.HandleFunc("GET /api/servers/{id}/radar", a.auth(a.require("radar.read", a.requireServer("servers.read", a.scriptReady(a.serverRadar)))))
	mux.HandleFunc("GET /api/alerts", a.auth(a.require("alerts.read", a.alerts)))
	mux.HandleFunc("POST /api/alerts/dismiss", a.auth(a.dismissAlerts))
	mux.HandleFunc("GET /api/staff-board", a.auth(a.staffBoard))
	mux.HandleFunc("GET /api/server-delays", a.auth(a.serverDelays))
	mux.HandleFunc("GET /api/announcements", a.auth(a.require("messages.configure", a.announcements)))
	mux.HandleFunc("POST /api/announcements", a.auth(a.require("messages.configure", a.saveAnnouncement)))
	mux.HandleFunc("PUT /api/announcements/{announcement}", a.auth(a.require("messages.configure", a.saveAnnouncement)))
	mux.HandleFunc("DELETE /api/announcements/{announcement}", a.auth(a.require("messages.configure", a.deleteAnnouncement)))
	mux.HandleFunc("GET /api/message-settings", a.auth(a.require("messages.configure", a.notifyReady(a.messageSettings))))
	mux.HandleFunc("PUT /api/message-settings", a.auth(a.require("messages.configure", a.notifyReady(a.saveMessageSettings))))
	mux.HandleFunc("POST /api/discord-channels", a.auth(a.require("messages.configure", a.notifyReady(a.addDiscordChannel))))
	mux.HandleFunc("DELETE /api/discord-channels/{channel}", a.auth(a.require("messages.configure", a.notifyReady(a.removeDiscordChannel))))
	mux.HandleFunc("POST /api/discord-channels/{channel}/test", a.auth(a.require("messages.configure", a.notifyReady(a.testDiscordChannel))))
	mux.HandleFunc("GET /api/reports", a.auth(a.require("reports.read", a.reports)))
	mux.HandleFunc("POST /api/reports/{report}/clear", a.auth(a.clearReport))
	mux.HandleFunc("GET /api/chat-commands", a.auth(a.chatReady(a.chatHelp)))
	mux.HandleFunc("GET /api/chat-commands/history", a.auth(a.require("commands.read", a.chatLog)))
	mux.HandleFunc("GET /api/chat-settings", a.auth(a.require("chat.configure", a.chatReady(a.chatSettings))))
	mux.HandleFunc("PUT /api/chat-settings", a.auth(a.require("chat.configure", a.chatReady(a.saveChatSettings))))
	mux.HandleFunc("GET /api/ranks", a.auth(a.require("ranks.manage", a.ranks)))
	mux.HandleFunc("PUT /api/ranks", a.auth(a.require("ranks.manage", a.setRank)))
	mux.HandleFunc("PUT /api/staff/{id}/player", a.auth(a.require("ranks.manage", a.linkAccount)))
	mux.HandleFunc("GET /api/log-sources", a.auth(a.logSources))
	mux.HandleFunc("GET /api/rcon", a.auth(a.require("rcon.read", a.rconCapabilities)))
	mux.HandleFunc("GET /api/servers/{id}/rcon", a.auth(a.requireServer("rcon.read", a.rconMetadata)))
	mux.HandleFunc("PUT /api/servers/{id}/rcon", a.auth(a.requireServer("rcon.configure", a.configureRCON)))
	mux.HandleFunc("DELETE /api/servers/{id}/rcon", a.auth(a.requireServer("rcon.configure", a.deleteRCON)))
	mux.HandleFunc("POST /api/servers/{id}/rcon/commands", a.auth(a.requireServer("rcon.execute", a.submitRCON)))
	mux.HandleFunc("GET /api/servers/{id}/rcon/commands", a.auth(a.requireServer("rcon.read", a.rconCommands)))
	mux.HandleFunc("GET /api/servers/{id}/rcon/commands/{command}", a.auth(a.requireServer("rcon.read", a.rconCommand)))
	mux.HandleFunc("DELETE /api/servers/{id}/rcon/commands/{command}", a.auth(a.requireServer("rcon.execute", a.cancelRCON)))
	mux.HandleFunc("GET /api/staff", a.auth(a.require("staff.manage", a.staff)))
	mux.HandleFunc("POST /api/staff", a.auth(a.require("staff.manage", a.addStaff)))
	mux.HandleFunc("DELETE /api/staff/{id}", a.auth(a.require("staff.manage", a.deleteStaff)))
	mux.HandleFunc("GET /api/staff/{id}/servers", a.auth(a.require("staff.manage", a.staffServerAccess)))
	mux.HandleFunc("PUT /api/staff/{id}/servers", a.auth(a.require("staff.manage", a.replaceStaffServerAccess)))
	mux.HandleFunc("GET /api/audit-log", a.auth(a.require("audit.read", a.auditRecords)))
	mux.HandleFunc("GET /api/servers", a.auth(a.servers))
	mux.HandleFunc("GET /api/servers/{id}/publication", a.auth(a.require("servers.publish", a.serverPublication)))
	mux.HandleFunc("PUT /api/servers/{id}/publication", a.auth(a.require("servers.publish", a.replacePublication)))
	mux.HandleFunc("GET /api/servers/{id}/events", a.auth(a.require("activity.read", a.requireServer("servers.read", a.events))))
	mux.HandleFunc("POST /api/servers", a.auth(a.require("servers.create", a.addServer)))
	mux.HandleFunc("PUT /api/servers/{id}", a.auth(a.requireServer("servers.manage", a.updateServer)))
	mux.HandleFunc("DELETE /api/servers/{id}", a.auth(a.requireServer("servers.manage", a.deleteServer)))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "endpoint not found") })
	mux.HandleFunc("GET /preview.jpg", a.previewImage)
	mux.HandleFunc("GET /robots.txt", a.robots)
	mux.HandleFunc("GET /sitemap.xml", a.sitemap)
	mux.Handle("/", a.website(web.Handler()))
	return a.onlyListed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			// Custom header cannot be sent by cross-origin forms. No CORS is enabled.
			if r.Header.Get("X-HiveOps-Request") != "1" {
				fail(w, 403, "request header required")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "http" && u.Scheme != "https") {
					fail(w, 403, "invalid request origin")
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				fail(w, 403, "cross-site request denied")
				return
			}
		}
		if r.URL.Path == "/api/activity/stream" {
			mux.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	}))
}

type userKey struct{}

func (a *API) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			a.keyAuth(w, r, next)
			return
		}
		c, e := r.Cookie("hiveops_session")
		if e != nil || len(c.Value) > 128 {
			fail(w, 401, "authentication required")
			return
		}
		authCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		u, e := a.store.Session(authCtx, security.HashToken(c.Value))
		cancel()
		if errors.Is(e, sql.ErrNoRows) {
			fail(w, 401, "authentication required")
			return
		}
		if e != nil {
			fail(w, 503, "authentication temporarily unavailable")
			return
		}
		if !security.KnownRole(u.Role) {
			fail(w, 403, "permission denied")
			return
		}
		if !a.enrolled(w, r, u) {
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}
}
func (a *API) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if a.store.DB.PingContext(ctx) != nil {
		fail(w, 503, "database unavailable")
		return
	}
	send(w, 200, map[string]string{"status": "ok"})
}
func (a *API) diagnostics(w http.ResponseWriter, r *http.Request) {
	ids, ok := a.visibleIDs(w, r)
	if !ok {
		return
	}
	count := 0
	for _, source := range a.config.LogSources {
		if ids[source.ServerID] && !source.Stats {
			count++
		}
	}
	info := map[string]any{"database_provider": a.store.Provider, "uptime_seconds": int(time.Since(a.started).Seconds()), "shadow_mode": a.config.Shadow, "game_monitoring": a.monitor != nil, "version": config.Version, "live_log_sources": count}
	if a.processor != nil && r.Context().Value(userKey{}).(database.User).Role == "owner" {
		info["event_processing"] = a.processor.Health()
	}
	send(w, 200, info)
}
func (a *API) serverStates(w http.ResponseWriter, r *http.Request) {
	if a.monitor == nil {
		send(w, 200, map[string]monitor.State{})
		return
	}
	ids, ok := a.visibleIDs(w, r)
	if !ok {
		return
	}
	states := a.monitor.Snapshot()
	for id := range states {
		if !ids[id] {
			delete(states, id)
		}
	}
	send(w, 200, states)
}
func (a *API) admitLogin(w http.ResponseWriter) bool {
	a.loginMu.Lock()
	if time.Since(a.loginWindow) >= time.Minute {
		a.loginWindow = time.Now()
		a.loginAttempts = 0
	}
	a.loginAttempts++
	allowed := a.loginAttempts <= 10
	a.loginMu.Unlock()
	if !allowed {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "too many login attempts; retry in a minute")
	}
	return allowed
}
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.admitLogin(w) {
		return
	}
	select {
	case a.loginSlots <- struct{}{}:
		defer func() { <-a.loginSlots }()
	default:
		fail(w, 429, "login busy; retry shortly")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"two_factor_code"`
	}
	if !decode(w, r, &input) {
		return
	}
	if len(input.Username) > 64 || len(input.Password) > 72 {
		fail(w, 401, "invalid username or password")
		return
	}
	u, err := a.store.UserByName(r.Context(), strings.ToLower(strings.TrimSpace(input.Username)))
	hash := a.dummyHash
	if err == nil {
		hash = u.PasswordHash
	}
	valid := security.VerifyPassword(hash, input.Password)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, 503, "authentication temporarily unavailable")
		return
	}
	if err != nil || !valid {
		fail(w, 401, "invalid username or password")
		return
	}
	if !a.secondFactor(w, r, u, input.Code) {
		return
	}
	a.startSession(w, r, u, hash, "auth.login")
}

// startSession replaces the account's sessions once its identity is proven.
func (a *API) startSession(w http.ResponseWriter, r *http.Request, u database.User, hash, action string) {
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "login unavailable")
		return
	}
	defer tx.Rollback()
	if err = a.store.LockPassword(r.Context(), tx, u.ID, hash); err != nil {
		if errors.Is(err, database.ErrPasswordChanged) {
			fail(w, 401, "invalid username or password")
		} else {
			fail(w, 503, "login unavailable")
		}
		return
	}
	now := time.Now()
	expires := now.Add(a.config.SessionTTL)
	token := security.Token()
	// Bound stored sessions per account and remove expired records during login.
	_, err = tx.ExecContext(r.Context(), a.store.Bind(`DELETE FROM sessions WHERE expires_at<=? OR user_id=?`), now.Unix(), u.ID)
	if err == nil {
		_, err = tx.ExecContext(r.Context(), a.store.Bind(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,?)`), security.HashToken(token), u.ID, expires.Unix())
	}
	if err == nil {
		err = a.audit(r.Context(), tx, u.ID, action, u.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "login unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "hiveops_session", Value: token, Path: "/", HttpOnly: true, Secure: a.config.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: int(a.config.SessionTTL.Seconds()), Expires: expires})
	a.sendMe(w, r, u)
}
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie("hiveops_session")
	if _, err := a.store.DB.ExecContext(r.Context(), a.store.Bind(`DELETE FROM sessions WHERE token_hash=?`), security.HashToken(c.Value)); err != nil {
		fail(w, 503, "logout unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "hiveops_session", Value: "", Path: "/", HttpOnly: true, Secure: a.config.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(204)
}
func (a *API) servers(w http.ResponseWriter, r *http.Request) {
	u := r.Context().Value(userKey{}).(database.User)
	servers, err := a.store.VisibleServers(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "server list unavailable")
		return
	}
	grants, err := a.store.ServerAccess(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "server access unavailable")
		return
	}
	byID := map[string]database.ServerAccess{}
	for _, v := range grants {
		byID[v.ServerID] = v
	}
	type visible struct {
		database.Server
		Permissions database.ServerAccess `json:"permissions"`
	}
	result := make([]visible, 0, len(servers))
	for _, s := range servers {
		v := byID[s.ID]
		v.ServerID = s.ID
		if u.Role == "owner" {
			v.Manage = true
			v.RCONRead = true
			v.RCONExecute = true
			v.Moderate = true
		}
		if u.Role != "admin" && u.Role != "owner" {
			v.Manage = false
			v.RCONRead = false
			v.RCONExecute = false
		}
		v.Moderate = v.Moderate && security.Allowed(u.Role, "moderation.warn")
		result = append(result, visible{s, v})
	}
	send(w, 200, result)
}

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	events, err := a.store.Events(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, 503, "events unavailable")
		return
	}
	send(w, 200, events)
}

var hostname = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func (a *API) addServer(w http.ResponseWriter, r *http.Request) {
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	var v database.Server
	var input struct {
		Name    string `json:"name"`
		Address string `json:"address"`
		Port    int    `json:"port"`
		Game    string `json:"game"`
	}
	if !decode(w, r, &input) {
		return
	}
	v = database.Server{ID: security.Token(), Name: strings.TrimSpace(input.Name), Address: strings.ToLower(strings.TrimSpace(input.Address)), Port: input.Port, Game: input.Game, CreatedAt: time.Now().Unix()}
	if len(v.Name) < 1 || len(v.Name) > 120 || v.Port < 1 || v.Port > 65535 || v.Game != "iw4x" || (net.ParseIP(v.Address) == nil && !hostname.MatchString(v.Address)) {
		fail(w, 400, "provide a name, valid host and UDP port, and the iw4x game")
		return
	}
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "database unavailable")
		return
	}
	defer tx.Rollback()
	var count int
	err = tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM game_servers`).Scan(&count)
	if err != nil {
		fail(w, 503, "database unavailable")
		return
	}
	if count >= 1000 {
		fail(w, 409, "server limit reached")
		return
	}
	_, err = tx.ExecContext(r.Context(), a.store.Bind(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES (?,?,?,?,?,?)`), v.ID, v.Name, v.Address, v.Port, v.Game, v.CreatedAt)
	if err != nil {
		fail(w, 409, "server could not be saved; check for an existing endpoint")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err = a.audit(r.Context(), tx, u.ID, "server.create", v.ID); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "server could not be saved")
		return
	}
	send(w, 201, v)
}
func (a *API) deleteServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(id) > 64 {
		fail(w, 400, "invalid server ID")
		return
	}
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "database unavailable")
		return
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(r.Context(), a.store.Bind(`DELETE FROM game_servers WHERE id=?`), id)
	if err != nil {
		fail(w, 409, "server could not be deleted; imported history must be retained")
		return
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		fail(w, 404, "server not found")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err = a.audit(r.Context(), tx, u.ID, "server.delete", id); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "server could not be deleted")
		return
	}
	if a.rcon != nil {
		a.rcon.Invalidate(id)
	}
	w.WriteHeader(204)
}
func (a *API) audit(ctx context.Context, tx *sql.Tx, actor, action, target string) error {
	_, err := tx.ExecContext(ctx, a.store.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor, action, target, time.Now().Unix())
	return err
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimit(w, r, v, 8192)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(w, 415, "application/json required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, 400, "invalid JSON request")
		return false
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		fail(w, 400, "one JSON object required")
		return false
	}
	return true
}
func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, message string) {
	send(w, status, map[string]string{"error": message})
}
