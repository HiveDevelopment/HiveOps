package chat

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

type definition struct {
	Origin, Short string
	Default       int
	Syntax, Text  string
	Fixed         bool // the rank cannot be changed
	Broadcast     bool // the broadcast prefix shows the answer to everybody
	Speaks        bool // unavailable while muted
	Private       bool // arguments are never stored
	AsOthers      bool // usable through runas
	Run           func(*call) (string, error)
}

// Names, aliases and default ranks are those of the inspected IW4MAdmin commands,
// except "flagged", which is HiveOps's own.
var definitions []definition

func init() {
	const (
		user, trusted, moderator, admin, senior, owner = database.RankUser, database.RankTrusted, database.RankModerator, database.RankAdmin, database.RankSeniorAdmin, database.RankOwner
	)
	definitions = []definition{
		{Origin: "help", Short: "h", Default: user, Syntax: "[command]", Text: "List the commands you can use, or explain one", AsOthers: true, Run: help},
		{Origin: "rules", Short: "r", Default: user, Text: "Show the server rules", Broadcast: true, AsOthers: true, Run: rules},
		{Origin: "whoami", Short: "who", Default: user, Text: "Show your name, identity and rank", AsOthers: true, Run: whoami},
		{Origin: "ping", Short: "pi", Default: user, Syntax: "[player]", Text: "Show your ping or somebody else's", AsOthers: true, Run: ping},
		{Origin: "admins", Short: "a", Default: user, Text: "List the staff who are online", Broadcast: true, AsOthers: true, Run: admins},
		{Origin: "nextmap", Short: "nm", Default: user, Text: "Show the next map in the rotation", Broadcast: true, AsOthers: true, Run: nextMap},
		{Origin: "report", Short: "rep", Default: user, Syntax: "<player> <reason>", Text: "Report a player to the staff", Run: report},
		{Origin: "privatemessage", Short: "pm", Default: user, Syntax: "<player> <message>", Text: "Send a private message to a player", Speaks: true, Private: true, Run: privateMessage},
		{Origin: "offlinemessage", Short: "om", Default: moderator, Syntax: "<player> <message>", Text: "Leave a message for a player who is not here", Speaks: true, Private: true, Run: offlineMessage},
		{Origin: "readmessage", Short: "rm", Default: user, Text: "Read the messages left for you", Private: true, Run: readMessages},
		{Origin: "login", Short: "li", Default: trusted, Syntax: "<code>", Text: "Log in with the code from My account on the website", Private: true, Run: login},
		{Origin: "requesttoken", Short: "rt", Default: trusted, Text: "Get a code to sign in to the website", Private: true, Run: requestToken},
		{Origin: "warn", Short: "w", Default: trusted, Syntax: "<player> <reason>", Text: "Warn a player", Run: penalise(database.PenaltyWarn, false, "Warned")},
		{Origin: "warnclear", Short: "wc", Default: trusted, Syntax: "<player>", Text: "Withdraw a player's warnings", Run: lift("Warnings withdrawn in game", "had no warnings here", "Withdrew the warnings of", database.PenaltyWarn)},
		{Origin: "kick", Short: "k", Default: moderator, Syntax: "<player> <reason>", Text: "Kick a player", Run: penalise(database.PenaltyKick, false, "Kicking")},
		{Origin: "tempban", Short: "tb", Default: admin, Syntax: "<player> <length> <reason>", Text: "Ban a player for a while, such as 2h or 7d", Run: penalise(database.PenaltyTempBan, true, "Banning")},
		{Origin: "ban", Short: "b", Default: senior, Syntax: "<player> <reason>", Text: "Ban a player permanently from this server", Run: penalise(database.PenaltyBan, false, "Banning")},
		{Origin: "unban", Short: "ub", Default: senior, Syntax: "<player> <reason>", Text: "Lift a player's ban on this server", Run: unban},
		{Origin: "baninfo", Short: "bi", Default: moderator, Syntax: "<player>", Text: "Show whether and why a player is banned", Run: info(database.PenaltyBan, "banned")},
		{Origin: "mute", Short: "mu", Default: moderator, Syntax: "<player> <reason>", Text: "Mute a player until it is lifted", Run: penalise(database.PenaltyMute, false, "Muting")},
		{Origin: "tempmute", Short: "tm", Default: moderator, Syntax: "<player> <length> <reason>", Text: "Mute a player for a while, such as 30m", Run: penalise(database.PenaltyTempMute, true, "Muting")},
		{Origin: "unmute", Short: "um", Default: moderator, Syntax: "<player> [reason]", Text: "Lift a player's mute", Run: lift("Unmuted in game", "is not muted here", "Unmuting", database.PenaltyMute, database.PenaltyTempMute)},
		{Origin: "muteinfo", Short: "mi", Default: moderator, Syntax: "<player>", Text: "Show whether and why a player is muted", Run: info(database.PenaltyMute, "muted")},
		{Origin: "flag", Short: "fp", Default: moderator, Syntax: "<player> <reason>", Text: "Mark a suspicious player for the staff", Run: penalise(database.PenaltyFlag, false, "Flagged")},
		{Origin: "unflag", Short: "uf", Default: moderator, Syntax: "<player> [reason]", Text: "Remove a player's flag", Run: lift("Unflagged in game", "is not flagged here", "Unflagged", database.PenaltyFlag)},
		{Origin: "flagged", Short: "fl", Default: moderator, Text: "List the flagged players who are online", Run: flagged},
		{Origin: "addnote", Short: "an", Default: moderator, Syntax: "<player> <note>", Text: "Add a private staff note to a player", Private: true, Run: addNote},
		{Origin: "unlinkclient", Short: "uc", Default: admin, Syntax: "<player>", Text: "Stop treating a player as a banned player with the same address", Run: exempt(database.ExemptLink, true, "Unlinked")},
		{Origin: "whitelistvpn", Short: "wv", Default: senior, Syntax: "<player>", Text: "Let a player join through a VPN", Run: exempt(database.ExemptVPN, true, "VPN allowed for")},
		{Origin: "disallowvpn", Short: "dv", Default: senior, Syntax: "<player>", Text: "Stop letting a player join through a VPN", Run: exempt(database.ExemptVPN, false, "VPN no longer allowed for")},
		{Origin: "bansubnet", Short: "bs", Default: senior, Syntax: "<range> <reason>", Text: "Ban an address range from this server, such as 203.0.113.0/24", Private: true, Run: banSubnet},
		{Origin: "unbansubnet", Short: "ubs", Default: senior, Syntax: "<range>", Text: "Lift an address range ban on this server", Private: true, Run: unbanSubnet},
		{Origin: "reports", Short: "reps", Default: moderator, Syntax: "[clear]", Text: "Show or clear this server's open reports", Run: reports},
		{Origin: "clearallreports", Short: "car", Default: admin, Text: "Clear open reports on every server where you hold this rank", Run: clearAllReports},
		{Origin: "list", Short: "l", Default: moderator, Text: "List online players with their numbers", Run: list},
		{Origin: "alias", Short: "known", Default: moderator, Syntax: "<player>", Text: "Show names a player used on this server", Run: alias},
		{Origin: "find", Short: "f", Default: admin, Syntax: "<name>", Text: "Find players seen on this server", Run: find},
		{Origin: "privatemessageadmin", Short: "pma", Default: moderator, Syntax: "<message>", Text: "Send a message to all online staff", Speaks: true, Private: true, Run: staffMessage},
		{Origin: "setgravatar", Short: "sg", Default: user, Syntax: "<email|off>", Text: "Use your Gravatar picture on the website. Others may see what you type here, so My account on the website is more private", Private: true, Run: setPicture},
		{Origin: "say", Short: "s", Default: moderator, Syntax: "<message>", Text: "Announce a message on this server", Speaks: true, Run: say},
		{Origin: "sayall", Short: "sa", Default: moderator, Syntax: "<message>", Text: "Announce a message on every server where you hold this rank", Speaks: true, Run: sayAll},
		{Origin: "runas", Short: "ra", Default: moderator, Syntax: "<player> <command>", Text: "See what an information command shows a lower-ranked player", Run: runAs},
		{Origin: "mask", Short: "ma", Default: moderator, Text: "Hide or show yourself as staff", Run: mask},
		{Origin: "fastrestart", Short: "fr", Default: moderator, Text: "Restart the current map", Run: fastRestart},
		{Origin: "maprotate", Short: "mr", Default: admin, Text: "Change to the next map in the rotation", Run: mapRotate},
		{Origin: "map", Short: "m", Default: admin, Syntax: "<map>", Text: "Change the map", Run: changeMap},
		{Origin: "mapandgametype", Short: "mag", Default: admin, Syntax: "<map> <game type>", Text: "Change the map and game type; quote names with spaces", Run: mapAndGameType},
		{Origin: "gotoplayer", Short: "g2p", Default: senior, Syntax: "<player>", Text: "Teleport to a player", Run: gotoPlayer},
		{Origin: "playertome", Short: "p2m", Default: senior, Syntax: "<player>", Text: "Teleport a player to you", Run: playerToMe},
		{Origin: "goto", Short: "g2", Default: senior, Syntax: "<x> <y> <z>", Text: "Teleport to coordinates", Run: gotoPlace},
		{Origin: "giveweapon", Short: "gw", Default: senior, Syntax: "<player> <weapon>", Text: "Give a player a weapon, such as ak47_mp", Run: giveWeapon},
		{Origin: "takeweapons", Short: "tw", Default: senior, Syntax: "<player>", Text: "Take all weapons from a player", Run: onPlayer("take", "Took the weapons of %s")},
		{Origin: "kill", Short: "kpl", Default: senior, Syntax: "<player>", Text: "Kill a player", Run: onPlayer("kill", "Killed %s")},
		{Origin: "lockcontrols", Short: "lc", Default: admin, Syntax: "<player>", Text: "Freeze a player, or let them move again", Run: onPlayer("lock", "")},
		{Origin: "alert", Short: "alr", Default: senior, Syntax: "<player> <message>", Text: "Show a large message on a player's screen", Speaks: true, Private: true, Run: alertPlayer},
		{Origin: "switchteam", Short: "st", Default: admin, Syntax: "<player>", Text: "Move a player to the other team", Run: onPlayer("team", "Moved %s to the other team")},
		{Origin: "setspectator", Short: "spec", Default: admin, Syntax: "<player>", Text: "Make a player watch instead of play", Run: onPlayer("spectator", "Moved %s to spectator")},
		{Origin: "noclip", Short: "nc", Default: senior, Text: "Fly through walls, or stop", Run: onMyself("noclip", "Noclip")},
		{Origin: "hide", Short: "hi", Default: senior, Text: "Become invisible, or visible again", Run: onMyself("hide", "Hiding")},
		{Origin: "plugins", Short: "p", Default: admin, Text: "List the plugins that are on for this server", Run: plugins},
		{Origin: "usage", Short: "us", Default: moderator, Text: "Show how much memory HiveOps uses", Run: usage},
		{Origin: "uptime", Short: "up", Default: moderator, Text: "Show how long HiveOps has been running", Run: uptime},
		{Origin: "addclienttag", Short: "act", Default: owner, Syntax: "<tag>", Text: "Create a player tag", Run: addTag},
		{Origin: "removeclienttag", Short: "rct", Default: owner, Syntax: "<tag>", Text: "Delete a player tag", Run: removeTag},
		{Origin: "listclienttags", Short: "lct", Default: owner, Text: "List the player tags", Run: listTags},
		{Origin: "setclienttag", Short: "sct", Default: owner, Syntax: "<player> <tag>", Text: "Tag a player", Run: tagPlayer(true)},
		{Origin: "unsetclienttag", Short: "usct", Default: owner, Syntax: "<player> [tag]", Text: "Remove a player's tag, or all of them", Run: tagPlayer(false)},
		{Origin: "rcon", Short: "rc", Default: owner, Fixed: true, Syntax: "<command>", Text: "Send any console command to this server", Private: true, Run: consoleCommand},
		{Origin: "setlevel", Short: "sl", Default: owner, Fixed: true, Syntax: "<player> <rank>", Text: "Change a player's rank", Run: setLevel},
		{Origin: "prune", Short: "pa", Default: owner, Fixed: true, Syntax: "[days]", Text: "Remove Trusted and Moderator ranks from players not seen lately", Run: prune},
		{Origin: "restart", Short: "res", Default: owner, Fixed: true, Text: "Restart HiveOps", Run: stop(true)},
		{Origin: "quit", Short: "q", Default: owner, Fixed: true, Text: "Stop HiveOps", Run: stop(false)},
	}
}

