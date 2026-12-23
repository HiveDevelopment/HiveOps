package chat

import (
	"cmp"
	"context"
	"errors"
	stdmaps "maps"
	"slices"
	"strings"
)

// Extra is one plugin command. It passes the same checks as every other command
// before Run is called: shadow mode, rank, login, mute and the server's queue.
type Extra struct {
	Name         string
	Rank         int
	Syntax, Text string
	Broadcast    bool // the broadcast prefix shows the answer to everybody
	Private      bool // arguments are never stored
	Run          func(context.Context, Caller) error
}

// Caller is the player who typed a plugin command.
type Caller struct {
	ServerID, ServerName string
	PlayerID, GUID, Name string
	Rank                 int
	Arguments            string
	Prefix               string                      // what commands start with here
	Tell                 func(lines ...string) error // at most six lines
	// Find is the one player on this server that a number, an @identity or a part of
	// a name means. Its error is an answer for the player.
	Find func(term string) (id, name string, err error)
}

// Extras supplies the plugin commands and plugin names of one server.
type Extras interface {
	Commands(server string) []Extra
	Listed(server string) []string
}

// Refuse is an error whose text the player reads; the command did nothing.
func Refuse(text string) error { return refusal(text) }

// Refused reports whether an error is an answer that the player reads.
func Refused(err error) bool { var r refusal; return errors.As(err, &r) }

// CommandWord reports whether a word can be the name of a command.
func CommandWord(word string) bool { return commandWord.MatchString(word) }

// Extras registers the plugins. Call it before Run and before Live.
func (s *Service) Extras(v Extras) { s.extras = v }

// Reserved reports whether a word already belongs to one of HiveOps's own commands,
// which always win over a plugin's.
func (s *Service) Reserved(word string) bool { return s.current.Load().byName[word] != nil }

// additions are a server's plugin commands. Their origin has a prefix, so that no
// plugin command is ever taken for one of HiveOps's own.
func (s *Service) additions(c *compiled, server string) []*command {
	if s.extras == nil {
		return nil
	}
	list := []*command{}
	for _, v := range s.extras.Commands(server) {
		if c.byName[v.Name] != nil {
			continue
		}
		list = append(list, &command{Name: v.Name, Rank: v.Rank, definition: &definition{
			Origin: "plugin:" + v.Name, Default: v.Rank, Fixed: true, Syntax: v.Syntax, Text: v.Text, Broadcast: v.Broadcast, Private: v.Private,
			Run: func(c *call) (string, error) {
				err := v.Run(c.ctx, Caller{ServerID: c.serverID, ServerName: c.serverName, PlayerID: c.me.ID, GUID: c.me.GUID, Name: c.me.Name, Rank: c.me.Rank, Arguments: c.args, Prefix: c.c.Prefix, Tell: c.tell, Find: func(term string) (string, string, error) {
					other := *c
					other.args = term
					p, _, err := other.target(false)
					return p.ID, p.Name, err
				}})
				return "Answered by a plugin", err
			},
		}})
	}
	return list
}

func (s *Service) extra(c *compiled, server, word string) *command {
	for _, v := range s.additions(c, server) {
		if v.Name == word {
			return v
		}
	}
	return nil
}

func (s *Service) commands(c *compiled, server string) []*command {
	return append(slices.Clone(c.list), s.additions(c, server)...)
}

// HelpFor adds the plugin commands of the given servers, by identifier and name.
// The caller passes only servers that the reader may know about.
func (s *Service) HelpFor(servers map[string]string) Help {
	c, result, found := s.current.Load(), s.Help(false), map[string]*CommandInfo{}
	for id, name := range servers {
		for _, v := range s.additions(c, id) {
			if found[v.Name] == nil {
				info := v.info()
				found[v.Name] = &info
			}
			found[v.Name].Only = append(found[v.Name].Only, name)
		}
	}
	for _, name := range slices.Sorted(stdmaps.Keys(found)) {
		slices.SortFunc(found[name].Only, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
		result.Commands = append(result.Commands, *found[name])
	}
	return result
}

func plugins(c *call) (string, error) {
	names := []string{}
	if c.s.extras != nil {
		names = c.s.extras.Listed(c.serverID)
	}
	if len(names) == 0 {
		return "Listed the plugins", c.tell("No plugins are on for this server")
	}
	return "Listed the plugins", c.tell(pack("Plugins:", names)...)
}
