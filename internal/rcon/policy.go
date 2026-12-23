package rcon

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrShadow = errors.New("shadow mode blocks game-changing RCON commands")
var ErrControlDisabled = errors.New("game-changing RCON commands are disabled for this server")
var ErrFull = errors.New("RCON command queue is full")
var ErrStopped = errors.New("RCON scheduler is stopped")
var ErrLocked = errors.New("RCON credential key is unavailable or does not match")
var ErrPermission = errors.New("RCON permission denied")
var ErrPersistence = errors.New("RCON request could not be durably recorded; no new dispatch was accepted")
var ErrRateLimited = errors.New("too many RCON submissions; retry shortly")

type Request struct {
	Action  string `json:"action"`
	Message string `json:"message,omitempty"`
	Map     string `json:"map,omitempty"`
	Command string `json:"command,omitempty"`
	Confirm bool   `json:"confirm"`
}
type Directive struct {
	Text     string
	Action   string
	ReadOnly bool
	Priority int
}

var mapName = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

const consoleLimit = 500

// CheckConsole accepts one free console command and returns its name, the only
// part that is ever recorded. The RCON password belongs to the encrypted settings,
// so no command may name it.
func CheckConsole(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > consoleLimit || !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool { return r == ';' || unicode.IsControl(r) }) {
		return "", errors.New("type one command of at most 500 bytes, without semicolons")
	}
	if strings.Contains(strings.ToLower(text), "rcon_password") {
		return "", errors.New("the RCON password is only changed in the server's RCON settings")
	}
	name := strings.ToLower(strings.Fields(text)[0])
	if !consoleName.MatchString(name) {
		name = "unnamed"
	}
	return name, nil
}

var consoleName = regexp.MustCompile(`^[\\/]?[a-z0-9_+-]{1,40}$`)

// hidePasswords removes lines such as those of a settings dump.
func hidePasswords(output string) string {
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if strings.Contains(strings.ToLower(line), "password") {
			lines[i] = "(HiveOps hid a line that mentions a password)"
		}
	}
	return strings.Join(lines, "\n")
}

// Compile covers the inspected commands, and "console" for free text, which needs
// its own permission. There is no command chaining and no client-supplied
// read-only flag: free text always counts as changing the game.
func Compile(request Request) (Directive, error) {
	if request.Command != "" && request.Action != "console" {
		return Directive{}, errors.New("only the console action takes a command")
	}
	switch request.Action {
	case "console":
		if request.Message != "" || request.Map != "" {
			return Directive{}, errors.New("a console command takes no other values")
		}
		if _, err := CheckConsole(request.Command); err != nil {
			return Directive{}, err
		}
		return Directive{Text: strings.TrimSpace(request.Command), Action: "console", Priority: 15}, nil
	case "status":
		if request.Message != "" || request.Map != "" {
			return Directive{}, errors.New("status accepts no arguments")
		}
		return Directive{Text: "status", Action: "status", ReadOnly: true, Priority: 40}, nil
	case "say":
		if request.Map != "" || len(request.Message) == 0 || len(request.Message) > 200 || !utf8.ValidString(request.Message) || strings.TrimSpace(request.Message) == "" {
			return Directive{}, errors.New("announcement must contain 1-200 UTF-8 bytes")
		}
		for _, r := range request.Message {
			if unicode.IsControl(r) || strings.ContainsRune(";\"\\$`", r) {
				return Directive{}, errors.New("announcement cannot contain control characters, quotes, semicolons or backslashes")
			}
		}
		return Directive{Text: "say " + request.Message, Action: "say", Priority: 10}, nil
	case "map":
		if request.Message != "" || !mapName.MatchString(request.Map) {
			return Directive{}, errors.New("map identifier must contain 1-64 lowercase letters, digits or underscores")
		}
		return Directive{Text: "map " + request.Map, Action: "map", Priority: 20}, nil
	default:
		return Directive{}, fmt.Errorf("unsupported RCON action; choose status, say, map or console")
	}
}
func Authorize(d Directive, shadow, allowControl, confirmed bool) error {
	if d.ReadOnly {
		return nil
	}
	if shadow {
		return ErrShadow
	}
	if !allowControl {
		return ErrControlDisabled
	}
	if !confirmed {
		return errors.New("explicit confirmation is required for a game-changing command")
	}
	return nil
}
