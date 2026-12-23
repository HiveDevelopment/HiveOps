package chat

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

// Website passwords are never typed in game: chat is written to the server log.
// Both directions use a random code that works once, expires quickly, allows a
// few attempts, belongs to one identity and lives only in memory.
const (
	gameCodeLife    = 5 * time.Minute
	websiteCodeLife = 2 * time.Minute
	codeAttempts    = 5
	codeLetters     = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var ErrNotLinked = errors.New("an owner has not linked this account to a player yet")

type code struct {
	value   string
	user    string
	expires time.Time
	tries   int
}
type codes struct {
	mu   *sync.Mutex
	game map[string]code // by player: typed in game after signing in on the website
	site map[string]code // by account: typed on the website after asking in game
}

func newCodes() codes { return codes{&sync.Mutex{}, map[string]code{}, map[string]code{}} }

func newCode(length int) string {
	b := make([]byte, length)
	rand.Read(b)
	for i := range b {
		b[i] = codeLetters[int(b[i])%len(codeLetters)]
	}
	return string(b)
}

func (c codes) put(set map[string]code, key, user string, length int, life time.Duration) (string, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, v := range set {
		if now.After(v.expires) {
			delete(set, k)
		}
	}
	v := code{value: newCode(length), user: user, expires: now.Add(life)}
	set[key] = v
	return v.value, v.expires
}

func (c codes) use(set map[string]code, key, typed string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := set[key]
	if !ok || time.Now().After(v.expires) {
		delete(set, key)
		return "", false
	}
	typed = strings.ToUpper(strings.TrimSpace(typed))
	if subtle.ConstantTimeCompare([]byte(typed), []byte(v.value)) == 1 {
		delete(set, key)
		return v.user, true
	}
	if v.tries++; v.tries >= codeAttempts {
		delete(set, key)
	} else {
		set[key] = v
	}
	return "", false
}

// GameCode gives a signed-in staff member a code for the login command. It works
// only for the player an owner linked to that account.
func (s *Service) GameCode(ctx context.Context, user string) (string, time.Time, error) {
	player, err := s.store.LinkedPlayer(ctx, user)
	if err != nil {
		return "", time.Time{}, err
	}
	if player == "" {
		return "", time.Time{}, ErrNotLinked
	}
	value, expires := s.codes.put(s.codes.game, player, user, 6, gameCodeLife)
	return value, expires, nil
}

// RedeemWebsiteCode checks a code that was requested in game. Owners always sign
// in with their password.
func (s *Service) RedeemWebsiteCode(u database.User, typed string) bool {
	if !s.WebsiteCodes() || u.Role == "owner" || u.ID == "" {
		return false
	}
	_, ok := s.codes.use(s.codes.site, u.ID, typed)
	return ok
}
