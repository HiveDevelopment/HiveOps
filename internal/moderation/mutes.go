package moderation

import (
	"context"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

// IssueRanked is the in-game path. The rank is checked when the penalty is stored
// and again immediately before anything is sent.
func (m *Manager) IssueRanked(ctx context.Context, actor database.RankedActor, request database.PenaltyRequest) (database.Penalty, error) {
	penalty, actions, err := m.store.CreateRankedPenalty(ctx, actor, request, time.Now().UnixMilli())
	if err != nil {
		return penalty, err
	}
	for _, action := range actions {
		m.deliver(ctx, action, actor.PlayerID, func(ctx context.Context) bool {
			ok, err := m.store.Outranks(ctx, actor, action.ServerID, action.Penalty.PlayerID)
			return err == nil && ok && m.stands(ctx, action)
		})
	}
	m.issued(penalty)
	return penalty, nil
}

// IssueAutomatic applies an owner-configured rule.
func (m *Manager) IssueAutomatic(ctx context.Context, request database.PenaltyRequest) (database.Penalty, error) {
	penalty, actions, err := m.store.CreateAutomaticPenalty(ctx, request, time.Now().UnixMilli())
	if err != nil {
		return penalty, err
	}
	for _, action := range actions {
		m.deliver(ctx, action, database.SystemActor, func(ctx context.Context) bool { return m.stands(ctx, action) })
	}
	m.issued(penalty)
	return penalty, nil
}

// onPlayer runs one step against a player's current slot, read directly before it.
func onPlayer(guid, unchanged string, permitted func(context.Context) bool, step func(*rcon.Console, int) rcon.Outcome) func(context.Context, *rcon.Console) rcon.Outcome {
	return func(ctx context.Context, console *rcon.Console) rcon.Outcome {
		status, err := console.Status()
		if err != nil {
			return rcon.Outcome{State: "failed", Detail: "The server did not return a usable player list, so nothing was sent"}
		}
		player, err := locate(guid)(status)
		if err != nil {
			return rcon.Outcome{State: "failed", Detail: "The player list could not be read reliably, so nothing was sent"}
		}
		if !player.Connected {
			return rcon.Outcome{State: "not_connected", Detail: "The player was not on the server"}
		}
		if !permitted(ctx) {
			return rcon.Outcome{State: "failed", Detail: unchanged}
		}
		return step(console, player.Slot)
	}
}

func sent(err error, what string) (rcon.Outcome, bool) {
	switch {
	case err == nil:
		return rcon.Outcome{State: "sent", Detail: "The server answered the " + what}, true
	case errors.Is(err, rcon.ErrNotSent):
		return rcon.Outcome{State: "failed", Detail: "The " + what + " could not be sent"}, false
	}
	return rcon.Outcome{State: "uncertain", Detail: "The " + what + " was sent, but the server did not answer"}, false
}

func (m *Manager) mute(ctx context.Context, action database.PendingAction, actor string, permitted func(context.Context) bool, done func(rcon.Outcome)) error {
	p := action.Penalty
	return m.engine.Open(ctx, rcon.Session{ServerID: action.ServerID, ActorID: actor, Action: "mute", Priority: 6, Permitted: permitted, Done: done,
		Run: onPlayer(p.GUID, "The mute or permission ended before it was sent", permitted, func(console *rcon.Console, slot int) rcon.Outcome {
			outcome, ok := sent(console.Mute(slot), "mute")
			if ok {
				text := lang.T("You are muted. Reason: %s", p.Reason)
				if p.ExpiresAt > 0 {
					text = lang.T("You are muted for another %s. Reason: %s", lang.Length(lang.Game(), time.Until(time.UnixMilli(p.ExpiresAt))), p.Reason)
				}
				// The mute already worked; losing this explanation changes nothing.
				_ = console.Tell(slot, text)
			}
			return outcome
		})})
}

func (m *Manager) enforceMutes(ctx context.Context) error {
	now := time.Now().UnixMilli()
	actions, err := m.store.ClaimMutedSessions(ctx, now, claimBatch)
	for _, action := range actions {
		m.deliver(ctx, action, database.SystemActor, func(ctx context.Context) bool { return m.stands(ctx, action) })
	}
	if err != nil {
		return err
	}
	ended, err := m.store.ClaimMuteReleases(ctx, now, claimBatch)
	for _, action := range ended {
		permitted := func(ctx context.Context) bool {
			_, muted, err := m.store.StandingPenalty(ctx, action.ServerID, action.Penalty.PlayerID, database.PenaltyMute, time.Now().UnixMilli())
			return err == nil && !muted
		}
		finish := func(outcome rcon.Outcome) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := m.store.FinishMuteRelease(ctx, action, outcome.State == "sent", time.Now().UnixMilli(), time.Minute); err != nil {
				m.log.Warn("unmute outcome could not be recorded")
			}
		}
		if err := m.engine.Open(ctx, rcon.Session{ServerID: action.ServerID, ActorID: database.SystemActor, Action: "unmute", Priority: 6, Permitted: permitted, Done: finish,
			Run: onPlayer(action.Penalty.GUID, "The player was muted again", permitted, func(console *rcon.Console, slot int) rcon.Outcome {
				outcome, _ := sent(console.Unmute(slot), "unmute")
				return outcome
			})}); err != nil {
			finish(rcon.Outcome{State: "failed"})
		}
	}
	return err
}
