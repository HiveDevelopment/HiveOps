package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (a *API) chatReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.chat == nil {
			fail(w, 503, "chat commands are unavailable")
			return
		}
		next(w, r)
	}
}

// chatHelp shows staff the commands and which of their own servers accept them.
// staffHelp lists commands with those of plugins on servers the account can view.
func (a *API) staffHelp(ctx context.Context, actor string) (chat.Help, []string, error) {
	visible, err := a.store.VisibleServers(ctx, actor)
	if err != nil {
		return chat.Help{}, nil, err
	}
	servers, names := []string{}, map[string]string{}
	for _, v := range visible {
		if a.chat.Enabled(v.ID) {
			servers = append(servers, v.ID)
			names[v.ID] = v.Name
		}
	}
	return a.chat.HelpFor(names), servers, nil
}
func (a *API) chatHelp(w http.ResponseWriter, r *http.Request) {
	help, servers, err := a.staffHelp(r.Context(), currentUser(r).ID)
	if err != nil {
		fail(w, 503, "server authorization unavailable")
		return
	}
	send(w, 200, struct {
		chat.Help
		Servers []string `json:"servers"`
		Shadow  bool     `json:"shadow_mode"`
	}{help, servers, a.config.Shadow})
}

// publicCommands exists only while a published server accepts commands.
// publicHelp lists commands only while a published server really answers them.
func (a *API) publicHelp(ctx context.Context) (chat.Help, []string, error) {
	servers, err := a.store.PublicServers(ctx)
	if err != nil {
		return chat.Help{}, nil, err
	}
	names, listed := []string{}, map[string]string{}
	for _, server := range servers {
		if a.chat != nil && !a.config.Shadow && a.chat.Enabled(server.ID) {
			names = append(names, server.Name)
			listed[server.ID] = server.Name
		}
	}
	if len(names) == 0 {
		return chat.Help{}, names, nil
	}
	return a.chat.HelpFor(listed), names, nil
}
func (a *API) publicCommands(w http.ResponseWriter, r *http.Request) {
	help, names, err := a.publicHelp(r.Context())
	if err != nil {
		fail(w, 503, "command list unavailable")
		return
	}
	if len(names) == 0 {
		send(w, 200, map[string]any{"servers": names, "commands": []chat.CommandInfo{}})
		return
	}
	send(w, 200, struct {
		chat.Help
		Servers []string `json:"servers"`
	}{help, names})
}

func (a *API) chatSettings(w http.ResponseWriter, r *http.Request) {
	document, err := a.chat.Settings(r.Context())
	if err != nil {
		fail(w, 503, "chat command settings unavailable")
		return
	}
	send(w, 200, map[string]any{"settings": document, "help": a.chat.Help(true), "ranks": database.RankNames, "shadow_mode": a.config.Shadow})
}

func (a *API) saveChatSettings(w http.ResponseWriter, r *http.Request) {
	var input chat.Document
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err := a.chat.Save(r.Context(), u.ID, input); err != nil {
		chatFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) chatLog(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	result, err := a.store.ChatCommands(r.Context(), u, server, page, size)
	if err != nil {
		fail(w, 503, "command history unavailable")
		return
	}
	send(w, 200, result)
}

func (a *API) ranks(w http.ResponseWriter, r *http.Request) {
	ranks, links, err := a.store.Ranks(r.Context())
	if err != nil {
		fail(w, 503, "ranks unavailable")
		return
	}
	send(w, 200, map[string]any{"ranks": ranks, "accounts": links})
}

func (a *API) setRank(w http.ResponseWriter, r *http.Request) {
	var input database.RankRequest
	if !decode(w, r, &input) {
		return
	}
	if !playerIDPattern.MatchString(input.PlayerID) || len(input.ServerID) > 64 {
		fail(w, 404, "player or server not found")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err := a.store.SetRank(r.Context(), u.ID, input, time.Now().UnixMilli()); err != nil {
		chatFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) linkAccount(w http.ResponseWriter, r *http.Request) {
	var input struct {
		PlayerID string `json:"player_id"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if input.PlayerID != "" && !playerIDPattern.MatchString(input.PlayerID) || len(id) > 64 {
		fail(w, 404, "player or account not found")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err := a.store.LinkAccount(r.Context(), u.ID, id, input.PlayerID, time.Now().UnixMilli()); err != nil {
		chatFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func chatFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, chat.ErrSettings), errors.Is(err, database.ErrRankInput):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "permission denied")
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "player, server or account not found")
	default:
		fail(w, 503, "the change could not be saved")
	}
}

func (a *API) reports(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	open := r.URL.Query().Get("open")
	if open != "" && open != "true" {
		fail(w, 400, "invalid report filter")
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	result, err := a.store.Reports(r.Context(), u, server, open == "true", page, size)
	if err != nil {
		fail(w, 503, "reports unavailable")
		return
	}
	send(w, 200, result)
}

func (a *API) clearReport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("report")
	if len(id) > 64 {
		fail(w, 404, "report not found")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err := a.store.ClearReport(r.Context(), u, id, time.Now().UnixMilli()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "report not found")
			return
		}
		penaltyFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) gameCode(w http.ResponseWriter, r *http.Request) {
	u := r.Context().Value(userKey{}).(database.User)
	value, expires, err := a.chat.GameCode(r.Context(), u.ID)
	if errors.Is(err, chat.ErrNotLinked) {
		fail(w, 409, err.Error())
		return
	}
	if err != nil {
		fail(w, 503, "a code could not be created")
		return
	}
	send(w, 200, map[string]any{"command": a.chat.Command("login"), "code": value, "expires_at": expires.UnixMilli()})
}

// codeLogin signs in with a code requested in game. Failures all look the same,
// and attempts count towards the same limit as passwords.
func (a *API) codeLogin(w http.ResponseWriter, r *http.Request) {
	if !a.admitLogin(w) {
		return
	}
	var input struct {
		Username string `json:"username"`
		Code     string `json:"code"`
		Second   string `json:"two_factor_code"`
	}
	if !decode(w, r, &input) {
		return
	}
	if len(input.Username) > 64 || len(input.Code) > 32 {
		fail(w, 401, "invalid username or code")
		return
	}
	u, err := a.store.UserByName(r.Context(), strings.ToLower(strings.TrimSpace(input.Username)))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, 503, "authentication temporarily unavailable")
		return
	}
	if err != nil || a.chat == nil || !a.chat.RedeemWebsiteCode(u, input.Code) {
		fail(w, 401, "invalid username or code")
		return
	}
	// The game code is spent by now. The form asks for both at once to avoid that.
	if !a.secondFactor(w, r, u, input.Second) {
		return
	}
	a.startSession(w, r, u, u.PasswordHash, "auth.login.code")
}
