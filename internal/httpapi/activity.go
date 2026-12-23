package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
)

func (a *API) overview(w http.ResponseWriter, r *http.Request) {
	u := r.Context().Value(userKey{}).(database.User)
	playerCount, err := a.store.ScopedPlayerCount(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "player summary unavailable")
		return
	}
	if u.Role != "owner" {
		var processed, pending int64
		err := a.store.DB.QueryRowContext(r.Context(), a.store.Bind(`SELECT COALESCE(SUM(CASE WHEN o.processed=1 THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN o.processed=0 THEN 1 ELSE 0 END),0) FROM event_outbox o JOIN events e ON e.id=o.event_id WHERE `+database.AccessPredicate("e.server_id")), u.ID).Scan(&processed, &pending)
		if err != nil {
			fail(w, 503, "pipeline summary unavailable")
			return
		}
		send(w, 200, map[string]any{"processed": processed, "pending": pending, "players": playerCount})
		return
	}
	summary, err := a.store.PipelineSummary(r.Context())
	if err != nil {
		fail(w, 503, "pipeline summary unavailable")
		return
	}
	send(w, 200, map[string]any{"processed": summary.Processed, "pending": summary.Pending, "players": playerCount})
}
func (a *API) activity(w http.ResponseWriter, r *http.Request) {
	after := int64(0)
	if raw := r.URL.Query().Get("after"); raw != "" {
		var err error
		after, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || after < 0 {
			fail(w, 400, "after must be a non-negative sequence number")
			return
		}
	}
	u := r.Context().Value(userKey{}).(database.User)
	events, err := a.store.ActivityForUser(r.Context(), after, u.ID)
	if err != nil {
		fail(w, 503, "activity unavailable")
		return
	}
	// Feed updates need fields and metadata, not repeated base64 copies of logs.
	trimActivityPayloads(events)
	send(w, 200, events)
}
func (a *API) players(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(search) > 128 {
		fail(w, 400, "search must be at most 128 bytes")
		return
	}
	page, size, paged, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	if !paged {
		size = 100
	}
	filter := database.PlayerFilter{ServerID: server, Text: search}
	if filter, ok = playerFilter(w, r, filter); !ok {
		return
	}
	players, err := a.store.SearchPlayers(r.Context(), u, filter, page, size)
	if err != nil {
		playerFailure(w, err)
		return
	}
	// Older clients that do not ask for a page keep their plain list.
	if paged {
		send(w, 200, players)
	} else {
		send(w, 200, players.Items)
	}
}
func (a *API) logSources(w http.ResponseWriter, r *http.Request) {
	if a.tailers == nil {
		send(w, 200, map[string]ingestion.SourceStatus{})
		return
	}
	ids, ok := a.visibleIDs(w, r)
	if !ok {
		return
	}
	sources := a.tailers.Snapshot()
	for id := range sources {
		if !ids[id] {
			delete(sources, id)
		}
	}
	send(w, 200, sources)
}
