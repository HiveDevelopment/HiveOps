package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
)

// pluginPages says which pages plugins stand in for, as far as the reader may know.
// Without an answer, the pages of HiveOps itself are shown.
func (a *API) pluginPages(ctx context.Context, actor string) map[string]plugin.Page {
	if a.plugins == nil || !a.plugins.Replacing() {
		return map[string]plugin.Page{}
	}
	servers, err := a.store.StatServers(ctx, database.StatScope{Actor: actor})
	if err != nil {
		return map[string]plugin.Page{}
	}
	return a.plugins.Pages(servers)
}

func (a *API) staffPluginPages(w http.ResponseWriter, r *http.Request) {
	send(w, 200, a.pluginPages(r.Context(), currentUser(r).ID))
}

// sendPluginData answers a page of a plugin, or changes something on it when there
// is a body.
func (a *API) sendPluginData(w http.ResponseWriter, r *http.Request, u *database.User, body json.RawMessage) {
	request := plugin.Request{Path: r.PathValue("path"), Query: r.URL.Query(), Public: u == nil}
	if u != nil {
		request.Actor, request.May = u.ID, func(permission string) bool { return a.store.Allowed(u.Role, permission) }
	}
	var err error
	if request.Servers, err = a.store.StatServers(r.Context(), database.StatScope{Actor: request.Actor}); err != nil {
		statsFailure(w, err)
		return
	}
	var v any
	if body == nil {
		v, err = a.plugins.Data(r.Context(), r.PathValue("plugin"), request)
	} else {
		v, err = a.plugins.Change(r.Context(), r.PathValue("plugin"), request, body)
	}
	var answer plugin.PageError
	switch {
	case err == nil:
		send(w, 200, v)
	case errors.As(err, &answer):
		if answer.Status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "2")
		}
		fail(w, answer.Status, answer.Text)
	case errors.Is(err, plugin.ErrUnknown):
		fail(w, 404, "page not found")
	default:
		fail(w, 503, "this page is unavailable")
	}
}

// pluginFile serves the script, style and pictures of a plugin's pages. The address
// has a part of the hash of the plugin, so a browser may keep them.
func (a *API) pluginFile(w http.ResponseWriter, r *http.Request) {
	data, kind, ok := a.plugins.WebFile(r.PathValue("plugin"), r.PathValue("version"), r.PathValue("path"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (a *API) publicPluginData(w http.ResponseWriter, r *http.Request) {
	a.sendPluginData(w, r, nil, nil)
}

func (a *API) pluginData(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	u := currentUser(r)
	a.sendPluginData(w, r.WithContext(ctx), &u, nil)
}

func (a *API) changePluginData(w http.ResponseWriter, r *http.Request) {
	var body json.RawMessage
	if !decodeLimit(w, r, &body, 2<<20) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	u := currentUser(r)
	a.sendPluginData(w, r.WithContext(ctx), &u, body)
}
