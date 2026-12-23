package rcon

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// ErrNoScript means the server answered but its HiveOps game script did not.
var ErrNoScript = errors.New("the HiveOps game script did not answer")

var (
	scriptVerb   = regexp.MustCompile(`^[a-z]{1,16}$`)
	scriptGUID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	scriptAnswer = regexp.MustCompile(`^([0-9a-f]{8})\|(ok|no)\|([a-z]{1,16})$`)
)

// ScriptID is a fresh name for one exchange with the game script.
func ScriptID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Script asks the HiveOps game script to act on the player in a slot and returns
// whether it did, with its one-word detail. The script refuses unless the player
// in that slot still has this identity. argument is one line of checked text.
func (c *Console) Script(verb string, slot int, guid, argument string) (bool, string, error) {
	if !scriptVerb.MatchString(verb) || slot < 0 || slot > 63 || !scriptGUID.MatchString(guid) {
		return false, "", ErrNotSent
	}
	// The script splits on bars and drops empty parts.
	if argument = strings.TrimSpace(GameText(strings.ReplaceAll(argument, "|", " "), messageLimit)); argument == "" {
		argument = "-"
	}
	id := ScriptID()
	if _, err := c.send(`set hiveops_command "` + strings.Join([]string{id, verb, strconv.Itoa(slot), guid, argument}, "|") + `"`); err != nil {
		return false, "", err
	}
	for range 2 {
		text, err := c.Dvar("hiveops_result")
		if errors.Is(err, ErrNotSent) {
			// The request itself went out, so its outcome is unknown.
			return false, "", ErrNoAnswer
		}
		if m := scriptAnswer.FindStringSubmatch(text); err == nil && m != nil && m[1] == id {
			return m[2] == "ok", m[3], nil
		}
	}
	// Without the script the request would wait until a map loads one.
	if _, err := c.send(`set hiveops_command ""`); err != nil {
		return false, "", ErrNoAnswer
	}
	return false, "", ErrNoScript
}

// WatchRadar keeps the script publishing positions for this many seconds.
func (c *Console) WatchRadar(seconds int) error {
	_, err := c.send("set hiveops_radar " + strconv.Itoa(min(max(seconds, 0), 60)))
	return err
}

// Probe asks the script to write one identifier to the game log. sending runs
// right before the request leaves, after any wait between requests.
func (c *Console) Probe(id string, sending func()) error {
	if !scriptGUID.MatchString(id) || c.requests > 0 && !c.engine.pause(c.ctx) {
		return ErrNotSent
	}
	c.requests = 0
	sending()
	_, err := c.send("set hiveops_probe " + id)
	return err
}

// ownDvar reports whether a request only touches the game script's own settings.
func ownDvar(text string) bool {
	return strings.HasPrefix(strings.TrimPrefix(text, "set "), "hiveops_") && !strings.ContainsAny(text, ";\n\r")
}
