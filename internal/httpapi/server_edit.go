package httpapi

import (
	"database/sql"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

func (a *API) updateServer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name    string `json:"name"`
		Address string `json:"address"`
		Port    int    `json:"port"`
		Game    string `json:"game"`
	}
	if !decode(w, r, &input) {
		return
	}
	v := database.Server{ID: r.PathValue("id"), Name: strings.TrimSpace(input.Name), Address: strings.ToLower(strings.TrimSpace(input.Address)), Port: input.Port, Game: input.Game}
	if len(v.Name) < 1 || len(v.Name) > 120 || v.Port < 1 || v.Port > 65535 || v.Game != "iw4x" || (net.ParseIP(v.Address) == nil && !hostname.MatchString(v.Address)) {
		fail(w, 400, "provide a name, valid host and UDP port, and the iw4x game")
		return
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "server could not be updated")
		return
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(r.Context(), a.store.Bind(`SELECT created_at FROM game_servers WHERE id=?`), v.ID).Scan(&v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "server not found")
		return
	}
	if err != nil {
		fail(w, 503, "server could not be updated")
		return
	}
	_, err = tx.ExecContext(r.Context(), a.store.Bind(`UPDATE game_servers SET name=?,address=?,port=?,game=? WHERE id=?`), v.Name, v.Address, v.Port, v.Game, v.ID)
	if err != nil {
		fail(w, 409, "server could not be updated; check for a duplicate endpoint")
		return
	}
	actor := r.Context().Value(userKey{}).(database.User)
	if err = a.audit(r.Context(), tx, actor.ID, "server.update", v.ID); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "server could not be updated")
		return
	}
	if a.rcon != nil {
		a.rcon.Invalidate(v.ID)
	}
	send(w, 200, v)
}