func help(c *call) (string, error) {
	term := strings.ToLower(strings.TrimPrefix(c.args, c.c.Prefix))
	if len(term) > 0 {
		for _, item := range c.s.commands(c.c, c.serverID) {
			if (item.Name == term || item.Alias == term) && !item.Disabled && c.as.Rank >= item.Rank {
				return "Explained a command", c.tell(strings.TrimSpace(c.c.Prefix+item.Name+" "+item.Syntax), item.Text)
			}
		}
	}
	names := []string{}
	for _, item := range c.s.commands(c.c, c.serverID) {
		if !item.Disabled && c.as.Rank >= item.Rank && (len(term) <= 2 || strings.Contains(item.Name, term)) {
			names = append(names, item.Name)
		}
	}
	if len(names) == 0 {
		return "", refusal(lang.T("No command matches %s", term))
	}
	return "Listed commands", c.tell(pack(lang.T("Commands:"), names)...)
}

func rules(c *call) (string, error) {
	lines := []string{}
	for _, rule := range c.c.rules(c.serverID) {
		lines = append(lines, "- "+rule)
	}
	if len(lines) == 0 {
		lines = []string{lang.T("This server has not set any rules")}
	}
	return "Showed the rules", c.tell(lines...)
}

func whoami(c *call) (string, error) {
	return "Showed their identity", c.tell(lang.T("You are %s, @%s, number %d, rank %s", c.as.Name, c.as.GUID, c.as.Slot, database.RankNames[c.as.Rank]))
}

