package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/HiveSoftware/HiveOps/internal/mapshape"
)

func liveAfter(w http.ResponseWriter, r *http.Request) (int64, bool) {
	text := r.URL.Query().Get("after")
	if text == "" {
		return 0, true
	}
	after, err := strconv.ParseInt(text, 10, 64)
	if err != nil || after < 0 {
		fail(w, 400, "after must be a number")
		return 0, false
	}
	return after, true
}

// liveMatch is for staff, who see the match as it happens.
func (a *API) liveMatch(w http.ResponseWriter, r *http.Request) {
	after, ok := liveAfter(w, r)
	if !ok {
		return
	}
	send(w, 200, a.script.LiveMatch(r.PathValue("id"), after, false))
}

// showsLive reports whether everybody may watch a server. It names the players,
// so the server has to publish its roster too.
func (a *API) showsLive(published, roster bool, server string) bool {
	return a.script != nil && published && roster && a.script.PublicLive(server)
}

func (a *API) publicLiveMatch(w http.ResponseWriter, r *http.Request) {
	after, ok := liveAfter(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	policy, err := a.store.Publication(r.Context(), id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, 503, "server unavailable")
		return
	}
	if err != nil || !a.showsLive(policy.Published, policy.Roster, id) {
		fail(w, 404, "this server does not show its live match")
		return
	}
	server, err := a.store.Server(r.Context(), id)
	if err != nil {
		fail(w, 503, "server unavailable")
		return
	}
	v := a.script.LiveMatch(id, after, true)
	v.Name = server.Name
	allowed := map[string]bool{}
	if policy.Profiles {
		seen, ids := map[string]bool{}, []string{}
		for _, second := range v.Seconds {
			for _, p := range second.Players {
				if p.PlayerID != "" && !seen[p.PlayerID] {
					seen[p.PlayerID] = true
					ids = append(ids, p.PlayerID)
				}
			}
		}
		if allowed, err = a.store.PublishedPlayerIDs(r.Context(), ids); err != nil {
			fail(w, 503, "profile links unavailable")
			return
		}
	}
	for i, second := range v.Seconds {
		players := append(second.Players[:0:0], second.Players...) // the original stays in memory
		for k := range players {
			if !allowed[players[k].PlayerID] {
				players[k].PlayerID = ""
			}
		}
		v.Seconds[i].Players = players
	}
	send(w, 200, v)
}

// mapDrawing serves a drawing that the owner made from their own game files.
func (a *API) mapDrawing(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("map")
	if !safeMapName.MatchString(name) {
		fail(w, 404, "no drawing of this map")
		return
	}
	a.drawing(w, r, name+mapshape.Extension, "no drawing of this map")
}

// liveFigures serves the soldiers and weapons that were drawn with the maps.
func (a *API) liveFigures(w http.ResponseWriter, r *http.Request) {
	a.drawing(w, r, mapshape.FiguresFile, "no soldiers were drawn")
}

func (a *API) drawing(w http.ResponseWriter, r *http.Request, file, missing string) {
	f, err := os.Open(filepath.Join(a.config.DataDir, mapshape.Folder, file))
	if err != nil {
		fail(w, 404, missing)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		fail(w, 404, missing)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("ETag", `"`+strconv.FormatInt(info.ModTime().UnixNano(), 36)+"-"+strconv.FormatInt(info.Size(), 36)+`"`)
	http.ServeContent(w, r, "", info.ModTime(), f)
}
