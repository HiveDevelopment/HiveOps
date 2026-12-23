// Package notify sends the owner's automatic messages to game servers, watches
// whether servers still answer and move, and passes chosen news to Discord.
// Game messages are off until an owner turns a server on, and shadow mode never
// sends any.
package notify

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

var ErrSettings = errors.New("invalid message settings")

type settingsError string

func (e settingsError) Error() string { return string(e) }
func (e settingsError) Unwrap() error { return ErrSettings }

type Timed struct {
	Seconds   int      `json:"seconds"`
	Messages  []string `json:"messages"`
	FeedURL   string   `json:"feed_url"`
	FeedItems int      `json:"feed_items"` // 0 is all of them
}

// Welcome texts are off while empty.
type Welcome struct {
	Player   string `json:"player"`   // told to whoever joined
	Everyone string `json:"everyone"` // announces ordinary players
	Staff    string `json:"staff"`    // announces Trusted players and staff
	Flagged  bool   `json:"flagged"`  // tells online staff about flagged players
}
type Streak struct {
	Count int    `json:"count"`
	Text  string `json:"text"`
}
type Streaks struct {
	Kills   []Streak `json:"kills"`
	Deaths  []Streak `json:"deaths"`
	Suicide string   `json:"suicide"`
}
type Alerts struct {
	Connection   bool `json:"connection"`
	FailedChecks int  `json:"failed_checks"`
	FrozenHours  int  `json:"frozen_hours"` // 0 is off
}
type Settings struct {
	Timed   Timed   `json:"timed"`
	Welcome Welcome `json:"welcome"`
	Streaks Streaks `json:"streaks"`
	Alerts  Alerts  `json:"alerts"`
}

// The message period and the two hours without activity are the inspected
// IW4MAdmin defaults. HiveOps ships no message texts. Three failed checks are its
// own choice, because one lost UDP packet does not mean a lost server.
func defaults() Settings {
	return Settings{
		Timed:   Timed{Seconds: 60, Messages: []string{}},
		Streaks: Streaks{Kills: []Streak{}, Deaths: []Streak{}},
		Alerts:  Alerts{Connection: true, FailedChecks: 3, FrozenHours: 2},
	}
}

type compiled struct {
	Settings
	servers map[string]database.MessageServer
	kills   map[int]string
	deaths  map[int]string
	feed    bool // some message shows news
}

const (
	maxText  = 200
	maxLines = 5
)

var token = regexp.MustCompile(`(?i)\{\{([A-Z]+)\}\}`)
var timedTokens = map[string]bool{"TOTALPLAYERS": true, "VERSION": true, "NEXTMAP": true, "ADMINS": true, "FEED": true}
var welcomeTokens = map[string]bool{"CLIENTNAME": true, "CLIENTLEVEL": true, "CLIENTLOCATION": true, "TIMESCONNECTED": true}

func uses(text, name string) bool {
	for _, m := range token.FindAllStringSubmatch(text, -1) {
		if strings.EqualFold(m[1], name) {
			return true
		}
	}
	return false
}

// text checks one message. Unknown tokens are refused, so a typing mistake or a
// token that HiveOps does not support never shows up in game.
func text(message, what string, lines int, known map[string]bool) (string, error) {
	message = strings.TrimSpace(strings.ReplaceAll(message, "\r\n", "\n"))
	parts := strings.Split(message, "\n")
	if len(parts) > lines {
		return "", settingsError(what + ": use fewer lines")
	}
	for i, part := range parts {
		if parts[i] = strings.TrimSpace(part); !utf8.ValidString(part) || utf8.RuneCountInString(part) > maxText || strings.ContainsFunc(part, unicode.IsControl) {
			return "", settingsError(what + ": each line can have at most 200 characters")
		}
	}
	for _, m := range token.FindAllStringSubmatch(message, -1) {
		if !known[strings.ToUpper(m[1])] {
			return "", settingsError(what + ": " + m[0] + " is not supported here")
		}
	}
	return strings.Join(parts, "\n"), nil
}

func messages(list []string) ([]string, error) {
	if len(list) > 100 {
		return nil, settingsError("use at most 100 timed messages")
	}
	kept := []string{}
	for _, v := range list {
		v, err := text(v, "Timed messages", maxLines, timedTokens)
		if err != nil {
			return nil, err
		}
		if v != "" {
			kept = append(kept, v)
		}
	}
	return kept, nil
}

func streaks(list []Streak) ([]Streak, map[int]string, error) {
	kept, found := []Streak{}, map[int]string{}
	if len(list) > 50 {
		return nil, nil, settingsError("use at most 50 streak messages")
	}
	for _, v := range list {
		var err error
		if v.Text, err = text(v.Text, "Streak messages", 1, nil); err != nil {
			return nil, nil, err
		}
		if v.Text == "" {
			continue
		}
		if v.Count < 2 || v.Count > 1000 || found[v.Count] != "" {
			return nil, nil, settingsError("give each streak its own length from 2 to 1000")
		}
		kept, found[v.Count] = append(kept, v), v.Text
	}
	return kept, found, nil
}

func compile(v Settings, servers []database.MessageServer) (*compiled, error) {
	var err error
	c := &compiled{servers: map[string]database.MessageServer{}}
	if v.Timed.Messages, err = messages(v.Timed.Messages); err != nil {
		return nil, err
	}
	for _, field := range []*string{&v.Welcome.Player, &v.Welcome.Everyone, &v.Welcome.Staff} {
		if *field, err = text(*field, "Welcome messages", 3, welcomeTokens); err != nil {
			return nil, err
		}
	}
	if v.Streaks.Kills, c.kills, err = streaks(v.Streaks.Kills); err != nil {
		return nil, err
	}
	if v.Streaks.Deaths, c.deaths, err = streaks(v.Streaks.Deaths); err != nil {
		return nil, err
	}
	if v.Streaks.Suicide, err = text(v.Streaks.Suicide, "Streak messages", 1, nil); err != nil {
		return nil, err
	}
	v.Timed.FeedURL = strings.TrimSpace(v.Timed.FeedURL)
	if v.Timed.FeedURL != "" {
		u, err := url.Parse(v.Timed.FeedURL)
		if err != nil || len(v.Timed.FeedURL) > 500 || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
			return nil, settingsError("the news feed needs a full http or https address without a password")
		}
	}
	switch {
	case v.Timed.Seconds < 60 || v.Timed.Seconds > 86400:
		return nil, settingsError("send timed messages every 60 to 86400 seconds")
	case v.Timed.FeedItems < 0 || v.Timed.FeedItems > 100:
		return nil, settingsError("show at most 100 news items, or 0 for all")
	case v.Alerts.FailedChecks < 1 || v.Alerts.FailedChecks > 20:
		return nil, settingsError("wait for 1 to 20 failed checks")
	case v.Alerts.FrozenHours < 0 || v.Alerts.FrozenHours > 168:
		return nil, settingsError("use 1 to 168 hours without activity, or 0 to turn this off")
	}
	news := func(list []string) {
		for _, message := range list {
			c.feed = c.feed || uses(message, "FEED")
		}
	}
	news(v.Timed.Messages)
	for _, server := range servers {
		if server.Messages, err = messages(server.Messages); err != nil {
			return nil, err
		}
		news(server.Messages)
		c.servers[server.ServerID] = server
	}
	if c.feed && v.Timed.FeedURL == "" {
		return nil, settingsError("add the address of the news feed, or remove {{FEED}}")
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
		return v, errors.New("stored message settings are unreadable")
	}
	return v, nil
}
