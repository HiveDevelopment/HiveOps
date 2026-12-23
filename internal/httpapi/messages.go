package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/notify"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

func (a *API) notifyReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.notify == nil {
			fail(w, 503, "messages are unavailable")
			return
		}
		next(w, r)
	}
}

func messageFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrMessageInput), errors.Is(err, notify.ErrSettings):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "permission denied")
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "not found, or already removed")
	default:
		fail(w, 503, "message records unavailable")
	}
}

func finish(w http.ResponseWriter, err error) {
	if err != nil {
		messageFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) alerts(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Alerts(r.Context(), currentUser(r).ID)
	if err != nil {
		messageFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) dismissAlerts(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID  string `json:"id"`
		All bool   `json:"all"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.All == (input.ID != "") || len(input.ID) > 64 {
		fail(w, 400, "choose one alert, or all of them")
		return
	}
	finish(w, a.store.DismissAlerts(r.Context(), currentUser(r).ID, input.ID))
}

func (a *API) staffBoard(w http.ResponseWriter, r *http.Request) {
	u, now := currentUser(r), time.Now().UnixMilli()
	board, err := a.store.StaffBoard(r.Context(), u, now)
	if err != nil {
		messageFailure(w, err)
		return
	}
	if !a.store.Allowed(u.Role, "staff.read") {
		board.Staff = []database.BoardPlayer{}
	}
	if !a.store.Allowed(u.Role, "penalties.read") {
		board.Flagged = []database.BoardPlayer{}
	}
	reports := database.DirectoryPage[database.Report]{Items: []database.Report{}}
	if a.store.Allowed(u.Role, "reports.read") {
		if reports, err = a.store.Reports(r.Context(), u, "", true, 1, 5); err != nil {
			messageFailure(w, err)
			return
		}
	}
	send(w, 200, struct {
		database.StaffBoard
		Reports     []database.Report `json:"reports"`
		OpenReports int64             `json:"open_reports"`
	}{board, reports.Items, reports.Total})
}

// serverDelays shows measurements HiveOps already has. It never sends anything.
func (a *API) serverDelays(w http.ResponseWriter, r *http.Request) {
	ids, ok := a.visibleIDs(w, r)
	if !ok {
		return
	}
	type delays struct {
		RCON    rcon.Delay `json:"rcon"`
		Log     rcon.Delay `json:"log"`
		LastLog int64      `json:"last_log_at"`
	}
	result := map[string]delays{}
	for id := range ids {
		var v delays
		var err error
		if a.rcon != nil {
			if v.RCON, err = a.rcon.Delay(r.Context(), id); err != nil {
				messageFailure(w, err)
				return
			}
		}
		if a.script != nil {
			v.Log = a.script.LogDelay(id)
		}
		if v.LastLog, err = a.store.LastActivity(r.Context(), id); err != nil {
			messageFailure(w, err)
			return
		}
		result[id] = v
	}
	send(w, 200, result)
}

func (a *API) publicAnnouncements(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.PublicAnnouncements(r.Context(), time.Now().UnixMilli())
	if err != nil {
		fail(w, 503, "announcements unavailable")
		return
	}
	// Staff names stay private.
	type announcement struct {
		ID         string `json:"id"`
		ServerName string `json:"server_name"`
		Title      string `json:"title"`
		Content    string `json:"content"`
		UpdatedAt  int64  `json:"updated_at"`
	}
	result := []announcement{}
	for _, v := range list {
		result = append(result, announcement{v.ID, v.ServerName, v.Title, v.Content, v.UpdatedAt})
	}
	send(w, 200, result)
}

func (a *API) announcements(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Announcements(r.Context())
	if err != nil {
		messageFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) saveAnnouncement(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ServerID   string `json:"server_id"`
		AllServers bool   `json:"all_servers"`
		Title      string `json:"title"`
		Content    string `json:"content"`
		Active     bool   `json:"active"`
		StartsAt   int64  `json:"starts_at"`
		EndsAt     int64  `json:"ends_at"`
	}
	if !decodeLimit(w, r, &input, 32<<10) || !scope(w, input.ServerID, input.AllServers) {
		return
	}
	finish(w, a.store.SaveAnnouncement(r.Context(), currentUser(r).ID, database.Announcement{ID: r.PathValue("announcement"), ServerID: input.ServerID, Title: input.Title, Content: input.Content, Active: input.Active, StartsAt: input.StartsAt, EndsAt: input.EndsAt}, time.Now().UnixMilli()))
}

func (a *API) deleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	finish(w, a.store.DeleteAnnouncement(r.Context(), currentUser(r).ID, r.PathValue("announcement")))
}

func (a *API) messageSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.notify.Overview(r.Context())
	if err != nil {
		messageFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) saveMessageSettings(w http.ResponseWriter, r *http.Request) {
	var input notify.Document
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	finish(w, a.notify.Save(r.Context(), currentUser(r).ID, input))
}

func (a *API) addDiscordChannel(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ServerID   string   `json:"server_id"`
		AllServers bool     `json:"all_servers"`
		Name       string   `json:"name"`
		Topics     []string `json:"topics"`
		Webhook    string   `json:"webhook"`
	}
	if !decode(w, r, &input) || !scope(w, input.ServerID, input.AllServers) {
		return
	}
	finish(w, a.notify.AddChannel(r.Context(), currentUser(r).ID, database.DiscordChannel{ServerID: input.ServerID, Name: input.Name, Topics: input.Topics}, input.Webhook))
}

func (a *API) removeDiscordChannel(w http.ResponseWriter, r *http.Request) {
	finish(w, a.notify.RemoveChannel(r.Context(), currentUser(r).ID, r.PathValue("channel")))
}

func (a *API) testDiscordChannel(w http.ResponseWriter, r *http.Request) {
	finish(w, a.notify.TestChannel(r.Context(), r.PathValue("channel")))
}
