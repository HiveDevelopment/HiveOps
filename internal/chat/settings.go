// Package chat runs commands that players type in game chat. It recognises them
// only in lines that arrive while a log is being followed, checks the player's
// in-game rank for every command, and answers through the server's RCON queue.
package chat

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

var ErrSettings = errors.New("invalid chat command settings")

type settingsError string

func (e settingsError) Error() string { return string(e) }
func (e settingsError) Unwrap() error { return ErrSettings }

// Override holds an owner's changes to one command.
type Override struct {
	Name     string `json:"name"`
	Alias    string `json:"alias"`
	Rank     int    `json:"rank"`
	Disabled bool   `json:"disabled"`
}

// ReportRule bans a player once enough different players reported them. The
// defaults are those of the inspected IW4MAdmin plugin, which is also off.
type ReportRule struct {
	Enabled   bool   `json:"enabled"`
	Action    string `json:"action"`
	Threshold int    `json:"threshold"`
	Minutes   int64  `json:"minutes"`
}

// Reason is a short word that stands for a full penalty reason.
type Reason struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type Settings struct {
	Prefix          string              `json:"prefix"`
	BroadcastPrefix string              `json:"broadcast_prefix"`
	RequireLogin    bool                `json:"require_login"`
	WebsiteCodes    bool                `json:"website_codes"`
	Rules           []string            `json:"rules"`
	Reasons         []Reason            `json:"reasons"`
	Commands        map[string]Override `json:"commands"`
	Reports         ReportRule          `json:"reports"`
}

// The preset reasons are the inspected IW4MAdmin defaults.
func defaults() Settings {
	return Settings{Prefix: "!", BroadcastPrefix: "@", Rules: []string{}, Reasons: []Reason{{"afk", "Away from keyboard"}, {"ci", "Connection interrupted. Reconnect"}}, Commands: map[string]Override{}, Reports: ReportRule{Action: database.PenaltyTempBan, Threshold: 5, Minutes: 60}}
}

// command is one definition with the owner's changes applied.
type command struct {
	*definition
	Name, Alias string
	Rank        int
	Disabled    bool
}

// compiled is an immutable snapshot used while commands run.
type compiled struct {
	Settings
	servers  map[string]database.ChatServer
	list     []*command
	byName   map[string]*command
	byOrigin map[string]*command
}

var commandWord = regexp.MustCompile(`^[a-z0-9_]{1,24}$`)
var prefixText = regexp.MustCompile("^[!./@#&*+=?~,:-]{1,3}$")

func checkRules(rules []string) ([]string, error) {
	if len(rules) > 10 {
		return nil, settingsError("use at most 10 rules in each list")
	}
	result := []string{}
	for _, rule := range rules {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		if !utf8.ValidString(rule) || utf8.RuneCountInString(rule) > 120 || strings.ContainsFunc(rule, unicode.IsControl) {
			return nil, settingsError("each rule must be one line of at most 120 characters")
		}
		result = append(result, rule)
	}
	return result, nil
}

func checkReasons(list []Reason) ([]Reason, error) {
	if len(list) > 30 {
		return nil, settingsError("use at most 30 preset reasons")
	}
	result, seen := []Reason{}, map[string]bool{}
	for _, v := range list {
		v.Name, v.Text = strings.TrimSpace(v.Name), strings.TrimSpace(v.Text)
		bad := func(text string, limit int) bool {
			return text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit || strings.ContainsFunc(text, unicode.IsControl)
		}
		if bad(v.Name, 24) || bad(v.Text, 200) {
			return nil, settingsError("each preset reason needs a short form of at most 24 characters and a text of at most 200")
		}
		if key := strings.ToLower(v.Name); seen[key] {
			return nil, settingsError("two preset reasons cannot both use " + v.Name)
		} else {
			seen[key] = true
		}
		result = append(result, v)
	}
	return result, nil
}

var ruleNumber = regexp.MustCompile(`(?i)rule([0-9]{1,3})`)

func (c *compiled) rules(server string) []string {
	return append(append([]string{}, c.Rules...), c.servers[server].Rules...)
}

