package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

func (a *API) siteReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.site == nil {
			fail(w, 503, "website settings are unavailable")
			return
		}
		next(w, r)
	}
}

func (a *API) requiresTwoFactor() bool { return a.site != nil && a.site.Settings().RequireTwoFactor }

// me tells the website who is signed in and which pages to offer. The server
// checks every request again.
func (a *API) me(w http.ResponseWriter, r *http.Request) { a.sendMe(w, r, currentUser(r)) }

func (a *API) sendMe(w http.ResponseWriter, r *http.Request, u database.User) {
	v, err := a.store.TwoFactor(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "account unavailable")
		return
	}
	send(w, 200, struct {
		database.User
		Permissions []string `json:"permissions"`
		TwoFactor   bool     `json:"two_factor"`
		MustEnroll  bool     `json:"must_enroll"`
	}{u, a.store.Permissions(u.Role), v.On(), !v.On() && a.requiresTwoFactor()})
}

// enrolled keeps an account that still has to set up two-factor login to its own
// account pages.
func (a *API) enrolled(w http.ResponseWriter, r *http.Request, u database.User) bool {
	if !a.requiresTwoFactor() || strings.HasPrefix(r.URL.Path, "/api/auth/") || strings.HasPrefix(r.URL.Path, "/api/account/") {
		return true
	}
	v, err := a.store.TwoFactor(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "authentication temporarily unavailable")
		return false
	}
	if !v.On() {
		fail(w, 403, "set up two-factor login under My account first")
		return false
	}
	return true
}

func twoFactorBinding(user string) string { return "HiveOps/TwoFactor/v1\x00" + user }

// secondFactor runs after the password or game code was right.
func (a *API) secondFactor(w http.ResponseWriter, r *http.Request, u database.User, code string) bool {
	v, err := a.store.TwoFactor(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "authentication temporarily unavailable")
		return false
	}
	if !v.On() {
		return true
	}
	if strings.TrimSpace(code) == "" {
		send(w, 401, map[string]any{"error": "enter the code from your authenticator app", "two_factor": true})
		return false
	}
	ok, err := a.checkCode(r, u.ID, v, code)
	if err != nil {
		fail(w, 503, "two-factor login is unavailable; the host needs the same credential key as before")
		return false
	}
	if !ok {
		send(w, 401, map[string]any{"error": "that code is wrong, expired or was already used", "two_factor": true})
	}
	return ok
}

func (a *API) checkCode(r *http.Request, user string, v database.TwoFactor, code string) (bool, error) {
	if len(code) > 32 {
		return false, nil
	}
	secret, err := a.vault.Open(v.Secret, twoFactorBinding(user))
	if err == nil {
		defer clear(secret)
		if step, ok := security.CheckTOTP(string(secret), code, time.Now()); ok {
			return a.store.SpendStep(r.Context(), user, step)
		}
	}
	// Backup codes keep working when the key is lost.
	ok, spendErr := a.store.SpendBackupCode(r.Context(), user, security.BackupCodeHash(user, code))
	if spendErr != nil || ok {
		return ok, spendErr
	}
	return false, err
}

// verified asks for the password again, under the same limits as signing in.
func (a *API) verified(w http.ResponseWriter, r *http.Request, password string) bool {
	if !a.admitLogin(w) {
		return false
	}
	select {
	case a.loginSlots <- struct{}{}:
		defer func() { <-a.loginSlots }()
	default:
		fail(w, 429, "authentication busy; retry shortly")
		return false
	}
	hash, err := a.store.PasswordHash(r.Context(), currentUser(r).ID)
	if err != nil {
		fail(w, 503, "account unavailable")
		return false
	}
	if len(password) > 72 || !security.VerifyPassword(hash, password) {
		fail(w, 403, "your password is incorrect")
		return false
	}
	return true
}

func (a *API) accountSecurity(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	v, err := a.store.TwoFactor(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "account unavailable")
		return
	}
	keys, err := a.store.APIKeys(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "account unavailable")
		return
	}
	player, err := a.store.LinkedPlayer(r.Context(), u.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, 503, "account unavailable")
		return
	}
	send(w, 200, map[string]any{
		"two_factor": v.On(), "backup_codes_left": v.CodesLeft(), "two_factor_available": a.vault != nil, "two_factor_required": a.requiresTwoFactor(),
		"keys_allowed": a.store.Allowed(u.Role, "api.use"), "keys": keys,
		"player_id": player, "pictures": a.site != nil && a.site.Settings().Pictures,
	})
}

func (a *API) startTwoFactor(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &input) || !a.verified(w, r, input.Password) {
		return
	}
	if a.vault == nil {
		fail(w, 409, "the host needs a credential key first, so the secret can be stored encrypted")
		return
	}
	u, secret := currentUser(r), security.NewTOTPSecret()
	sealed, err := a.vault.Seal([]byte(secret), twoFactorBinding(u.ID))
	if err == nil {
		err = a.store.StartTwoFactor(r.Context(), u.ID, sealed)
	}
	if errors.Is(err, database.ErrTwoFactor) {
		fail(w, 409, err.Error())
		return
	}
	if err != nil {
		fail(w, 503, "two-factor login could not be set up")
		return
	}
	issuer := "HiveOps"
	if a.site != nil && a.site.Settings().Name != "" {
		issuer = a.site.Settings().Name
	}
	send(w, 200, map[string]string{"secret": secret, "address": security.TOTPAddress(issuer, u.Username, secret)})
}

