package rcon

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ErrNoAnswer = errors.New("the server did not answer")
var ErrNotSent = errors.New("nothing was sent")

// Session is one queued unit of work made of several typed requests to the same
// server. Nothing else is sent to that server while it runs.
type Session struct {
	ServerID, ActorID string
	// Action names the unit in command records. It never contains arguments.
	Action   string
	Priority int
	Lifetime time.Duration
	// Unrecorded leaves no command record. It is only for polling the game
	// script, and such a session can touch nothing but the script's own dvars.
	Unrecorded bool
	Permitted  func(context.Context) bool
	Run        func(context.Context, *Console) Outcome
	Done       func(Outcome)
}

// Console exposes the inspected IW4x commands HiveOps uses. Only Command sends free
// text, for the in-game owner command.
type Console struct {
	engine     *Engine
	ctx        context.Context
	peer       string
	credential Credential
	last       Reply
	requests   int
	own        bool // only the game script's dvars
}

// Open queues a session behind the same shadow, control, credential and endpoint
// checks as every other game-changing command.
func (e *Engine) Open(ctx context.Context, v Session) error {
	if !e.admit() {
		return ErrRateLimited
	}
	var outcome Outcome
	op := operation{
		directive: Directive{Action: v.Action, Priority: v.Priority}, confirmed: true,
		lifetime: CommandLifetime + v.Lifetime + 10*e.interval, permitted: v.Permitted, unrecorded: v.Unrecorded,
	}
	op.send = func(ctx context.Context, peer string, credential Credential) Reply {
		console := &Console{engine: e, ctx: ctx, peer: peer, credential: credential, last: Reply{State: "cancelled"}, own: v.Unrecorded}
		outcome = v.Run(ctx, console)
		reply := console.last
		// Replies can hold addresses and private messages, so they are never cached.
		reply.Output, reply.Detail = "", outcome.Detail
		return reply
	}
	op.done = func(reply Reply) { v.Done(settle(outcome, reply)) }
	_, err := e.enqueue(ctx, v.ServerID, v.ActorID, op)
	return err
}

func (c *Console) send(text string) (string, error) {
	if c.own && !ownDvar(text) {
		return "", ErrNotSent
	}
	if c.requests > 0 && !c.engine.pause(c.ctx) || c.ctx.Err() != nil {
		return "", ErrNotSent
	}
	c.requests++
	c.last = c.engine.exchange(c.ctx, c.peer, c.credential, text, c.engine.timeout)
	switch c.last.State {
	case "response_received":
		return c.last.Output, nil
	case "not_sent", "cancelled":
		return "", ErrNotSent
	}
	return "", ErrNoAnswer
}

// Wait holds the server's queue for a visible countdown, such as before a map change.
func (c *Console) Wait(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-c.ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *Console) Status() (string, error) {
	output, err := c.send("status")
	if err == nil && c.last.Limited {
		return "", ErrNoAnswer
	}
	return output, err
}

const messageLimit = 200

func (c *Console) Tell(slot int, text string) error {
	if slot < 0 || slot > 63 {
		return ErrNotSent
	}
	_, err := c.send("tellraw " + strconv.Itoa(slot) + " " + GameText(text, messageLimit))
	return err
}
func (c *Console) Say(text string) error {
	_, err := c.send("sayraw " + GameText(text, messageLimit))
	return err
}

// Command sends one checked free console command.
func (c *Console) Command(text string) (string, error) {
	if _, err := CheckConsole(text); err != nil {
		return "", ErrNotSent
	}
	output, err := c.send(strings.TrimSpace(text))
	return hidePasswords(output), err
}
func (c *Console) Mute(slot int) error   { return c.slot("muteClient", slot) }
func (c *Console) Unmute(slot int) error { return c.slot("unmute", slot) }

// slot commands take a slot just read from status and never an identity: the
// inspected IW4x unmute dereferences a missing client when given a GUID.
func (c *Console) slot(command string, slot int) error {
	if slot < 0 || slot > 63 {
		return ErrNotSent
	}
	_, err := c.send(command + " " + strconv.Itoa(slot))
	return err
}
func (c *Console) FastRestart() error { _, err := c.send("fast_restart"); return err }
func (c *Console) MapRotate() error   { _, err := c.send("map_rotate"); return err }
func (c *Console) Map(name string) error {
	if !mapName.MatchString(name) {
		return ErrNotSent
	}
	_, err := c.send("map " + name)
	return err
}
func (c *Console) GameType(name string) error {
	if !mapName.MatchString(name) {
		return ErrNotSent
	}
	_, err := c.send("set g_gametype " + name)
	return err
}

var readableDvars = map[string]bool{"sv_maprotation": true, "sv_maprotationcurrent": true, "g_gametype": true,
	"hiveops_script": true, "hiveops_result": true, "hiveops_radar_0": true, "hiveops_radar_1": true, "hiveops_radar_2": true, "hiveops_radar_3": true}
var dvarAnswer = regexp.MustCompile(`(?s)"([a-zA-Z0-9_]+)" is: "(.*?)" default: "`)
var colourCode = regexp.MustCompile(`\^[0-9:;]`)

// Dvar reads one of a few harmless settings by sending its name.
func (c *Console) Dvar(name string) (string, error) {
	if !readableDvars[strings.ToLower(name)] {
		return "", ErrNotSent
	}
	output, err := c.send(name)
	if err != nil {
		return "", err
	}
	m := dvarAnswer.FindStringSubmatch(colourCode.ReplaceAllString(output, ""))
	if m == nil || !strings.EqualFold(m[1], name) {
		return "", ErrNoAnswer
	}
	return strings.TrimSpace(m[2]), nil
}
