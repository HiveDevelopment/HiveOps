package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func statsFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, database.ErrStatsPending) {
		w.Header().Set("Retry-After", "5")
		fail(w, 503, err.Error())
		return
	}
	fail(w, 503, "statistics unavailable")
}

type leaderboardPage struct {
	database.DirectoryPage[database.LeaderboardRow]
	database.StatOverview
}

func (a *API) sendLeaderboard(w http.ResponseWriter, r *http.Request, scope database.StatScope) {
	sort, ok := single(w, r, "sort", 16)
	if !ok {
		return
	}
	if sort == "" {
		sort = "kills"
	}
	order, ok := single(w, r, "order", 4)
	if !ok {
		return
	}
	if !database.LeaderboardSort(sort) || (order != "" && order != "asc" && order != "desc") {
		fail(w, 400, "invalid leaderboard order")
		return
	}
	search, ok := single(w, r, "q", 128)
	if !ok {
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	rows, err := a.store.Leaderboard(r.Context(), scope, sort, order == "asc", search, page, size)
	if err != nil {
		statsFailure(w, err)
		return
	}
	overview, err := a.store.StatOverview(r.Context(), scope)
	if err != nil {
		statsFailure(w, err)
		return
	}
	send(w, 200, leaderboardPage{rows, overview})
}

func (a *API) sendPlayerStats(w http.ResponseWriter, r *http.Request, scope database.StatScope, player string) {
	if !playerIDPattern.MatchString(player) {
		fail(w, 404, "player not found")
		return
	}
	v, err := a.store.PlayerStats(r.Context(), scope, player)
	if err != nil {
		statsFailure(w, err)
		return
	}
	send(w, 200, v)
}

// The public scope has no account, so the store counts only servers that publish
// player profiles. A server that does not is the same as an unknown one.
func (a *API) publicScope(w http.ResponseWriter, r *http.Request) (database.StatScope, bool) {
	server, ok := single(w, r, "server_id", 64)
	return database.StatScope{ServerID: server}, ok
}

func (a *API) publicLeaderboard(w http.ResponseWriter, r *http.Request) {
	if scope, ok := a.publicScope(w, r); ok {
		a.sendLeaderboard(w, r, scope)
	}
}

func (a *API) publicPlayerStats(w http.ResponseWriter, r *http.Request) {
	if scope, ok := a.publicScope(w, r); ok {
		a.sendPlayerStats(w, r, scope, r.PathValue("id"))
	}
}

func (a *API) leaderboard(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if u, server, ok := a.playerScope(w, r); ok {
		a.sendLeaderboard(w, r, database.StatScope{Actor: u.ID, ServerID: server})
	}
}

func (a *API) playerStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if u, server, ok := a.playerScope(w, r); ok {
		a.sendPlayerStats(w, r, database.StatScope{Actor: u.ID, ServerID: server}, r.PathValue("player"))
	}
}
