package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

// single reads one optional value and refuses repeated ones.
func single(w http.ResponseWriter, r *http.Request, key string, limit int) (string, bool) {
	values := r.URL.Query()[key]
	if len(values) > 1 || len(values) == 1 && len(values[0]) > limit {
		fail(w, 400, "invalid "+key+" filter")
		return "", false
	}
	if len(values) == 0 {
		return "", true
	}
	return strings.TrimSpace(values[0]), true
}

// span reads a from and to time in milliseconds.
func span(w http.ResponseWriter, r *http.Request) (from, to int64, ok bool) {
	for key, target := range map[string]*int64{"from": &from, "to": &to} {
		text, valid := single(w, r, key, 16)
		if !valid {
			return 0, 0, false
		}
		if text == "" {
			continue
		}
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil || n <= 0 {
			fail(w, 400, "invalid "+key+" filter")
			return 0, 0, false
		}
		*target = n
	}
	return from, to, true
}

var addressText = regexp.MustCompile(`^[0-9a-fA-F:.]{3,45}$`)

func playerFilter(w http.ResponseWriter, r *http.Request, f database.PlayerFilter) (database.PlayerFilter, bool) {
	var ok bool
	if f.Tag, ok = single(w, r, "tag", 64); !ok {
		return f, false
	}
	if f.Game, ok = single(w, r, "game", 32); !ok {
		return f, false
	}
	if f.Address, ok = single(w, r, "address", 45); !ok {
		return f, false
	}
	if f.Address != "" && !addressText.MatchString(f.Address) {
		fail(w, 400, "type an address, or how it starts")
		return f, false
	}
	rank, ok := single(w, r, "rank", 1)
	if !ok {
		return f, false
	}
	if rank != "" {
		f.Rank, _ = strconv.Atoi(rank)
		if _, known := database.RankNames[f.Rank]; !known || f.Rank == 0 {
			fail(w, 400, "invalid rank filter")
			return f, false
		}
	}
	f.From, f.To, ok = span(w, r)
	return f, ok
}

type fullProfile struct {
	database.ScopedPlayerProfile
	Tags       []database.Tag `json:"tags"`
	RankName   string         `json:"rank_name"`
	HasPicture bool           `json:"has_picture"`
}

func (a *API) sendProfile(w http.ResponseWriter, r *http.Request, u database.User, profile database.ScopedPlayerProfile) {
	v := fullProfile{ScopedPlayerProfile: profile}
	var err error
	if v.Tags, err = a.store.PlayerTags(r.Context(), profile.Player.ID); err == nil {
		v.RankName, err = a.store.PlayerRankName(r.Context(), u.ID, profile.Player.ID)
	}
	if err == nil && a.site != nil && a.site.Settings().Pictures {
		var hash string
		hash, err = a.store.Picture(r.Context(), profile.Player.ID)
		v.HasPicture = hash != ""
	}
	if err != nil {
		playerFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) picture(w http.ResponseWriter, r *http.Request) {
	if player, ok := playerPath(w, r); ok {
		a.sendPicture(w, r, currentUser(r).ID, player)
	}
}
func (a *API) publicPicture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !playerIDPattern.MatchString(id) {
		fail(w, 404, "no picture")
		return
	}
	a.sendPicture(w, r, "", id)
}

func (a *API) sendPicture(w http.ResponseWriter, r *http.Request, viewer, player string) {
	if a.site == nil {
		fail(w, 404, "no picture")
		return
	}
	known, err := a.store.Recorded(r.Context(), viewer, player)
	hash := ""
	if err == nil && known {
		hash, err = a.store.Picture(r.Context(), player)
	}
	if err != nil {
		fail(w, 503, "picture unavailable")
		return
	}
	kind, data, err := a.site.Picture(r.Context(), hash)
	if errors.Is(err, site.ErrNoPicture) {
		fail(w, 404, "no picture")
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=600")
	_, _ = w.Write(data)
}

func (a *API) tags(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Tags(r.Context(), false)
	if err != nil {
		siteFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) addTag(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &input) {
		return
	}
	if err := a.store.AddTag(r.Context(), currentUser(r).ID, input.Name); err != nil {
		siteFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) deleteTag(w http.ResponseWriter, r *http.Request) {
	finish(w, a.store.DeleteTag(r.Context(), currentUser(r).ID, r.PathValue("tag")))
}

func (a *API) tagPlayer(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if player, ok := playerPath(w, r); ok {
			finish(w, a.store.TagPlayer(r.Context(), currentUser(r), player, r.PathValue("tag"), on))
		}
	}
}

func (a *API) searchChat(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	f := database.ChatFilter{ServerID: server}
	if f.PlayerID, ok = single(w, r, "player_id", 64); !ok {
		return
	}
	if f.PlayerID != "" && !playerIDPattern.MatchString(f.PlayerID) {
		fail(w, 404, "player not found")
		return
	}
	if f.Text, ok = single(w, r, "q", 128); !ok {
		return
	}
	if len(strings.Fields(f.Text)) > 8 {
		fail(w, 400, "search for at most 8 words")
		return
	}
	if f.From, f.To, ok = span(w, r); !ok {
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	result, err := a.store.SearchChat(r.Context(), u.ID, f, page, size)
	if err != nil {
		fail(w, 503, "chat history unavailable")
		return
	}
	send(w, 200, result)
}

func (a *API) chatContext(w http.ResponseWriter, r *http.Request) {
	message, ok := single(w, r, "message", 64)
	if !ok {
		return
	}
	penalty, ok := single(w, r, "penalty", 64)
	if !ok {
		return
	}
	u := currentUser(r)
	var v database.ChatContext
	var err error
	switch {
	case (message == "") == (penalty == ""):
		fail(w, 400, "choose one message or one penalty")
		return
	case message != "":
		v, err = a.store.ChatAroundMessage(r.Context(), u.ID, message)
	case !a.store.Allowed(u.Role, "penalties.read"):
		fail(w, 403, "permission denied")
		return
	default:
		v, err = a.store.ChatAroundPenalty(r.Context(), u.ID, penalty)
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "no chat server is known for that")
		return
	}
	if err != nil {
		fail(w, 503, "chat history unavailable")
		return
	}
	send(w, 200, v)
}

func (a *API) staffList(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.StaffList(r.Context(), currentUser(r))
	if err != nil {
		fail(w, 503, "staff list unavailable")
		return
	}
	send(w, 200, v)
}

var actionText = regexp.MustCompile(`^[a-z_.]{0,64}$`)

func (a *API) auditRecords(w http.ResponseWriter, r *http.Request) {
	var f database.AuditFilter
	var ok bool
	if f.Actor, ok = single(w, r, "actor", 64); !ok {
		return
	}
	if f.Action, ok = single(w, r, "action", 64); !ok {
		return
	}
	if !actionText.MatchString(f.Action) {
		fail(w, 400, "invalid action filter")
		return
	}
	if f.Target, ok = single(w, r, "target", 64); !ok {
		return
	}
	from, to, ok := span(w, r)
	if !ok {
		return
	}
	f.From, f.To = from/1000, to/1000
	page, size, paged, ok := publicPageRequest(w, r, 50, 100)
	if !ok {
		return
	}
	if !paged {
		size = 100
	}
	result, err := a.store.SearchAudit(r.Context(), currentUser(r), f, page, size)
	if errors.Is(err, database.ErrAccessDenied) {
		fail(w, 403, "permission denied")
		return
	}
	if err != nil {
		fail(w, 503, "audit log unavailable")
		return
	}
	if paged {
		send(w, 200, result)
	} else {
		send(w, 200, result.Items)
	}
}
