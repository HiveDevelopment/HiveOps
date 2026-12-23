package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (a *API) serverPublication(w http.ResponseWriter, r *http.Request) {
	p, err := a.store.Publication(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "server not found")
		return
	}
	if err != nil {
		fail(w, 503, "publication settings unavailable")
		return
	}
	send(w, 200, p)
}

func (a *API) replacePublication(w http.ResponseWriter, r *http.Request) {
	// Pointers require a complete explicit policy; omissions never publish data.
	var input struct {
		Published *bool `json:"published"`
		Chat      *bool `json:"chat"`
		Roster    *bool `json:"roster"`
		Profiles  *bool `json:"profiles"`
		Join      *bool `json:"join"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Published == nil || input.Chat == nil || input.Roster == nil || input.Profiles == nil || input.Join == nil {
		fail(w, 400, "provide all publication options explicitly")
		return
	}
	p := database.Publication{Published: *input.Published, Chat: *input.Chat, Roster: *input.Roster, Profiles: *input.Profiles, Join: *input.Join}
	actor := r.Context().Value(userKey{}).(database.User)
	err := a.store.ReplacePublication(r.Context(), actor.ID, r.PathValue("id"), p)
	switch {
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "owner permission required")
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "server not found")
	case err != nil:
		fail(w, 503, "publication settings could not be saved")
	default:
		send(w, 200, p)
	}
}