func ping(c *call) (string, error) {
	p := c.as
	if c.args != "" {
		var err error
		if p, _, err = c.target(false); err != nil {
			return "", err
		}
	}
	if p.Ping == nil {
		return "", refusal(lang.T("%s is still connecting", p.Name))
	}
	return "Showed a ping", c.tell(lang.T("%s has a ping of %d", p.Name, *p.Ping))
}

func admins(c *call) (string, error) {
	names := []string{}
	for _, p := range c.players {
		if p.Rank >= database.RankTrusted && !p.Masked {
			names = append(names, p.Name+" ("+database.RankNames[p.Rank]+")")
		}
	}
	if len(names) == 0 {
		return "No staff online", c.tell(lang.T("No staff are online"))
	}
	return "Listed online staff", c.tell(pack(lang.T("Online staff:"), names)...)
}

func report(c *call) (string, error) {
	p, reason, err := c.target(false)
	if err != nil {
		return "", err
	}
	switch {
	case reason == "":
		return "", c.usage()
	case p.ID == c.me.ID:
		return "", refusal(lang.T("You cannot report yourself"))
	case !database.RealIdentity(p.GUID):
		return "", refusal(lang.T("%s is a bot", p.Name))
	case strings.Contains(strings.ToLower(reason), "camp"):
		return "", refusal(lang.T("Camping is not something you can report"))
	}
	at := now()
	reporters, err := c.s.store.AddReport(c.ctx, database.Report{ServerID: c.serverID, ReporterID: c.me.ID, ReporterName: c.me.Name, TargetID: p.ID, TargetName: p.Name, Reason: reason}, 0, at)
	if errors.Is(err, database.ErrReportRefused) || errors.Is(err, database.ErrPenaltyInput) {
		return "", refusal(err.Error())
	}
	if err != nil {
		return "", err
	}
	c.changed = true
	if c.s.onReport != nil {
		c.s.onReport(database.Report{ServerID: c.serverID, ServerName: c.serverName, ReporterName: c.me.Name, TargetName: p.Name, Reason: reason, CreatedAt: at})
	}
	detail := "Reported " + p.Name
	if rule := c.c.Reports; rule.Enabled && reporters >= rule.Threshold && p.Rank == database.RankUser {
		request := database.PenaltyRequest{PlayerID: p.ID, ServerID: c.serverID, Kind: rule.Action, Reason: "Too many reports", Confirm: true}
		if rule.Action == database.PenaltyTempBan {
			request.DurationMinutes = rule.Minutes
		}
		_, err := c.s.moderator.IssueAutomatic(c.ctx, request)
		if err == nil {
			err = c.s.store.SettleReports(c.ctx, c.serverID, p.ID, at)
		}
		if err != nil {
			c.s.log.Warn("the report rule could not be applied", "server_id", c.serverID)
		} else {
			detail += ", who was then banned by the report rule"
		}
	}
	if err = c.tell(lang.T("Thank you, your report was sent to the staff")); err != nil {
		return "", err
	}
	_, err = c.tellStaff(fmt.Sprintf("Report: %s reported %s for %s", c.me.Name, p.Name, reason))
	return detail, err
}

