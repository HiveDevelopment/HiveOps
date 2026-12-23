package httpapi

import (
	"errors"
	"net/http"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (a *API) requireServer(capability string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := r.Context().Value(userKey{}).(database.User)
		allowed, err := a.store.ServerAllowed(r.Context(), u.ID, r.PathValue("id"), capability)
		if err != nil {
			fail(w, 503, "server authorization unavailable")
			return
		}
		if !allowed {
			fail(w, 403, "server permission denied")
			return
		}
		next(w, r)
	}
}

func (a *API) visibleIDs(w http.ResponseWriter, r *http.Request) (map[string]bool, bool) {
	u := r.Context().Value(userKey{}).(database.User)
	servers, err := a.store.VisibleServers(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "server authorization unavailable")
		return nil, false
	}
	ids := make(map[string]bool, len(servers))
	for _, s := range servers {
		ids[s.ID] = true
	}
	return ids, true
}

func (a *API) staffServerAccess(w http.ResponseWriter, r *http.Request) {
	u, err := a.store.User(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, 404, "staff account not found")
		return
	}
	grants, err := a.store.ServerAccess(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "server access unavailable")
		return
	}
	send(w, 200, map[string]any{"role": u.Role, "servers": grants, "all_servers": u.Role == "owner"})
}

func (a *API) replaceStaffServerAccess(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Servers []database.ServerAccess `json:"servers"`
	}
	if !decodeLimit(w, r, &input, 256*1024) {
		return
	}
	if input.Servers == nil {
		fail(w, 400, "servers array is required; use [] to remove all access")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	err := a.store.ReplaceServerAccess(r.Context(), u.ID, r.PathValue("id"), input.Servers)
	switch {
	case errors.Is(err, database.ErrAccessInput):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "owner permission required")
	case err != nil:
		fail(w, 503, "server access update unavailable")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
