package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	a.passwordMu.Lock()
	if time.Since(a.passwordWindow) >= time.Minute {
		a.passwordWindow = time.Now()
		a.passwordAttempts = 0
	}
	a.passwordAttempts++
	allowed := a.passwordAttempts <= 10
	a.passwordMu.Unlock()
	if !allowed {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "too many password attempts; retry in a minute")
		return
	}
	select {
	case a.loginSlots <- struct{}{}:
		defer func() { <-a.loginSlots }()
	default:
		fail(w, 429, "authentication busy; retry shortly")
		return
	}
	var input struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(w, r, &input) {
		return
	}
	if len(input.New) < 12 || len(input.New) > 72 {
		fail(w, 400, "new password must be between 12 and 72 bytes")
		return
	}
	u := r.Context().Value(userKey{}).(database.User)
	hash, err := a.store.PasswordHash(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "password change unavailable")
		return
	}
	if len(input.Current) > 72 || !security.VerifyPassword(hash, input.Current) {
		fail(w, 403, "current password is incorrect")
		return
	}
	replacement, err := security.HashPassword(input.New)
	if err == nil {
		err = a.store.ChangePassword(r.Context(), u.ID, hash, replacement, u.ID, "auth.password.change")
	}
	if errors.Is(err, database.ErrPasswordChanged) {
		fail(w, 409, "account changed; sign in again")
		return
	}
	if err != nil {
		fail(w, 503, "password change unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "hiveops_session", Value: "", Path: "/", HttpOnly: true, Secure: a.config.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}