// tellStaff reaches online Moderators and above, except the sender.
func (c *call) tellStaff(text string) (int, error) {
	told := 0
	for _, p := range c.players {
		if p.Rank >= database.RankModerator && p.ID != c.me.ID && told < 6 {
			if err := c.console.Tell(p.Slot, text); err != nil {
				return told, err
			}
			told++
		}
	}
	return told, nil
}

func privateMessage(c *call) (string, error) {
	p, text, err := c.target(false)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", c.usage()
	}
	if err = c.console.Tell(p.Slot, lang.T("Private message from %s: %s", c.me.Name, text)); err != nil {
		return "", err
	}
	return "Messaged " + p.Name, c.tell(lang.T("Message sent to %s", p.Name))
}

func staffMessage(c *call) (string, error) {
	told, err := c.tellStaff("Staff message from " + c.me.Name + ": " + c.args)
	if err != nil {
		return "", err
	}
	if told == 0 {
		return "", refusal("No other staff are online")
	}
	return "Messaged online staff", c.tell("Message sent to the online staff")
}

func offlineMessage(c *call) (string, error) {
	p, text, err := c.target(true)
	switch {
	case err != nil:
		return "", err
	case text == "":
		return "", c.usage()
	case p.Slot >= 0 && p.ID != c.me.ID:
		return "", refusal(p.Name + " is here now. Use " + c.c.name("privatemessage"))
	case !database.RealIdentity(p.GUID):
		return "", refusal(lang.T("%s is a bot", p.Name))
	}
	if err = c.s.store.AddOfflineMessage(c.ctx, c.actor(), c.serverID, p.ID, p.Name, text, now()); err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	return "Left a message for " + p.Name, c.tell(p.Name + " can read your message after joining again")
}

// readMessages marks each message as read only after the server took all of it.
func readMessages(c *call) (string, error) {
	unread, err := c.s.store.OfflineMessages(c.ctx, c.me.ID)
	if err != nil {
		return "", err
	}
	if len(unread) == 0 {
		return "Had no messages", c.tell(lang.T("You have no unread messages"))
	}
	read, sent := 0, 0
	for i, v := range unread {
		if sent >= 8 {
			break
		}
		lines := pack(lang.T("Message %d of %d from %s, %s ago:", i+1, len(unread), v.SenderName, lang.Length(lang.Game(), time.Since(time.UnixMilli(v.CreatedAt)))), nil)
		lines = append(lines, wrap(v.Message)...)
		for _, line := range lines {
			if err = c.console.Tell(c.me.Slot, line); err != nil {
				return "", err
			}
			sent++
		}
		c.changed = true
		if err = c.s.store.DeliverOfflineMessage(c.ctx, v.ID, now()); err != nil {
			return "", err
		}
		read++
	}
	if read < len(unread) {
		err = c.console.Tell(c.me.Slot, lang.T("%d more. Type %s again", len(unread)-read, c.c.name("readmessage")))
	}
	return fmt.Sprintf("Read %d messages", read), err
}

