package httpapi

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func (a *API) require(permission string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := r.Context().Value(userKey{}).(database.User)
		if !ok || !a.store.Allowed(u.Role, permission) {
			fail(w, 403, "permission denied")
			return
		}
		next(w, r)
	}
}

func (a *API) staff(w http.ResponseWriter, r *http.Request) {
	rows, err := a.store.DB.QueryContext(r.Context(), `SELECT id,username,role FROM users ORDER BY username LIMIT 100`)
	if err != nil {
		fail(w, 503, "staff list unavailable")
		return
	}
	users := make([]database.User, 0)
	for rows.Next() {
		var u database.User
		if err := rows.Scan(&u.ID, &u.Username, &u.Role); err != nil {
			rows.Close()
			fail(w, 503, "staff list unavailable")
			return
		}
		users = append(users, u)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		fail(w, 503, "staff list unavailable")
		return
	}
	protected, err := a.store.TwoFactorAccounts(r.Context())
	if err != nil {
		fail(w, 503, "staff list unavailable")
		return
	}
	type account struct {
		database.User
		TwoFactor bool `json:"two_factor"`
	}
	result := make([]account, 0, len(users))
	for _, u := range users {
		result = append(result, account{u, protected[u.ID]})
	}
	send(w, 200, result)
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9_.-]{3,64}$`)

func (a *API) addStaff(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !decode(w, r, &input) {
		return
	}
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	if !usernamePattern.MatchString(input.Username) || (input.Role != "viewer" && input.Role != "moderator" && input.Role != "admin") {
		fail(w, 400, "provide a valid username and viewer, moderator or admin role")
		return
	}
	select {
	case a.loginSlots <- struct{}{}:
		defer func() { <-a.loginSlots }()
	default:
		fail(w, 429, "password service busy; retry shortly")
		return
	}
	hash, err := security.HashPassword(input.Password)
	if err != nil {
		fail(w, 400, "password must be between 12 and 72 bytes")
		return
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "staff account could not be created")
		return
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		fail(w, 503, "staff account could not be created")
		return
	}
	if count >= 100 {
		fail(w, 409, "staff account limit reached")
		return
	}
	u := database.User{ID: security.Token(), Username: input.Username, Role: input.Role}
	_, err = tx.ExecContext(r.Context(), a.store.Bind(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`), u.ID, u.Username, hash, u.Role, time.Now().Unix())
	if err != nil {
		fail(w, 409, "staff account could not be created; check for a duplicate username")
		return
	}
	actor := r.Context().Value(userKey{}).(database.User)
	if err = a.audit(r.Context(), tx, actor.ID, "staff.create", u.ID); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "staff account could not be created")
		return
	}
	send(w, 201, u)
}
func (a *API) deleteStaff(w http.ResponseWriter, r *http.Request) {
	actor := r.Context().Value(userKey{}).(database.User)
	id := r.PathValue("id")
	if id == actor.ID {
		fail(w, 409, "you cannot remove your own account")
		return
	}
	a.mutationMu.Lock()
	defer a.mutationMu.Unlock()
	tx, err := a.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 503, "staff account could not be removed")
		return
	}
	defer tx.Rollback()
	// Owners cannot be removed through this endpoint. Staff session rows cascade.
	result, err := tx.ExecContext(r.Context(), a.store.Bind(`DELETE FROM users WHERE id=? AND role<>?`), id, "owner")
	if err != nil {
		fail(w, 503, "staff account could not be removed")
		return
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		fail(w, 404, "staff account not found or protected owner")
		return
	}
	if err = a.audit(r.Context(), tx, actor.ID, "staff.delete", id); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 503, "staff account could not be removed")
		return
	}
	w.WriteHeader(204)
}
