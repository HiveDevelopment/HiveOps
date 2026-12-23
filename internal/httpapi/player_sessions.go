package httpapi

import (
	"context"
	"errors"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"net/http"
	"time"
)

// A busy log is briefly behind between projector passes. Wait a bounded moment for
// it to catch up before reporting that history is still being prepared.
func whenPrepared(ctx context.Context, query func() error) error {
	deadline := time.Now().Add(time.Second)
	for {
		err := query()
		if !errors.Is(err, database.ErrSessionHistoryPending) || time.Now().After(deadline) {
			return err
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (a *API) playerSessions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	player := r.URL.Query().Get("player_id")
	if player != "" && !playerIDPattern.MatchString(player) {
		fail(w, 404, "player not found")
		return
	}
	open := r.URL.Query().Get("open")
	if open != "" && open != "true" {
		fail(w, 400, "invalid connection filter")
		return
	}
	for _, key := range []string{"server_id", "player_id", "open"} {
		if len(r.URL.Query()[key]) > 1 {
			fail(w, 400, "duplicate connection filter")
			return
		}
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	var result database.SessionPage
	err := whenPrepared(ctx, func() (err error) {
		result, err = a.store.PlayerSessions(ctx, u.ID, server, player, open == "true", page, size, time.Now().UnixMilli())
		return err
	})
	if errors.Is(err, database.ErrSessionHistoryPending) {
		w.Header().Set("Retry-After", "1")
		fail(w, 503, err.Error())
		return
	}
	if err != nil {
		playerFailure(w, err)
		return
	}
	for i := range result.Items {
		v := &result.Items[i]
		if v.State == "observed" && (a.tailers == nil || !a.tailers.HealthyServer(v.ServerID)) {
			v.State = "unconfirmed"
			v.CurrentMatchID = ""
			v.CurrentMap = ""
		}
	}
	send(w, 200, result)
}
func (a *API) sessionMatches(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("session")
	if len(id) == 0 || len(id) > 64 {
		fail(w, 404, "session not found")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var rows []database.MatchPresence
	var limited bool
	err := whenPrepared(ctx, func() (err error) {
		rows, limited, err = a.store.SessionMatches(ctx, u.ID, id)
		return err
	})
	if errors.Is(err, database.ErrSessionHistoryPending) {
		w.Header().Set("Retry-After", "1")
		fail(w, 503, err.Error())
		return
	}
	if err != nil {
		playerFailure(w, err)
		return
	}
	send(w, 200, map[string]any{"items": rows, "limited": limited})
}