// wrap splits text into chat lines without losing any of it.
func wrap(text string) []string {
	lines, line := []string{}, ""
	for _, word := range strings.Fields(text) {
		for len(word) > lineLimit {
			at := lineLimit
			for !utf8.RuneStart(word[at]) {
				at--
			}
			if line != "" {
				lines, line = append(lines, line), ""
			}
			lines, word = append(lines, word[:at]), word[at:]
		}
		if line != "" && len(line)+1+len(word) > lineLimit {
			lines, line = append(lines, line), ""
		}
		line = strings.TrimSpace(line + " " + word)
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func login(c *call) (string, error) {
	if c.s.loggedIn(c.serverID, c.me.GUID) {
		return "Was already logged in", c.tell("You are already logged in")
	}
	if _, ok := c.s.codes.use(c.s.codes.game, c.me.ID, c.args); !ok {
		return "", refusal("That code is wrong or has expired. Get a new one from My account on the website")
	}
	c.s.logIn(c.serverID, c.me.GUID)
	return "Logged in", c.tell("You are logged in until you leave")
}

func requestToken(c *call) (string, error) {
	if !c.s.WebsiteCodes() {
		return "", refusal("Signing in to the website with a code is turned off")
	}
	u, err := c.s.store.LinkedUser(c.ctx, c.me.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", refusal("No website account is linked to you")
	}
	if err != nil {
		return "", err
	}
	if u.Role == "owner" {
		return "", refusal("Owners sign in with their password")
	}
	value, _ := c.s.codes.put(c.s.codes.site, u.ID, u.ID, 8, websiteCodeLife)
	return "Received a website code", c.tell("Sign in as " + u.Username + " with the code " + value + ". It works once, for 2 minutes")
}

// answer turns expected storage refusals into something the player can read.
func (c *call) answer(err error) error {
	switch {
	case errors.Is(err, database.ErrPenaltyInput), errors.Is(err, database.ErrPenaltyConflict), errors.Is(err, database.ErrRankInput), errors.Is(err, database.ErrTagInput), errors.Is(err, database.ErrMessageInput):
		return refusal(err.Error())
	case errors.Is(err, database.ErrAccessDenied):
		return refusal("Your rank does not allow that")
	case errors.Is(err, sql.ErrNoRows):
		return refusal("HiveOps has not recorded that player yet. Try again in a few seconds")
	}
	return err
}

func penalise(kind string, timed bool, verb string) func(*call) (string, error) {
	return func(c *call) (string, error) {
		// Only an exact identity can name somebody who is not here, because a name
		// typed for a player who just left could match somebody else.
		first, _, _ := word(c.args)
		p, reason, err := c.target(strings.HasPrefix(first, "@"))
		if err != nil {
			return "", err
		}
		request := database.PenaltyRequest{PlayerID: p.ID, ServerID: c.serverID, Kind: kind, Confirm: true}
		if timed {
			var ok bool
			var text string
			text, reason = cut(reason)
			if request.DurationMinutes, ok = minutes(text); !ok {
				return "", c.usage()
			}
		}
		if reason == "" {
			return "", c.usage()
		}
		if p.Slot < 0 && (kind == database.PenaltyKick || kind == database.PenaltyWarn) {
			return "", refusal(p.Name + " is not on this server")
		}
		if err = c.below(p); err != nil {
			return "", err
		}
		reason = c.c.reason(c.serverID, reason)
		request.Reason = reason
		if _, err = c.s.moderator.IssueRanked(c.ctx, c.actor(), request); err != nil {
			return "", c.answer(err)
		}
		c.changed = true
		text := verb + " " + p.Name
		if timed {
			text += " for " + length(time.Duration(request.DurationMinutes)*time.Minute)
		}
		return text, c.tell(text + ": " + reason)
	}
}

func (c *call) lift(p player, reason string, kinds ...string) (int, error) {
	if err := c.below(p); err != nil {
		return 0, err
	}
	n, err := c.s.store.LiftRankedPenalties(c.ctx, c.actor(), c.serverID, p.ID, reason, now(), kinds...)
	if n > 0 {
		c.changed = true
	}
	return n, c.answer(err)
}

func lift(fallback, none, verb string, kinds ...string) func(*call) (string, error) {
	return func(c *call) (string, error) {
		p, reason, err := c.target(true)
		if err != nil {
			return "", err
		}
		if reason == "" {
			reason = fallback
		}
		n, err := c.lift(p, reason, kinds...)
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", refusal(p.Name + " " + none)
		}
		return verb + " " + p.Name, c.tell(verb + " " + p.Name)
	}
}

func unban(c *call) (string, error) {
	p, reason, err := c.target(true)
	if err != nil {
		return "", err
	}
	if reason == "" {
		return "", c.usage()
	}
	n, err := c.lift(p, reason, database.PenaltyBan, database.PenaltyTempBan)
	if err != nil {
		return "", err
	}
	_, still, err := c.s.store.StandingPenalty(c.ctx, c.serverID, p.ID, database.PenaltyBan, now())
	switch {
	case err != nil:
		return "", err
	case still && n > 0:
		return "Lifted a ban on " + p.Name, c.tell("Lifted the ban here, but " + p.Name + " is also banned on all servers. An owner can lift that on the website")
	case still:
		return "", refusal(p.Name + " is banned on all servers. An owner can lift that on the website")
	case n == 0:
		return "", refusal(p.Name + " is not banned here")
	}
	return "Unbanned " + p.Name, c.tell("Unbanned " + p.Name)
}

func info(kind, state string) func(*call) (string, error) {
	return func(c *call) (string, error) {
		p, _, err := c.target(true)
		if err != nil {
			return "", err
		}
		v, active, err := c.s.store.StandingPenalty(c.ctx, c.serverID, p.ID, kind, now())
		if err != nil {
			return "", err
		}
		if !active {
			return "Looked up " + p.Name, c.tell(p.Name + " is not " + state + " here")
		}
		until := "permanently"
		if kind == database.PenaltyMute {
			until = "until it is lifted"
		}
		if v.ExpiresAt > 0 {
			until = "for another " + length(time.Until(time.UnixMilli(v.ExpiresAt)))
		}
		by := v.ActorName
		if v.ServerID == "" {
			// Who acted on another server is not this server's information.
			by = "the owner, on all servers"
		}
		return "Looked up " + p.Name, c.tell(fmt.Sprintf("%s is %s %s by %s: %s", p.Name, state, until, by, v.Reason))
	}
}

func addNote(c *call) (string, error) {
	p, note, err := c.target(true)
	if err != nil {
		return "", err
	}
	if note == "" {
		return "", c.usage()
	}
	if err = c.s.store.AddRankedNote(c.ctx, c.actor(), c.serverID, p.ID, note, now()); err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	return "Added a note to " + p.Name, c.tell("Note added to " + p.Name)
}

func exempt(kind string, on bool, verb string) func(*call) (string, error) {
	return func(c *call) (string, error) {
		p, _, err := c.target(true)
		if err != nil {
			return "", err
		}
		if err = c.s.store.SetRankedExemption(c.ctx, c.actor(), c.serverID, p.ID, kind, on, now()); err != nil {
			return "", c.answer(err)
		}
		c.changed = true
		return verb + " " + p.Name, c.tell(verb + " " + p.Name + " on this server")
	}
}

func banSubnet(c *call) (string, error) {
	network, reason := cut(c.args)
	if reason == "" {
		return "", c.usage()
	}
	if err := c.s.store.AddRankedAddressBan(c.ctx, c.actor(), c.serverID, network, c.c.reason(c.serverID, reason), now()); err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	return "Banned an address range", c.tell("Banned that range on this server")
}

func unbanSubnet(c *call) (string, error) {
	lifted, err := c.s.store.LiftRankedAddressBan(c.ctx, c.actor(), c.serverID, c.args, now())
	if err != nil {
		return "", c.answer(err)
	}
	if !lifted {
		return "", refusal("That exact range is not banned on this server")
	}
	c.changed = true
	return "Lifted an address range ban", c.tell("Lifted that range ban on this server")
}

func flagged(c *call) (string, error) {
	names := []string{}
	for _, p := range c.players {
		v, active, err := c.s.store.StandingPenalty(c.ctx, c.serverID, p.ID, database.PenaltyFlag, now())
		if err != nil {
			return "", err
		}
		if active {
			names = append(names, fmt.Sprintf("#%d %s (%s)", p.Slot, p.Name, v.Reason))
		}
	}
	if len(names) == 0 {
		return "No flagged players online", c.tell("No flagged players are online")
	}
	return "Listed flagged players", c.tell(pack("Flagged:", names)...)
}

func reports(c *call) (string, error) {
	if strings.EqualFold(c.args, "clear") {
		n, err := c.s.store.ClearServerReports(c.ctx, c.actor(), c.serverID, now())
		if err != nil {
			return "", c.answer(err)
		}
		c.changed = n > 0
		return fmt.Sprintf("Cleared %d reports", n), c.tell(fmt.Sprintf("Cleared %d reports on this server", n))
	}
	open, total, err := c.s.store.OpenReports(c.ctx, c.serverID, 5)
	if err != nil {
		return "", err
	}
	if total == 0 {
		return "No open reports", c.tell("There are no open reports")
	}
	lines := []string{}
	for _, v := range open {
		lines = append(lines, fmt.Sprintf("%s reported %s for %s", v.ReporterName, v.TargetName, v.Reason))
	}
	if total > int64(len(open)) {
		lines = append(lines, fmt.Sprintf("%d more are on the website", total-int64(len(open))))
	}
	return "Listed reports", c.tell(lines...)
}

func clearAllReports(c *call) (string, error) {
	var cleared, places int64
	for id := range c.c.servers {
		n, err := c.s.store.ClearServerReports(c.ctx, c.actor(), id, now())
		if errors.Is(err, database.ErrAccessDenied) {
			continue
		}
		if err != nil {
			return "", err
		}
		c.changed = c.changed || n > 0
		cleared, places = cleared+n, places+1
	}
	text := fmt.Sprintf("Cleared %d reports on %d servers", cleared, places)
	return text, c.tell(text)
}

func list(c *call) (string, error) {
	names := []string{}
	for _, p := range c.players {
		entry := fmt.Sprintf("#%d %s", p.Slot, p.Name)
		if p.Rank > 0 && !p.Masked {
			entry += " (" + database.RankNames[p.Rank] + ")"
		}
		names = append(names, entry)
	}
	return "Listed players", c.tell(pack("Players:", names)...)
}

func alias(c *call) (string, error) {
	p, _, err := c.target(true)
	if err != nil {
		return "", err
	}
	names, err := c.s.store.Aliases(c.ctx, c.serverID, p.ID, 12)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", refusal("HiveOps has not recorded names for " + p.Name + " yet")
	}
	return "Looked up " + p.Name, c.tell(pack(p.Name+" used:", names)...)
}

