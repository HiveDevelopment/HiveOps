package httpapi

import (
	"errors"
	"net/http"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/gamescript"
)

func (a *API) scriptReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.script == nil {
			fail(w, 503, "the game script is unavailable")
			return
		}
		next(w, r)
	}
}

func scriptFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, gamescript.ErrSettings):
		fail(w, 400, err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		fail(w, 403, "permission denied")
	default:
		fail(w, 503, "game script records unavailable")
	}
}

func (a *API) scriptSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.script.Overview(r.Context())
	if err != nil {
		scriptFailure(w, err)
		return
	}
	send(w, 200, v)
}

func (a *API) saveScriptSettings(w http.ResponseWriter, r *http.Request) {
	var input gamescript.Document
	if !decodeLimit(w, r, &input, 1<<20) {
		return
	}
	if err := a.script.Save(r.Context(), currentUser(r).ID, input); err != nil {
		scriptFailure(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *API) detections(w http.ResponseWriter, r *http.Request) {
	u, server, ok := a.playerScope(w, r)
	if !ok {
		return
	}
	page, size, _, ok := publicPageRequest(w, r, 25, 100)
	if !ok {
		return
	}
	v, err := a.store.Detections(r.Context(), u, server, page, size)
	if err != nil {
		scriptFailure(w, err)
		return
	}
	send(w, 200, struct {
		database.DirectoryPage[database.Detection]
		Shadow bool `json:"shadow_mode"`
	}{v, a.config.Shadow})
}

// radarServers lists the servers a reader can view that have the script.
func (a *API) radarServers(w http.ResponseWriter, r *http.Request) {
	ids, ok := a.visibleIDs(w, r)
	if !ok {
		return
	}
	result := []string{}
	for id := range ids {
		if a.script.Enabled(id) {
			result = append(result, id)
		}
	}
	send(w, 200, result)
}

func (a *API) serverRadar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	send(w, 200, a.script.Radar(r.PathValue("id")))
}

// radarMap serves an overhead picture from the owner's own map folder. HiveOps
// brings none, because they are part of the game.
func (a *API) radarMap(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("map")
	if name == "mp_fuel2" {
		name = "mp_fuel" // the game's own picture has the older name
	}
	if !safeMapName.MatchString(name) || a.config.MapAssetsDir == "" || !a.mapAsset(w, r, []string{"compass_map_" + name + "@2x.jpg", "compass_map_" + name + ".jpg", "compass_map_" + name + ".png", "compass_map_" + name + ".webp"}) {
		fail(w, 404, "no overhead picture for this map")
	}
}
