package security

import "slices"

// Permissions are capabilities, not a numeric rank. Future game commands must
// explicitly declare their own permission instead of assuming web access grants it.
var permissions = map[string]map[string]bool{
	"viewer":    {"servers.read": true},
	"moderator": {"servers.read": true, "moderation.warn": true, "moderation.kick": true},
	"admin":     {"servers.read": true, "moderation.warn": true, "moderation.kick": true, "moderation.ban": true, "servers.manage": true, "rcon.read": true, "rcon.execute": true},
	"owner":     {"servers.read": true, "moderation.warn": true, "moderation.kick": true, "moderation.ban": true, "moderation.global": true, "chat.configure": true, "protection.configure": true, "script.configure": true, "plugins.configure": true, "messages.configure": true, "site.configure": true, "ranks.manage": true, "servers.publish": true, "servers.create": true, "players.global": true, "servers.manage": true, "staff.manage": true, "rcon.read": true, "rcon.execute": true, "rcon.configure": true},
}

func Allowed(role, permission string) bool { return permissions[role][permission] }
func KnownRole(role string) bool           { _, ok := permissions[role]; return ok }

// Roles an owner can adjust, from least to most trusted.
var Roles = []string{"viewer", "moderator", "admin"}

// Choice is a page or kind of data that an owner can show to, or hide from, each
// role. Ceiling holds the roles that may ever have it, and Default those that
// have it until an owner changes it. Server access still limits every one.
type Choice struct {
	Permission string   `json:"permission"`
	Label      string   `json:"label"`
	Text       string   `json:"text"`
	Ceiling    []string `json:"ceiling"`
	Default    []string `json:"default"`
}

var (
	everyone   = Roles
	moderators = Roles[1:]
	admins     = Roles[2:]
	nobody     = []string{}
)

var Choices = []Choice{
	{"activity.read", "Live activity", "The activity page and each server's collected log records", everyone, everyone},
	{"players.read", "Player directory", "Player search, profiles and past names", everyone, everyone},
	{"players.sessions", "Connection history", "When players joined and left, and playtime", everyone, everyone},
	{"players.addresses", "IP addresses", "Addresses, countries and accounts that share an address", admins, admins},
	{"players.tag", "Tag players", "Add tags to players and remove them", moderators, nobody},
	{"chat.read", "Chat search", "Search old public chat and see what was said around it", everyone, everyone},
	{"commands.read", "Command history", "Which commands players typed in game", everyone, everyone},
	{"penalties.read", "Penalties", "The penalty list and each player's penalties", everyone, everyone},
	{"radar.read", "Live radar", "Where players are on the map right now", everyone, moderators},
	{"detections.read", "Cheat detection", "What the cheat checks found. Moderation must also be granted for the server", moderators, moderators},
	{"notes.read", "Staff notes", "Notes that staff wrote about players", moderators, moderators},
	{"reports.read", "Player reports", "Reports that players sent", everyone, everyone},
	{"alerts.read", "Alerts", "Server lost, restored and frozen alerts", everyone, everyone},
	{"staff.read", "Staff list", "Everybody with an in-game rank", everyone, everyone},
	{"plugins.manage", "Plugin tools", "Change what plugins offer", admins, admins},
	{"audit.read", "Audit log", "What staff changed on servers they can view", moderators, admins},
	{"rcon.console", "Full RCON console", "Send any console command. RCON commands must also be granted for the server", admins, nobody},
	{"api.use", "API keys", "Create keys that let other programs read what the account can read", everyone, admins},
}

// Policy is an owner's changes, by role and then permission. Nil changes nothing.
type Policy map[string]map[string]bool

func FindChoice(permission string) (Choice, bool) {
	i := slices.IndexFunc(Choices, func(c Choice) bool { return c.Permission == permission })
	if i < 0 {
		return Choice{}, false
	}
	return Choices[i], true
}

// Allowed applies the owner's changes. A change can never pass a role's ceiling.
func (p Policy) Allowed(role, permission string) bool {
	c, ok := FindChoice(permission)
	if !ok {
		return Allowed(role, permission)
	}
	if role == "owner" {
		return true
	}
	if !slices.Contains(c.Ceiling, role) {
		return false
	}
	if changed, ok := p[role][permission]; ok {
		return changed
	}
	return slices.Contains(c.Default, role)
}

// Names are all permissions there are.
func Names() []string { return Policy{}.List("owner") }

// List returns everything a role can do, for the website to show the right pages.
func (p Policy) List(role string) []string {
	result := []string{}
	for permission := range permissions[role] {
		result = append(result, permission)
	}
	for _, c := range Choices {
		if p.Allowed(role, c.Permission) {
			result = append(result, c.Permission)
		}
	}
	slices.Sort(result)
	return result
}
