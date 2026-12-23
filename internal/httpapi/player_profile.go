package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (a *API) playerScope(w http.ResponseWriter, r *http.Request) (database.User, string, bool) {
	u := r.Context().Value(userKey{}).(database.User)
	server := r.URL.Query().Get("server_id")
	if len(server) > 64 {
		fail(w, 400, "invalid server filter")
		return u, "", false
	}
	if server != "" {
		allowed, err := a.store.ServerAllowed(r.Context(), u.ID, server, "servers.read")
		if err != nil {
			fail(w, 503, "server authorization unavailable")
			return u, "", false
		}
		if !allowed {
			fail(w, 403, "server permission denied")
			return u, "", false
		}
		if _, err := a.store.Server(r.Context(), server); err != nil {
			playerFailure(w, err)
			return u, "", false
		}
	}
	return u, server, true
}

var playerIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a *API) playerProfile(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	id := r.PathValue("player")
	if !playerIDPattern.MatchString(id) {
		fail(w, 404, "player not found")
		return
	}
	profile, err := a.store.ScopedPlayerProfile(r.Context(), u.ID, server, id)
	if err != nil {
		playerFailure(w, err)
		return
	}
	a.sendProfile(w, r, u, profile)
}
func playerFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrPlayerHistoryPending):
		w.Header().Set("Retry-After", "5")
		fail(w, 503, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "player or server not found")
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "player permission denied")
	default:
		fail(w, 503, "player history unavailable")
	}
}
