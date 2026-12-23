package chat

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

// These commands need the HiveOps script inside the game. Staff read their
// answers, so they stay English like the other staff commands.

var scriptRefusals = map[string]string{
	"gone":      "is no longer in that slot",
	"dead":      "is not alive",
	"team":      "is not on a team",
	"spectator": "is already watching",
	"weapon":    "could not be given that weapon. Check its name",
	"other":     "could not be moved, because the other player is not alive",
	"place":     "could not be moved there",
}

// identityOf is what the script compares. A bot's identity in the player list is
// not the one the game uses, so the script checks only that it is a bot.
func identityOf(p player) string {
	if !database.RealIdentity(p.GUID) {
		return "bot"
	}
	return p.GUID
}

// act sends one request to the game script and returns its one-word detail.
func (c *call) act(verb string, p player, argument string) (string, error) {
	if c.s.script == nil || !c.s.script(c.serverID) {
		return "", refusal("This command needs the HiveOps game script, which is not turned on for this server")
	}
	ok, detail, err := c.console.Script(verb, p.Slot, identityOf(p), argument)
	switch {
	case errors.Is(err, rcon.ErrNoScript):
		return "", refusal("The HiveOps game script did not answer. It may not be installed on this server")
	case err != nil:
		return "", err
	case !ok && scriptRefusals[detail] != "":
		return "", refusal(p.Name + " " + scriptRefusals[detail])
	case !ok:
		return "", refusal("The HiveOps game script could not do that")
	}
	c.changed = true
	return detail, nil
}

// reach picks the player to act on: yourself, or somebody of a lower rank.
func (c *call) reach() (player, string, error) {
	p, rest, err := c.target(false)
	if err == nil && p.ID != c.me.ID {
		err = c.below(p)
	}
	return p, rest, err
}

func onPlayer(verb, done string) func(*call) (string, error) {
	return func(c *call) (string, error) {
		p, _, err := c.reach()
		if err != nil {
			return "", err
		}
		detail, err := c.act(verb, p, "")
		if err != nil {
			return "", err
		}
		text := "Froze " + p.Name
		if done != "" {
			text = fmt.Sprintf(done, p.Name)
		} else if detail == "off" {
			text = p.Name + " can move again"
		}
		return text, c.tell(text)
	}
}

func onMyself(verb, name string) func(*call) (string, error) {
	return func(c *call) (string, error) {
		detail, err := c.act(verb, c.me, "")
		if err != nil {
			return "", err
		}
		text := name + " is " + detail
		return text, c.tell(text)
	}
}

func gotoPlayer(c *call) (string, error) {
	p, _, err := c.target(false)
	if err != nil {
		return "", err
	}
	if p.ID == c.me.ID && p.Slot == c.me.Slot {
		return "", refusal("You cannot use this command on yourself")
	}
	if _, err = c.act("to", c.me, strconv.Itoa(p.Slot)+","+identityOf(p)); err != nil {
		return "", err
	}
	return "Teleported to " + p.Name, c.tell("Teleported to " + p.Name)
}

func playerToMe(c *call) (string, error) {
	p, _, err := c.target(false)
	if err == nil {
		err = c.below(p)
	}
	if err != nil {
		return "", err
	}
	if _, err = c.act("to", p, strconv.Itoa(c.me.Slot)+","+identityOf(c.me)); err != nil {
		return "", err
	}
	return "Teleported " + p.Name + " to them", c.tell("Teleported " + p.Name + " to you")
}

func gotoPlace(c *call) (string, error) {
	parts := strings.Fields(strings.NewReplacer(",", " ", "(", " ", ")", " ").Replace(c.args))
	if len(parts) != 3 {
		return "", c.usage()
	}
	at := make([]string, 3)
	for i, part := range parts {
		n, err := strconv.ParseFloat(part, 64)
		// Also false for text such as NaN.
		if err != nil || !(n >= -200000 && n <= 200000) {
			return "", c.usage()
		}
		at[i] = strconv.Itoa(int(n))
	}
	if _, err := c.act("goto", c.me, strings.Join(at, ",")); err != nil {
		return "", err
	}
	text := "Teleported to " + strings.Join(at, " ")
	return text, c.tell(text)
}

var weaponName = regexp.MustCompile(`^[a-z0-9_]{2,64}$`)

func giveWeapon(c *call) (string, error) {
	p, weapon, err := c.reach()
	if err != nil {
		return "", err
	}
	if weapon = strings.ToLower(weapon); !weaponName.MatchString(weapon) {
		return "", c.usage()
	}
	if !strings.HasSuffix(weapon, "_mp") {
		weapon += "_mp"
	}
	if _, err = c.act("give", p, weapon); err != nil {
		return "", err
	}
	return "Gave " + p.Name + " " + weapon, c.tell("Gave " + p.Name + " " + weapon)
}

func alertPlayer(c *call) (string, error) {
	p, text, err := c.reach()
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", c.usage()
	}
	if _, err = c.act("alert", p, text); err != nil {
		return "", err
	}
	return "Alerted " + p.Name, c.tell("Alerted " + p.Name)
}