func (a *API) confirmTwoFactor(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &input) || !a.admitLogin(w) {
		return
	}
	u := currentUser(r)
	v, err := a.store.TwoFactor(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "account unavailable")
		return
	}
	if v.Secret == "" || v.On() {
		fail(w, 409, "start setting up two-factor login again")
		return
	}
	secret, err := a.vault.Open(v.Secret, twoFactorBinding(u.ID))
	if err != nil {
		fail(w, 409, "start setting up two-factor login again")
		return
	}
	defer clear(secret)
	step, ok := security.CheckTOTP(string(secret), input.Code, time.Now())
	if !ok {
		fail(w, 400, "that code does not match; check the clock on your phone and try the next code")
		return
	}
	codes, hashes := security.NewBackupCodes(u.ID, 10)
	session := ""
	if c, err := r.Cookie("hiveops_session"); err == nil {
		session = security.HashToken(c.Value)
	}
	if err = a.store.ConfirmTwoFactor(r.Context(), u.ID, v.Secret, step, hashes, session); errors.Is(err, database.ErrTwoFactor) {
		fail(w, 409, "start setting up two-factor login again")
		return
	} else if err != nil {
		fail(w, 503, "two-factor login could not be turned on")
		return
	}
	send(w, 200, map[string]any{"backup_codes": codes})
}

func (a *API) removeTwoFactor(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &input) || !a.verified(w, r, input.Password) {
		return
	}
	u := currentUser(r)
	v, err := a.store.TwoFactor(r.Context(), u.ID)
	if err != nil {
		fail(w, 503, "account unavailable")
		return
	}
	if !v.On() {
		fail(w, 409, "two-factor login is not on")
		return
	}
	if ok, err := a.checkCode(r, u.ID, v, input.Code); err != nil || !ok {
		fail(w, 403, "that code is wrong, expired or was already used")
		return
	}
	if err = a.store.RemoveTwoFactor(r.Context(), u.ID, u.ID); err != nil {
		fail(w, 503, "two-factor login could not be turned off")
		return
	}
	w.WriteHeader(204)
}

// resetTwoFactor helps somebody who lost their phone and backup codes.
func (a *API) resetTwoFactor(w http.ResponseWriter, r *http.Request) {
	actor, id := currentUser(r), r.PathValue("id")
	if id == actor.ID {
		fail(w, 409, "turn off your own two-factor login under My account")
		return
	}
	err := a.store.RemoveTwoFactor(r.Context(), actor.ID, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "two-factor login is not on for that account")
	case err != nil:
		fail(w, 503, "two-factor login could not be reset")
	default:
		w.WriteHeader(204)
	}
}

func (a *API) setPicture(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &input) {
		return
	}
	player, err := a.store.LinkedPlayer(r.Context(), currentUser(r).ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && player == "" {
		fail(w, 409, chat.ErrNotLinked.Error())
		return
	}
	hash := ""
	if err == nil && strings.TrimSpace(input.Email) != "" {
		var ok bool
		if hash, ok = site.PictureHash(input.Email); !ok || !a.site.Settings().Pictures {
			fail(w, 400, "profile pictures are off, or that is not an email address")
			return
		}
	}
	if err == nil {
		err = a.store.SetPicture(r.Context(), player, hash, time.Now().UnixMilli())
	}
	if err != nil {
		fail(w, 503, "the picture could not be saved")
		return
	}
	w.WriteHeader(204)
}

// API keys.

const keyPrefix = "hiveops_"

// readable lists every request a key can make. Addresses, connection history,
// notes, settings and anything that changes something are left out on purpose.
var readable = map[string]bool{
	"GET /api/auth/me": true, "GET /api/servers": true, "GET /api/server-states": true, "GET /api/overview": true,
	"GET /api/players": true, "GET /api/players/{player}": true, "GET /api/penalties": true, "GET /api/chat": true,
	"GET /api/chat/context": true, "GET /api/staff-list": true, "GET /api/tags": true, "GET /api/alerts": true, "GET /api/reports": true,
}

func (a *API) keyAuth(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(key, keyPrefix) || len(key) > 128 {
		fail(w, 401, "that API key is not valid")
		return
	}
	a.keyMu.Lock()
	now := time.Now()
	if now.Sub(a.keyWindow) >= time.Second {
		a.keyWindow, a.keyRequests = now, 0
	}
	a.keyRequests++
	limited := a.keyRequests > 20
	a.keyMu.Unlock()
	if limited {
		w.Header().Set("Retry-After", "1")
		fail(w, 429, "too many API requests; retry in a second")
		return
	}
	if !readable[r.Pattern] {
		fail(w, 403, "API keys cannot use this request")
		return
	}
	u, err := a.store.KeyOwner(r.Context(), security.HashToken(key))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 401, "that API key is not valid")
		return
	}
	if err != nil {
		fail(w, 503, "authentication temporarily unavailable")
		return
	}
	if !security.KnownRole(u.Role) || !a.store.Allowed(u.Role, "api.use") {
		fail(w, 403, "this account can no longer use API keys")
		return
	}
	if !a.enrolled(w, r, u) {
		return
	}
	next(w, r.WithContext(withUser(r, u)))
}

func (a *API) addKey(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !decode(w, r, &input) || !a.verified(w, r, input.Password) {
		return
	}
	key := keyPrefix + security.Token()
	err := a.store.AddAPIKey(r.Context(), currentUser(r).ID, input.Name, security.HashToken(key))
	if errors.Is(err, database.ErrKeyInput) {
		fail(w, 400, err.Error())
		return
	}
	if err != nil {
		fail(w, 503, "the key could not be created")
		return
	}
	send(w, 201, map[string]string{"key": key})
}

func (a *API) deleteKey(w http.ResponseWriter, r *http.Request) {
	err := a.store.DeleteAPIKey(r.Context(), currentUser(r).ID, r.PathValue("key"))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "key not found")
		return
	}
	if err != nil {
		fail(w, 503, "the key could not be removed")
		return
	}
	w.WriteHeader(204)
}