func find(c *call) (string, error) {
	term := strings.TrimPrefix(c.args, "@")
	if len([]rune(term)) < 3 {
		return "", refusal("Type at least 3 characters of the name")
	}
	found, err := c.s.store.FindPlayers(c.ctx, c.serverID, term, 5)
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		return "", refusal("No player seen on this server matches " + term)
	}
	lines := []string{}
	for _, p := range found {
		lines = append(lines, fmt.Sprintf("%s, @%s, seen %s ago", p.Name, p.GUID, length(time.Since(time.UnixMilli(p.LastSeen)))))
	}
	return "Searched players", c.tell(lines...)
}

func say(c *call) (string, error) {
	return "Announced a message", c.console.Say(c.me.Name + ": " + c.args)
}

func sayAll(c *call) (string, error) {
	text := c.me.Name + ": " + c.args
	if err := c.console.Say(text); err != nil {
		return "", err
	}
	actor, queued := c.actor(), 0
	for id, server := range c.c.servers {
		if id == c.serverID || !server.Enabled {
			continue
		}
		if err := c.s.announce(c.ctx, id, actor, text); err == nil {
			queued++
		}
	}
	return fmt.Sprintf("Announced here and on %d other servers", queued), c.tell(fmt.Sprintf("Announced here and queued on %d other servers", queued))
}

func runAs(c *call) (string, error) {
	p, rest, err := c.target(false)
	if err != nil {
		return "", err
	}
	name, args := cut(strings.TrimPrefix(rest, c.c.Prefix))
	if name == "" {
		return "", c.usage()
	}
	if err = c.below(p); err != nil {
		return "", err
	}
	item := c.c.byName[strings.ToLower(name)]
	if item == nil || item.Disabled || !item.AsOthers {
		return "", refusal("Only information commands can be run as somebody else")
	}
	if err = c.allowed(item, p); err != nil {
		return "", refusal(p.Name + " cannot use " + item.Name)
	}
	c.as, c.args = p, args
	if _, err = item.Run(c); err != nil {
		return "", err
	}
	return "Ran " + item.Name + " as " + p.Name, nil
}

