// Package protection reads player addresses from the server's own player list and
// applies the owner's automatic rules: names, reserved slots, banned ranges, ban
// evasion, VPNs and language. Everything is off until an owner turns it on, and
// shadow mode only records what would have happened.
package protection

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

var ErrSettings = errors.New("invalid protection settings")

type settingsError string

func (e settingsError) Error() string { return string(e) }
func (e settingsError) Unwrap() error { return ErrSettings }

const (
	VPNOff     = "off"
	VPNList    = "list"    // the owner's own file of ranges; nothing leaves HiveOps
	VPNXDefcon = "xdefcon" // sends each new player address to api.xdefcon.com
)

type Addresses struct {
	Record   bool `json:"record"`
	KeepDays int  `json:"keep_days"`
}
type Evasion struct {
	Enabled bool `json:"enabled"`
	// MatchDays bounds how long ago a banned player may have used an address.
	// Providers hand addresses on to other customers.
	MatchDays int `json:"match_days"`
}
type Names struct {
	Enabled   bool     `json:"enabled"`
	MinLength int      `json:"min_length"`
	Blocked   []string `json:"blocked"`
}
type Language struct {
	Enabled  bool     `json:"enabled"`
	Names    bool     `json:"names"`
	Warnings int      `json:"warnings"`
	Words    []string `json:"words"`
}
type Settings struct {
	Addresses    Addresses `json:"addresses"`
	Evasion      Evasion   `json:"evasion"`
	Names        Names     `json:"names"`
	Language     Language  `json:"language"`
	VPN          string    `json:"vpn"`
	AnnounceBans bool      `json:"announce_bans"`
}

// The name length, blocked names and number of language warnings are the inspected
// IW4MAdmin defaults. The day limits are HiveOps's own.
func defaults() Settings {
	return Settings{
		Addresses: Addresses{KeepDays: 90},
		Evasion:   Evasion{MatchDays: 30},
		Names:     Names{MinLength: 3, Blocked: []string{"Unknown Soldier", "VickNet", "UnknownSoldier", "CHEATER", "Play77"}},
		Language:  Language{Names: true, Warnings: 2, Words: []string{}},
		VPN:       VPNOff,
	}
}

type compiled struct {
	Settings
	servers map[string]database.ProtectionServer
	blocked []*regexp.Regexp
	words   []*regexp.Regexp
}

// patterns accepts plain words and regular expressions. Go's engine runs in
// linear time, so no pattern can stall the worker.
func patterns(list []string, what string) ([]string, []*regexp.Regexp, error) {
	if len(list) > 200 {
		return nil, nil, settingsError("use at most 200 " + what)
	}
	kept, result := []string{}, []*regexp.Regexp{}
	for _, text := range list {
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 200 || strings.ContainsFunc(text, unicode.IsControl) {
			return nil, nil, settingsError("each of the " + what + " must be one line of at most 200 characters")
		}
		v, err := regexp.Compile("(?i)" + text)
		if err != nil {
			return nil, nil, settingsError("not a usable pattern: " + text)
		}
		if v.MatchString("") {
			return nil, nil, settingsError("this pattern would match everything: " + text)
		}
		kept, result = append(kept, text), append(result, v)
	}
	return kept, result, nil
}

func compile(v Settings, servers []database.ProtectionServer) (*compiled, error) {
	var err error
	c := &compiled{servers: map[string]database.ProtectionServer{}}
	if v.Names.Blocked, c.blocked, err = patterns(v.Names.Blocked, "blocked names"); err != nil {
		return nil, err
	}
	if v.Language.Words, c.words, err = patterns(v.Language.Words, "filtered words"); err != nil {
		return nil, err
	}
	switch {
	case v.Addresses.KeepDays < 1 || v.Addresses.KeepDays > 730:
		return nil, settingsError("keep addresses for 1 to 730 days")
	case v.Evasion.MatchDays < 1 || v.Evasion.MatchDays > v.Addresses.KeepDays:
		return nil, settingsError("match banned players for at least 1 day, and no longer than addresses are kept")
	case v.Evasion.Enabled && !v.Addresses.Record:
		return nil, settingsError("catching ban evaders needs address history to be on")
	case v.Names.MinLength < 1 || v.Names.MinLength > 15:
		return nil, settingsError("the shortest name must be 1 to 15 characters")
	case v.Language.Warnings < 0 || v.Language.Warnings > 3:
		// A fourth warning in one connection already kicks.
		return nil, settingsError("give 0 to 3 warnings before a kick")
	case v.Language.Enabled && len(c.words) == 0:
		return nil, settingsError("add at least one word before turning the word filter on")
	case v.VPN != VPNOff && v.VPN != VPNList && v.VPN != VPNXDefcon:
		return nil, settingsError("choose off, list or xdefcon for VPN checks")
	}
	for _, server := range servers {
		if server.ReservedSlots < 0 || server.ReservedSlots > 32 {
			return nil, settingsError("reserve 0 to 32 slots")
		}
		c.servers[server.ServerID] = server
	}
	c.Settings = v
	return c, nil
}

func decode(payload string) (Settings, error) {
	v := defaults()
	if payload == "" {
		return v, nil
	}
	if err := json.Unmarshal([]byte(payload), &v); err != nil {
		return v, errors.New("stored protection settings are unreadable")
	}
	return v, nil
}
