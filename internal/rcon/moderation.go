package rcon

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

// Outcome separates what was observed from what was merely sent.
type Outcome struct {
	State  string
	Detail string
}

// Presence is one player's row in a complete status response.
type Presence struct {
	Slot      int
	Connected bool
}

// Removal describes a kick aimed at an identity. Slots are reused, so a slot is
// never accepted from a caller: it is read from status directly before the kick.
type Removal struct {
	ServerID, ActorID string
	Message           string
	Permitted         func(context.Context) bool
	Locate            func(status string) (Presence, error)
	Done              func(Outcome)
}

// GameText makes untrusted text safe inside one quoted console argument.
func GameText(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar || strings.ContainsRune(";\"\\$`%", r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return strings.TrimSpace(text)
}

// Remove runs status, clientkick and status as one unit on the server's queue.
// clientkick {slot} "{reason}" is the form the inspected IW4MAdmin IW4x parser
// sends. Confirmation comes only from the player disappearing between the reads.
func (e *Engine) Remove(ctx context.Context, r Removal) error {
	if !e.admit() {
		return ErrRateLimited
	}
	var outcome Outcome
	message := GameText(r.Message, 200)
	op := operation{
		directive: Directive{Action: "kick", Priority: 5}, confirmed: true,
		lifetime: CommandLifetime + 2*e.interval, permitted: r.Permitted,
	}
	op.send = func(ctx context.Context, peer string, credential Credential) Reply {
		reply, result := e.remove(ctx, peer, credential, message, r)
		outcome = result
		reply.Detail = result.Detail
		// Status text contains addresses and is never cached for this action.
		reply.Output = ""
		return reply
	}
	op.done = func(reply Reply) { r.Done(settle(outcome, reply)) }
	_, err := e.enqueue(ctx, r.ServerID, r.ActorID, op)
	return err
}

func (e *Engine) remove(ctx context.Context, peer string, credential Credential, message string, r Removal) (Reply, Outcome) {
	before := e.exchange(ctx, peer, credential, "status", e.timeout)
	if before.State != "response_received" || before.Limited {
		return before, Outcome{"failed", "The server did not return a usable player list, so nothing was sent"}
	}
	player, err := r.Locate(before.Output)
	if err != nil {
		return before, Outcome{"failed", "The player list could not be read reliably, so nothing was sent"}
	}
	if !player.Connected {
		return before, Outcome{"not_connected", "The player was not on the server"}
	}
	if !e.pause(ctx) {
		return Reply{State: "cancelled"}, Outcome{"failed", "Cancelled before the kick was sent"}
	}
	// The ban may have been lifted, or permission removed, during the first read.
	if !r.Permitted(ctx) {
		return Reply{State: "cancelled"}, Outcome{"failed", "The penalty or permission ended before the kick was sent"}
	}
	kick := e.exchange(ctx, peer, credential, "clientkick "+strconv.Itoa(player.Slot)+" \""+message+"\"", e.timeout)
	if kick.State == "not_sent" {
		return kick, Outcome{"failed", "The kick could not be sent"}
	}
	uncertain := Outcome{"uncertain", "The kick was sent, but its result could not be checked"}
	if !e.pause(ctx) {
		return kick, uncertain
	}
	after := e.exchange(ctx, peer, credential, "status", e.timeout)
	if after.State != "response_received" || after.Limited {
		return kick, uncertain
	}
	player, err = r.Locate(after.Output)
	if err != nil {
		return kick, uncertain
	}
	if player.Connected {
		return kick, Outcome{"failed", "The player was still connected after the kick"}
	}
	return kick, Outcome{"confirmed", "The player left the server after the kick"}
}

// Observe reads the player list for HiveOps itself. It changes nothing, so shadow
// mode allows it. The text holds player addresses: it goes only to done and is
// never cached or stored with the command record.
func (e *Engine) Observe(ctx context.Context, serverID, actorID string, permitted func(context.Context) bool, done func(status string, ok bool)) error {
	return e.observe(ctx, serverID, actorID, false, permitted, done)
}

// Watch is Observe for polling that repeats every few seconds. It passes the same
// checks, but leaves no command record.
func (e *Engine) Watch(ctx context.Context, serverID string, permitted func(context.Context) bool, done func(status string, ok bool)) error {
	return e.observe(ctx, serverID, database.SystemActor, true, permitted, done)
}

func (e *Engine) observe(ctx context.Context, serverID, actorID string, unrecorded bool, permitted func(context.Context) bool, done func(status string, ok bool)) error {
	if !e.admit() {
		return ErrRateLimited
	}
	text, ok := "", false
	_, err := e.enqueue(ctx, serverID, actorID, operation{
		directive: Directive{Action: "players", ReadOnly: true, Priority: 45}, confirmed: true, lifetime: CommandLifetime, permitted: permitted, unrecorded: unrecorded,
		send: func(ctx context.Context, peer string, credential Credential) Reply {
			reply := e.exchange(ctx, peer, credential, "status", e.timeout)
			text, ok = reply.Output, reply.State == "response_received" && !reply.Limited
			reply.Output = ""
			return reply
		},
		done: func(Reply) { done(text, ok) },
	})
	return err
}

// pause respects the configured spacing between requests to the same server.
func (e *Engine) pause(ctx context.Context) bool {
	timer := time.NewTimer(e.interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Broadcast sends one moderation notice to the whole server, as IW4MAdmin does.
func (e *Engine) Broadcast(ctx context.Context, serverID, actorID, text string, permitted func(context.Context) bool, done func(Outcome)) error {
	if !e.admit() {
		return ErrRateLimited
	}
	directive := Directive{Text: "sayraw " + GameText(text, 300), Action: "warn", Priority: 8}
	_, err := e.enqueue(ctx, serverID, actorID, operation{
		directive: directive, confirmed: true, lifetime: CommandLifetime, permitted: permitted,
		send: func(ctx context.Context, peer string, credential Credential) Reply {
			return e.exchange(ctx, peer, credential, directive.Text, e.timeout)
		},
		done: func(reply Reply) {
			var outcome Outcome
			if reply.State == "response_received" {
				outcome = Outcome{"sent", "The server answered the warning message"}
			}
			done(settle(outcome, reply))
		},
	})
	return err
}

func settle(outcome Outcome, reply Reply) Outcome {
	if outcome.State != "" {
		return outcome
	}
	if reply.State == "unknown" {
		return Outcome{"uncertain", "Sent, but the server did not answer"}
	}
	return Outcome{"failed", reply.Detail}
}