func mask(c *call) (string, error) {
	hidden, err := c.s.store.ToggleMask(c.ctx, c.serverID, c.me.ID)
	if err != nil {
		return "", err
	}
	c.changed = true
	if hidden {
		return "Hid their rank", c.tell("You are now hidden from the staff list and announcements")
	}
	return "Showed their rank", c.tell("You are now shown as staff")
}

func (c *call) who() string {
	if c.me.Masked {
		return "An admin"
	}
	return c.me.Name
}

// change announces, waits and re-checks the rank before touching the server.
func (c *call) change(notice string, delay time.Duration, send ...func() error) error {
	if err := c.console.Say(notice); err != nil {
		return err
	}
	if delay > 0 && !c.console.Wait(delay) {
		return rcon.ErrNotSent
	}
	held, err := c.s.store.PlayerRank(c.ctx, c.serverID, c.me.ID)
	if err != nil {
		return err
	}
	if held.Level < c.item.Rank || !c.s.enabled(c.serverID) {
		return refusal("Your rank no longer allows that")
	}
	if err = c.s.store.AuditChat(c.ctx, c.me.ID, c.item.Origin, c.serverID); err != nil {
		return err
	}
	for _, step := range send {
		c.changed = true
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func fastRestart(c *call) (string, error) {
	return "Restarted the map", c.change(c.who()+" is restarting the map", 0, c.console.FastRestart)
}
func mapRotate(c *call) (string, error) {
	return "Rotated the map", c.change("The map is about to change", c.s.mapDelay, c.console.MapRotate)
}

// pick finds one entry by identifier or name, then by part of the name.
func pick(list []named, text, kind string) (named, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	found := []named{}
	for _, v := range list {
		if v.ID == text || strings.ToLower(v.Name) == text {
			return v, nil
		}
		if text != "" && strings.Contains(strings.ToLower(v.Name), text) {
			found = append(found, v)
		}
	}
	switch len(found) {
	case 0:
		return named{}, refusal("Unknown " + kind + " " + text)
	case 1:
		return found[0], nil
	}
	names := []string{}
	for _, v := range found[:min(len(found), 6)] {
		names = append(names, v.Name)
	}
	return named{}, refusal("Several match: " + strings.Join(names, ", "))
}

var customMap = regexp.MustCompile(`^mp_[a-z0-9_]{1,60}$`)

func pickMap(text string) (named, error) {
	v, err := pick(maps, text, "map")
	if err != nil && customMap.MatchString(strings.ToLower(text)) {
		id := strings.ToLower(text)
		return named{id, id}, nil
	}
	return v, err
}

func changeMap(c *call) (string, error) {
	name, _, quoted := word(c.args)
	if !quoted {
		name = c.args
	}
	v, err := pickMap(name)
	if err != nil {
		return "", err
	}
	return "Changed the map to " + v.Name, c.change("Changing the map to "+v.Name, c.s.mapDelay, func() error { return c.console.Map(v.ID) })
}

func mapAndGameType(c *call) (string, error) {
	first, rest, _ := word(c.args)
	second, extra, quoted := word(rest)
	if second == "" {
		return "", c.usage()
	}
	if !quoted && extra != "" {
		second = rest
	}
	v, err := pickMap(first)
	if err != nil {
		return "", err
	}
	mode, err := pick(gameTypes, second, "game type")
	if err != nil {
		return "", err
	}
	text := v.Name + " with " + mode.Name
	return "Changed to " + text, c.change("Changing the map to "+text, c.s.mapDelay, func() error { return c.console.GameType(mode.ID) }, func() error { return c.console.Map(v.ID) })
}

// Both patterns come from the inspected IW4MAdmin nextmap command.
var currentRotation = regexp.MustCompile(`(?i)(?:gametype\s+([a-z0-9_]+)\s+)?map\s+([a-z0-9_.-]+)`)
var fullRotation = regexp.MustCompile(`(?i)(?:(?:gametype|exec) +([a-z]{1,8})(?:\.cfg)? +)?map +([a-z0-9_]+)`)

type entry struct{ mode, id string }

func rotation(pattern *regexp.Regexp, text string) []entry {
	entries, mode := []entry{}, ""
	for _, m := range pattern.FindAllStringSubmatch(text, 512) {
		if m[1] != "" {
			mode = strings.ToLower(m[1])
		}
		entries = append(entries, entry{mode, strings.ToLower(m[2])})
	}
	return entries
}

func after(entries []entry, mapID, mode string) (entry, bool) {
	for i, v := range entries {
		if v.id == mapID && (v.mode == "" || mode == "" || v.mode == mode) {
			return entries[(i+1)%len(entries)], true
		}
	}
	return entry{}, false
}

func nextMap(c *call) (string, error) {
	name, err := NextMap(c.console, c.mapName)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", refusal(lang.T("The current map is not in the rotation, so the next one is unknown"))
	}
	return "Showed the next map", c.tell(lang.T("The next map is %s", name))
}

// NextMap reads the rotation. An empty name means that it is unknown.
func NextMap(console *rcon.Console, current string) (string, error) {
	remaining, err := console.Dvar("sv_maprotationcurrent")
	if err != nil {
		return "", err
	}
	var next entry
	if entries := rotation(currentRotation, remaining); len(entries) > 0 {
		next = entries[0]
	} else {
		full, err := console.Dvar("sv_maprotation")
		if err != nil {
			return "", err
		}
		mode, err := console.Dvar("g_gametype")
		if err != nil {
			return "", err
		}
		var ok bool
		if next, ok = after(rotation(fullRotation, full), current, strings.ToLower(mode)); !ok {
			return "", nil
		}
	}
	name := next.id
	if v, err := pick(maps, next.id, "map"); err == nil {
		name = v.Name
	}
	if v, err := pick(gameTypes, next.mode, "game type"); err == nil && next.mode != "" {
		name += " with " + v.Name
	}
	return name, nil
}

func usage(c *call) (string, error) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return "Showed memory use", c.tell(fmt.Sprintf("HiveOps is using %d MB of memory", (m.Sys-m.HeapReleased)>>20))
}
func uptime(c *call) (string, error) {
	return "Showed the uptime", c.tell("HiveOps has been running for " + length(time.Since(c.s.started)))
}

