package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

func (a *API) rconCapabilities(w http.ResponseWriter, r *http.Request) {
	send(w, 200, map[string]any{"available": a.rcon != nil, "key_available": a.rcon != nil && a.rcon.KeyAvailable(), "shadow_mode": a.config.Shadow, "actions": []map[string]any{{"action": "status", "read_only": true}, {"action": "say", "read_only": false}, {"action": "map", "read_only": false}}, "console": a.store.Allowed(currentUser(r).Role, "rcon.console"), "response_retention_seconds": 300, "max_output_bytes": rcon.MaxOutputBytes})
}
func (a *API) rconMetadata(w http.ResponseWriter, r *http.Request) {
	if a.rcon == nil {
		fail(w, 503, "RCON is unavailable")
		return
	}
	meta, err := a.rcon.Metadata(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "server not found")
		return
	}
	if err != nil {
		fail(w, 503, "RCON configuration unavailable")
		return
	}
	send(w, 200, meta)
}
func (a *API) configureRCON(w http.ResponseWriter, r *http.Request) {
	if a.rcon == nil {
		fail(w, 503, "RCON is unavailable")
		return
	}
	var input rcon.ConfigureRequest
	if !decode(w, r, &input) {
		return
	}
	select {
	case a.loginSlots <- struct{}{}:
		defer func() { <-a.loginSlots }()
	default:
		fail(w, 429, "credential service busy; retry shortly")
		return
	}
	actor := r.Context().Value(userKey{}).(database.User)
	if err := a.rcon.Configure(r.Context(), r.PathValue("id"), actor.ID, input); err != nil {
		rconFailure(w, err)
		return
	}
	a.rconMetadata(w, r)
}
func (a *API) deleteRCON(w http.ResponseWriter, r *http.Request) {
	if a.rcon == nil {
		fail(w, 503, "RCON is unavailable")
		return
	}
	actor := r.Context().Value(userKey{}).(database.User)
	if err := a.rcon.DeleteSettings(r.Context(), r.PathValue("id"), actor.ID); err != nil {
		rconFailure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (a *API) submitRCON(w http.ResponseWriter, r *http.Request) {
	if a.rcon == nil {
		fail(w, 503, "RCON is unavailable")
		return
	}
	var input rcon.Request
	if !decode(w, r, &input) {
		return
	}
	actor := r.Context().Value(userKey{}).(database.User)
	record, err := a.rcon.Submit(r.Context(), r.PathValue("id"), actor.ID, input)
	if err != nil {
		rconFailure(w, err)
		return
	}
	send(w, 202, record)
}
func (a *API) rconCommands(w http.ResponseWriter, r *http.Request) {
	if _, err := a.store.Server(r.Context(), r.PathValue("id")); errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "server not found")
		return
	} else if err != nil {
		fail(w, 503, "server unavailable")
		return
	}
	records, err := a.store.RCONCommands(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, 503, "RCON command records unavailable")
		return
	}
	send(w, 200, records)
}
func (a *API) rconCommand(w http.ResponseWriter, r *http.Request) {
	if a.rcon == nil {
		fail(w, 503, "RCON is unavailable")
		return
	}
	record, err := a.rcon.Command(r.Context(), r.PathValue("id"), r.PathValue("command"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "command not found")
		return
	}
	if err != nil {
		fail(w, 503, "command result unavailable")
		return
	}
	// Free commands can print anything the server knows, so reading an answer needs
	// the same permission as asking.
	if record.Action == "console" && record.Response != nil {
		allowed, err := a.store.ServerAllowed(r.Context(), currentUser(r).ID, record.ServerID, "rcon.console")
		if err != nil || !allowed {
			hidden := *record.Response
			hidden.Output = ""
			record.Response = &hidden
		}
	}
	send(w, 200, record)
}
func (a *API) cancelRCON(w http.ResponseWriter, r *http.Request) {
	if a.rcon == nil {
		fail(w, 503, "RCON is unavailable")
		return
	}
	actor := r.Context().Value(userKey{}).(database.User)
	accepted, err := a.rcon.Cancel(r.Context(), r.PathValue("id"), r.PathValue("command"), actor.ID)
	if err != nil {
		rconFailure(w, err)
		return
	}
	if !accepted {
		fail(w, 409, "command is no longer queued or running")
		return
	}
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "cancellation requested but audit recording is unavailable")
		return
	}
	defer tx.Rollback()
	if err = a.audit(r.Context(), tx, actor.ID, "rcon.cancel.requested", r.PathValue("id")); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "cancellation requested but audit recording is unavailable")
		return
	}
	send(w, 202, map[string]string{"status": "cancellation_requested", "detail": "An already transmitted command may have executed; cancellation does not establish non-execution"})
}
func rconFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "server not found")
	case errors.Is(err, rcon.ErrPermission):
		fail(w, 403, err.Error())
	case errors.Is(err, rcon.ErrShadow), errors.Is(err, rcon.ErrControlDisabled):
		fail(w, 409, err.Error())
	case errors.Is(err, rcon.ErrFull), errors.Is(err, rcon.ErrRateLimited):
		w.Header().Set("Retry-After", "1")
		fail(w, 429, err.Error())
	case errors.Is(err, rcon.ErrLocked), errors.Is(err, rcon.ErrStopped), errors.Is(err, rcon.ErrPersistence):
		fail(w, 503, err.Error())
	default:
		fail(w, 400, err.Error())
	}
}
