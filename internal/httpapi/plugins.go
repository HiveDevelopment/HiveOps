package httpapi

import (
	"errors"
	"net/http"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
)

func (a *API) pluginsReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.plugins == nil {
			fail(w, 503, "plugins are unavailable")
			return
		}
		next(w, r)
	}
}

func (a *API) pluginList(w http.ResponseWriter, r *http.Request) {
	v, err := a.plugins.Overview(r.Context())
	if err != nil {
		fail(w, 503, "plugin settings unavailable")
		return
	}
	send(w, 200, v)
}

func (a *API) savePlugin(w http.ResponseWriter, r *http.Request) {
	var input plugin.Change
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	err := a.plugins.Save(r.Context(), currentUser(r).ID, r.PathValue("id"), input)
	switch {
	case err == nil:
		w.WriteHeader(204)
	case errors.Is(err, plugin.ErrSettings):
		fail(w, 400, err.Error())
	case errors.Is(err, plugin.ErrUnknown):
		fail(w, 404, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "permission denied")
	default:
		fail(w, 503, "plugin settings could not be saved")
	}
}
