package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

// UI streams are transient views of the durable journal. Reconnects replay the
// latest 100 matching records. A reset event explicitly signals a larger gap.
// Durable processing uses event_outbox acknowledgements, never an SSE cursor.
func (a *API) activityStream(w http.ResponseWriter, r *http.Request) {
	select {
	case a.streamSlots <- struct{}{}:
		defer func() { <-a.streamSlots }()
	default:
		fail(w, 429, "activity stream limit reached")
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		fail(w, 500, "streaming unavailable")
		return
	}
	cookie, _ := r.Cookie("hiveops_session")
	actor := r.Context().Value(userKey{}).(database.User)
	cursor := int64(0)
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		var err error
		cursor, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || cursor < 0 {
			fail(w, 400, "invalid activity cursor")
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	write := func(event string, id int64, value any) error {
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if id > 0 {
			if _, err := fmt.Fprintf(w, "id: %d\n", id); err != nil {
				return err
			}
		} else if event == "reset" {
			if _, err := fmt.Fprint(w, "id:\n"); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return err
		}
		return controller.Flush()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lastAuth := time.Time{}
	initial := true
	for {
		queryCtx, queryCancel := context.WithTimeout(ctx, 3*time.Second)
		if time.Since(lastAuth) >= 5*time.Second {
			u, err := a.store.Session(queryCtx, security.HashToken(cookie.Value))
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				queryCancel()
				_ = write("unavailable", 0, map[string]string{"message": "authentication temporarily unavailable"})
				return
			}
			if err != nil || !security.KnownRole(u.Role) || !a.store.Allowed(u.Role, "activity.read") {
				queryCancel()
				_ = write("session-expired", 0, map[string]string{"message": "sign in again"})
				return
			}
			lastAuth = time.Now()
		}
		queryCursor := cursor
		if initial {
			queryCursor = 0
		}
		events, err := a.store.ActivityForUser(queryCtx, queryCursor, actor.ID)
		queryCancel()
		if err != nil {
			_ = write("unavailable", 0, map[string]string{"message": "activity temporarily unavailable"})
			return
		}
		if len(events) > 0 {
			oldest := events[len(events)-1].Sequence
			if initial || (len(events) == 100 && oldest > cursor+1) {
				trimActivityPayloads(events)
				cursor = events[0].Sequence
				if err := write("reset", cursor, events); err != nil {
					return
				}
			} else {
				trimActivityPayloads(events)
				for i := len(events) - 1; i >= 0; i-- {
					if err := write("activity", events[i].Sequence, events[i]); err != nil {
						return
					}
					cursor = events[i].Sequence
				}
			}
		} else if initial {
			cursor = 0
			if err := write("reset", 0, []database.QueuedEvent{}); err != nil {
				return
			}
		} else if time.Since(lastAuth) < time.Second {
			if err := write("heartbeat", 0, map[string]int64{"time": time.Now().UnixMilli()}); err != nil {
				return
			}
		}
		initial = false
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

func trimActivityPayloads(events []database.QueuedEvent) {
	for i := range events {
		var payload map[string]json.RawMessage
		if json.Unmarshal([]byte(events[i].Payload), &payload) == nil {
			delete(payload, "raw_base64")
			body, err := json.Marshal(payload)
			if err == nil {
				events[i].Payload = string(body)
			}
		}
	}
}
