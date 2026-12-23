package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/protection"
)

func (a *API) protectionReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.protection == nil {
			fail(w, 503, "protection is unavailable")
			return
		}
		next(w, r)
	}
}

func currentUser(r *http.Request) database.User { return r.Context().Value(userKey{}).(database.User) }

// playerPath reads a player from the address of the request.
func playerPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("player")
	if !playerIDPattern.MatchString(id) {
		fail(w, 404, "player not found")
		return "", false
	}
	return id, true
}

// scope turns the website's explicit choice into the stored one, so a missing
// server can never silently mean all of them.
func scope(w http.ResponseWriter, server string, all bool) bool {
	if all == (server != "") || len(server) > 64 {
		fail(w, 400, "choose one server, or all servers")
		return false
	}
	return true
}

func (a *API) penaltyReasons(w http.ResponseWriter, r *http.Request) {
	ids, ok := a.visibleIDs(w, r)
	if !ok {
		return
	}
	send(w, 200, a.chat.Reasons(ids))
}

func (a *API) playerNotes(w http.ResponseWriter, r *http.Request) {
	player, ok := playerPath(w, r)
	if !ok {
		return
	}
	notes, err := a.store.PlayerNotes(r.Context(), currentUser(r), player)
	if err != nil {
		protectionFailure(w, err)
		return
	}
	send(w, 200, notes)
}

func (a *API) addNote(w http.ResponseWriter, r *http.Request) {
	player, ok := playerPath(w, r)
	if !ok {
		return
	}
	var input struct {
		ServerID string `json:"server_id"`
		Note     string `json:"note"`
	}
	if !decode(w, r, &input) || !scope(w, input.ServerID, false) {
		return
	}
	if err := a.store.AddNote(r.Context(), currentUser(r), input.ServerID, player, input.Note, time.Now().UnixMilli()); err != nil {
		protectionFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) removeNote(w http.ResponseWriter, r *http.Request) {
	if err := a.store.RemoveNote(r.Context(), currentUser(r), r.PathValue("note"), time.Now().UnixMilli()); err != nil {
		protectionFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) playerConnections(w http.ResponseWriter, r *http.Request) {
	player, ok := playerPath(w, r)
	if !ok {
		return
	}
	v, err := a.store.PlayerConnections(r.Context(), currentUser(r), player, time.Now().UnixMilli())
	if err != nil {
		protectionFailure(w, err)
		return
	}
	for i := range v.Addresses {
		v.Addresses[i].Country = a.protection.Country(v.Addresses[i].Address)
	}
	send(w, 200, struct {
		database.PlayerConnections
		Recording bool `json:"recording"`
	}{v, a.protection.Recording()})
}

func (a *API) setExemption(w http.ResponseWriter, r *http.Request) {
	player, ok := playerPath(w, r)
	if !ok {
		return
	}
	var input struct {
		ServerID   string `json:"server_id"`
		AllServers bool   `json:"all_servers"`
		Kind       string `json:"kind"`
		Exempt     bool   `json:"exempt"`
	}
	if !decode(w, r, &input) || !scope(w, input.ServerID, input.AllServers) {
		return
	}
	if err := a.store.SetExemption(r.Context(), currentUser(r), input.ServerID, player, input.Kind, input.Exempt, time.Now().UnixMilli()); err != nil {
		protectionFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) exemptions(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Exemptions(r.Context(), currentUser(r))
	if err != nil {
		protectionFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) addressBans(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.AddressBans(r.Context(), currentUser(r))
	if err != nil {
		protectionFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) addAddressBan(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ServerID   string `json:"server_id"`
		AllServers bool   `json:"all_servers"`
		Network    string `json:"network"`
		Reason     string `json:"reason"`
	}
	if !decode(w, r, &input) || !scope(w, input.ServerID, input.AllServers) {
		return
	}
	if err := a.store.AddAddressBan(r.Context(), currentUser(r), input.ServerID, input.Network, input.Reason, time.Now().UnixMilli()); err != nil {
		protectionFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) liftAddressBan(w http.ResponseWriter, r *http.Request) {
	if err := a.store.LiftAddressBan(r.Context(), currentUser(r), r.PathValue("ban"), time.Now().UnixMilli()); err != nil {
		protectionFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) protectionEvents(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	v, err := a.store.ProtectionEvents(r.Context(), u, server, page, size)
	if err != nil {
		protectionFailure(w, err)
		return
	}
	send(w, 200, struct {
		database.DirectoryPage[database.ProtectionEvent]
		Shadow bool `json:"shadow_mode"`
	}{v, a.config.Shadow})
}

func (a *API) protectionSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.protection.Overview(r.Context())
	if err != nil {
		protectionFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) saveProtectionSettings(w http.ResponseWriter, r *http.Request) {
	var input protection.Document
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	if err := a.protection.Save(r.Context(), currentUser(r).ID, input); err != nil {
		protectionFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func protectionFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrPenaltyInput), errors.Is(err, protection.ErrSettings):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrPenaltyConflict):
		fail(w, 409, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "permission denied")
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "not found, or already removed")
	default:
		fail(w, 503, "protection records unavailable")
	}
}
