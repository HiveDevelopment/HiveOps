package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (a *API) penalties(w http.ResponseWriter, r *http.Request) {
	for _, key := range []string{"server_id", "player_id", "active", "kind"} {
		if len(r.URL.Query()[key]) > 1 {
			fail(w, 400, "duplicate penalty filter")
			return
		}
	}
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	player := r.URL.Query().Get("player_id")
	if player != "" && !playerIDPattern.MatchString(player) {
		fail(w, 404, "player not found")
		return
	}
	active := r.URL.Query().Get("active")
	if active != "" && active != "true" {
		fail(w, 400, "invalid penalty filter")
		return
	}
	kind := r.URL.Query().Get("kind")
	if len(kind) > 16 {
		fail(w, 400, "invalid penalty filter")
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	result, err := a.store.Penalties(r.Context(), u, server, player, kind, active == "true", page, size, time.Now().UnixMilli())
	if err != nil {
		penaltyFailure(w, err)
		return
	}
	send(w, 200, struct {
		database.DirectoryPage[database.Penalty]
		Shadow bool `json:"shadow_mode"`
	}{result, a.config.Shadow})
}

func (a *API) issuePenalty(w http.ResponseWriter, r *http.Request) {
	var input database.PenaltyRequest
	if !decode(w, r, &input) {
		return
	}
	if a.moderation == nil {
		fail(w, 503, "moderation is unavailable")
		return
	}
	if !playerIDPattern.MatchString(input.PlayerID) || len(input.ServerID) > 64 {
		fail(w, 404, "player or server not found")
		return
	}
	if a.chat != nil {
		input.Reason = a.chat.Reason(input.ServerID, input.Reason)
	}
	u := r.Context().Value(userKey{}).(database.User)
	penalty, err := a.moderation.Issue(r.Context(), u, input)
	if err != nil {
		penaltyFailure(w, err)
		return
	}
	send(w, 201, map[string]string{"id": penalty.ID})
}

func (a *API) liftPenalty(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("penalty")
	if len(id) > 64 {
		fail(w, 404, "penalty not found")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	if err := a.store.LiftPenalty(r.Context(), u, id, input.Reason, time.Now().UnixMilli()); err != nil {
		penaltyFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func penaltyFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrPenaltyInput):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrPenaltyConflict):
		fail(w, 409, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "moderation permission denied")
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "player or penalty not found")
	default:
		fail(w, 503, "moderation records unavailable")
	}
}
