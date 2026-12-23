// Package moderation turns recorded penalties into game-server actions and keeps
// active bans enforced. It decides nothing about who may issue a penalty; the
// store checks that, and every action is re-authorised just before dispatch.
package moderation

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/roster"
)

const claimBatch = 16

type Manager struct {
	store  *database.Store
	engine *rcon.Engine
	shadow bool
	log    *slog.Logger
	poll   time.Duration
	wake   chan struct{}
	notify []func(database.Penalty)

	healthy  func(string) bool
	presence time.Duration
}

func New(ctx context.Context, store *database.Store, engine *rcon.Engine, shadow bool, log *slog.Logger) (*Manager, error) {
	if err := store.RecoverPenaltyDeliveries(ctx); err != nil {
		return nil, errors.New("cannot recover interrupted moderation records")
	}
	return &Manager{store: store, engine: engine, shadow: shadow, log: log, poll: time.Second, presence: presencePoll, wake: make(chan struct{}, 1)}, nil
}

// Issue records the penalty first. A delivery problem never loses the record; it
// is stored beside it and shown to staff.
func (m *Manager) Issue(ctx context.Context, actor database.User, request database.PenaltyRequest) (database.Penalty, error) {
	penalty, actions, err := m.store.CreatePenalty(ctx, actor, request, time.Now().UnixMilli())
	if err != nil {
		return penalty, err
	}
	for _, action := range actions {
		m.deliver(ctx, action, actor.ID, func(ctx context.Context) bool {
			allowed, err := m.store.ServerAllowed(ctx, actor.ID, action.ServerID, database.PenaltyCapability(request.Kind))
			return err == nil && allowed && m.stands(ctx, action)
		})
	}
	if request.AllServers {
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
	m.issued(penalty)
	return penalty, nil
}

// OnPenalty registers what hears about new penalties. Call it before Run. Shadow
// mode stays silent, because its penalties are not enforced.
func (m *Manager) OnPenalty(notify func(database.Penalty)) { m.notify = append(m.notify, notify) }

func (m *Manager) issued(p database.Penalty) {
	if m.shadow {
		return
	}
	for _, notify := range m.notify {
		notify(p)
	}
}

// Eject removes one connected player without recording a penalty. done always
// runs exactly once, also when nothing could be queued.
func (m *Manager) Eject(ctx context.Context, server, guid, message string, permitted func(context.Context) bool, done func(rcon.Outcome)) {
	if err := m.engine.Remove(ctx, rcon.Removal{ServerID: server, ActorID: database.SystemActor, Message: message, Permitted: permitted, Locate: locate(guid), Done: done}); err != nil {
		done(refused(err))
	}
}

func (m *Manager) stands(ctx context.Context, action database.PendingAction) bool {
	ok, err := m.store.PenaltyStands(ctx, action.Penalty.ID, time.Now().UnixMilli())
	return err == nil && ok
}

func (m *Manager) deliver(ctx context.Context, action database.PendingAction, actor string, permitted func(context.Context) bool) {
	done := func(outcome rcon.Outcome) { m.record(action, outcome) }
	var err error
	switch action.Penalty.Kind {
	case database.PenaltyMute, database.PenaltyTempMute:
		err = m.mute(ctx, action, actor, permitted, done)
	case database.PenaltyWarn:
		err = m.engine.Broadcast(ctx, action.ServerID, actor, warningText(action), permitted, done)
	default:
		err = m.engine.Remove(ctx, rcon.Removal{ServerID: action.ServerID, ActorID: actor, Message: RemovalText(action.Penalty, time.Now()), Permitted: permitted, Locate: locate(action.Penalty.GUID), Done: done})
	}
	if err != nil {
		m.record(action, refused(err))
	}
}

// refused explains why nothing was queued.
func refused(err error) rcon.Outcome {
	switch {
	case errors.Is(err, rcon.ErrShadow):
		return rcon.Outcome{State: "shadow", Detail: "Shadow mode is on, so nothing was sent to the game server"}
	case errors.Is(err, rcon.ErrFull), errors.Is(err, rcon.ErrRateLimited), errors.Is(err, rcon.ErrStopped), errors.Is(err, rcon.ErrPersistence):
		return rcon.Outcome{State: "failed", Detail: "The command queue was unavailable, so nothing was sent"}
	case errors.Is(err, rcon.ErrPermission):
		return rcon.Outcome{State: "failed", Detail: "The penalty or permission ended before anything was sent"}
	}
	return rcon.Outcome{State: "blocked", Detail: "Nothing was sent: " + err.Error()}
}

// record outlives the request that caused it, but not an unavailable database.
func (m *Manager) record(action database.PendingAction, outcome rcon.Outcome) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.store.FinishDelivery(ctx, action, outcome.State, outcome.Detail, time.Now().UnixMilli()); err != nil {
		m.log.Warn("moderation outcome could not be recorded", "penalty_id", action.Penalty.ID)
	}
}

// Run removes banned players who are connected or come back, mutes muted ones
// once per connection and undoes mutes that ended. Shadow mode never
// reaches the queue, so waiting bans do not fill the command history.
func (m *Manager) Run(ctx context.Context) {
	if m.shadow {
		<-ctx.Done()
		return
	}
	watching := make(chan struct{})
	go func() { defer close(watching); m.watch(ctx) }()
	defer func() { <-watching }()
	for {
		pause := m.poll
		if err := m.enforce(ctx); err != nil && ctx.Err() == nil {
			m.log.Warn("ban enforcement paused; active bans retained")
			pause = 5 * time.Second
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (m *Manager) enforce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	actions, err := m.store.ClaimBannedSessions(ctx, time.Now().UnixMilli(), claimBatch)
	for _, action := range actions {
		m.deliver(ctx, action, database.SystemActor, func(ctx context.Context) bool { return m.stands(ctx, action) })
	}
	if err != nil {
		return err
	}
	return m.enforceMutes(ctx)
}

func locate(guid string) func(string) (rcon.Presence, error) {
	return func(status string) (rcon.Presence, error) {
		slot, connected, err := roster.Locate(status, guid)
		return rcon.Presence{Slot: slot, Connected: connected}, err
	}
}

func warningText(action database.PendingAction) string {
	name := rcon.GameText(action.Penalty.Name, 64)
	if action.Warnings > 0 {
		return lang.T("Warning (%d of %d) for %s: %s", action.Warnings, database.WarningLimit, name, action.Penalty.Reason)
	}
	return lang.T("Warning for %s: %s", name, action.Penalty.Reason)
}

// RemovalText is what a removed player reads.
func RemovalText(p database.Penalty, now time.Time) string {
	switch p.Kind {
	case database.PenaltyBan:
		return lang.T("You are permanently banned. Reason: %s", p.Reason)
	case database.PenaltyTempBan:
		return lang.T("You are temporarily banned for another %s. Reason: %s", lang.Length(lang.Game(), time.UnixMilli(p.ExpiresAt).Sub(now)), p.Reason)
	default:
		return lang.T("You were kicked. Reason: %s", p.Reason)
	}
}