// reason expands a preset, or a rule number such as rule2, the way the inspected
// IW4MAdmin does. Rules are numbered as !rules lists them; an unknown number
// leaves the text as typed.
func (c *compiled) reason(server, text string) string {
	for _, v := range c.Reasons {
		if strings.EqualFold(v.Name, strings.TrimSpace(text)) {
			return v.Text
		}
	}
	if m := ruleNumber.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		if rules := c.rules(server); n >= 1 && n <= len(rules) {
			return rules[n-1]
		}
	}
	return text
}

// giveWay keeps an owner's own command names when a newer HiveOps brings a
// command that wants the same word. The new command takes another one.
func (v *Settings) giveWay() {
	taken := map[string]bool{}
	for _, o := range v.Commands {
		taken[strings.ToLower(o.Name)], taken[strings.ToLower(o.Alias)] = true, true
	}
	delete(taken, "")
	for _, d := range definitions {
		if _, changed := v.Commands[d.Origin]; changed || !taken[d.Origin] && !taken[d.Short] {
			continue
		}
		o := Override{Name: d.Origin, Alias: d.Short, Rank: d.Default}
		if taken[d.Short] {
			o.Alias = ""
		}
		if taken[d.Origin] {
			o.Name += "2"
		}
		v.Commands[d.Origin] = o
	}
}

func compile(v Settings, servers []database.ChatServer) (*compiled, error) {
	if !prefixText.MatchString(v.Prefix) || !prefixText.MatchString(v.BroadcastPrefix) || strings.HasPrefix(v.Prefix, v.BroadcastPrefix) || strings.HasPrefix(v.BroadcastPrefix, v.Prefix) {
		return nil, settingsError("use two different prefixes of 1 to 3 punctuation characters, neither starting with the other")
	}
	var err error
	if v.Rules, err = checkRules(v.Rules); err != nil {
		return nil, err
	}
	if v.Reasons, err = checkReasons(v.Reasons); err != nil {
		return nil, err
	}
	if v.Reports.Action != database.PenaltyTempBan && v.Reports.Action != database.PenaltyBan || v.Reports.Threshold < 2 || v.Reports.Threshold > 50 || v.Reports.Minutes < 1 || v.Reports.Minutes > 30*24*60 {
		return nil, settingsError("the report rule needs a ban type, 2 to 50 players and 1 minute to 30 days")
	}
	c := &compiled{Settings: v, servers: map[string]database.ChatServer{}, byName: map[string]*command{}, byOrigin: map[string]*command{}}
	changes := map[string]Override{}
	for i := range definitions {
		d := &definitions[i]
		item := &command{definition: d, Name: d.Origin, Alias: d.Short, Rank: d.Default}
		if o, ok := v.Commands[d.Origin]; ok {
			o.Name, o.Alias = strings.ToLower(strings.TrimSpace(o.Name)), strings.ToLower(strings.TrimSpace(o.Alias))
			if !commandWord.MatchString(o.Name) || o.Alias != "" && !commandWord.MatchString(o.Alias) {
				return nil, settingsError("command names use 1 to 24 letters, digits or underscores")
			}
			if _, known := database.RankNames[o.Rank]; !known || d.Fixed && o.Rank != d.Default {
				return nil, settingsError("the rank for " + d.Origin + " cannot be set to that")
			}
			item.Name, item.Alias, item.Rank, item.Disabled = o.Name, o.Alias, o.Rank, o.Disabled
			if item.Name != d.Origin || item.Alias != d.Short || item.Rank != d.Default || item.Disabled {
				changes[d.Origin] = o
			}
		}
		for _, word := range []string{item.Name, item.Alias} {
			if word == "" {
				continue
			}
			if c.byName[word] != nil {
				return nil, settingsError("two commands cannot both use " + word)
			}
			c.byName[word] = item
		}
		c.byOrigin[d.Origin] = item
		c.list = append(c.list, item)
	}
	for name := range v.Commands {
		if c.byOrigin[name] == nil {
			return nil, settingsError("unknown command " + name)
		}
	}
	c.Commands = changes
	for _, server := range servers {
		if server.Rules, err = checkRules(server.Rules); err != nil {
			return nil, err
		}
		c.servers[server.ServerID] = server
	}
	return c, nil
}

func decode(payload string) (Settings, error) {
	v := defaults()
	if payload == "" {
		return v, nil
	}
	if err := json.Unmarshal([]byte(payload), &v); err != nil {
		return v, errors.New("stored chat command settings are unreadable")
	}
	return v, nil
}