func setLevel(c *call) (string, error) {
	p, rest, err := c.target(true)
	if err != nil {
		return "", err
	}
	wanted, rank := strings.ReplaceAll(strings.ToLower(rest), " ", ""), -1
	for level, name := range database.RankNames {
		if strings.ReplaceAll(strings.ToLower(name), " ", "") == wanted {
			rank = level
		}
	}
	if rank < 0 {
		return "", refusal("Choose User, Trusted, Moderator, Administrator or Senior Admin")
	}
	if err = c.below(p); err != nil {
		return "", err
	}
	all, err := c.s.store.SetRankInGame(c.ctx, c.actor(), c.serverID, p.ID, rank, now())
	if err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	where := " on this server"
	if all {
		where = " on all servers"
	}
	text := p.Name + " is now " + database.RankNames[rank] + where
	if err = c.tell(text); err == nil && p.Slot >= 0 {
		err = c.console.Tell(p.Slot, "Your rank is now "+database.RankNames[rank])
	}
	return text, err
}

func prune(c *call) (string, error) {
	days := 30
	if c.args != "" {
		var err error
		if days, err = strconv.Atoi(c.args); err != nil {
			return "", c.usage()
		}
	}
	n, err := c.s.store.PruneRanks(c.ctx, c.actor(), c.serverID, days, now())
	if err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	text := fmt.Sprintf("Removed %d ranks of players not seen for %d days", n, days)
	return text, c.tell(text)
}

func stop(restart bool) func(*call) (string, error) {
	return func(c *call) (string, error) {
		if c.s.control == nil {
			return "", refusal("HiveOps cannot do that here")
		}
		text, action := "HiveOps is stopping", "quit"
		if restart {
			text, action = "HiveOps is restarting", "restart"
		}
		if err := c.s.store.AuditChat(c.ctx, c.me.ID, action, c.serverID); err != nil {
			return "", err
		}
		c.changed = true
		// It happens after this command is recorded, even if nobody sees the answer.
		c.after = func() { c.s.control(restart) }
		_ = c.tell(text)
		return text, nil
	}
}

func setPicture(c *call) (string, error) {
	if c.s.pictures == nil || !c.s.pictures() {
		return "", refusal(lang.T("Profile pictures are turned off"))
	}
	hash := ""
	if !strings.EqualFold(c.args, "off") {
		var ok bool
		if hash, ok = site.PictureHash(c.args); !ok {
			return "", refusal(lang.T("Type the email address of your Gravatar picture, or off to remove it"))
		}
	}
	if err := c.s.store.SetPicture(c.ctx, c.me.ID, hash, now()); err != nil {
		return "", err
	}
	c.changed = true
	if hash == "" {
		return "Removed their picture", c.tell(lang.T("Your picture was removed"))
	}
	return "Set their picture", c.tell(lang.T("Your picture was saved. It can take an hour to change"))
}

func addTag(c *call) (string, error) {
	if err := c.s.store.AddRankedTag(c.ctx, c.actor(), c.serverID, c.args); err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	return "Created a tag", c.tell("Tag created")
}

func removeTag(c *call) (string, error) {
	if err := c.s.store.DeleteRankedTag(c.ctx, c.actor(), c.serverID, c.args); err != nil {
		return "", c.answer(err)
	}
	c.changed = true
	return "Deleted a tag", c.tell("Tag deleted")
}

func listTags(c *call) (string, error) {
	tags, err := c.s.store.Tags(c.ctx, false)
	if err != nil {
		return "", err
	}
	names := []string{}
	for _, v := range tags {
		names = append(names, v.Name)
	}
	if len(names) == 0 {
		return "Listed tags", c.tell("There are no tags yet")
	}
	return "Listed tags", c.tell(pack("Tags:", names)...)
}

func tagPlayer(on bool) func(*call) (string, error) {
	return func(c *call) (string, error) {
		p, tag, err := c.target(true)
		if err != nil {
			return "", err
		}
		if on && tag == "" {
			return "", c.usage()
		}
		if err = c.s.store.TagRankedPlayer(c.ctx, c.actor(), c.serverID, p.ID, tag, on); err != nil {
			return "", c.answer(err)
		}
		c.changed = true
		text := "Tagged " + p.Name
		if !on {
			text = "Removed a tag from " + p.Name
		}
		return text, c.tell(text)
	}
}

// consoleCommand keeps only the command's name in records, never its values.
func consoleCommand(c *call) (string, error) {
	name, err := rcon.CheckConsole(c.args)
	if err != nil {
		return "", refusal(err.Error())
	}
	if err = c.s.store.AuditChat(c.ctx, c.me.ID, "rcon", c.serverID); err != nil {
		return "", err
	}
	c.changed = true
	output, err := c.console.Command(c.args)
	if err != nil {
		return "", err
	}
	lines := []string{}
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		lines = []string{"Sent. The server answered without any text"}
	}
	return "Sent the console command " + name, c.tell(lines...)
}
