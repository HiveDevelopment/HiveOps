package roster

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

type Snapshot struct {
	Status         string   `json:"status"`
	CheckedAt      int64    `json:"checked_at"`
	Map            string   `json:"map,omitempty"`
	MatchID        string   `json:"match_id,omitempty"`
	Players        []Player `json:"players"`
	revision, host string
	port           int
}
type Manager struct {
	store     *database.Store
	engine    *rcon.Engine
	mu        sync.RWMutex
	snapshots map[string]Snapshot
	healthy   func(string) bool
}
type pollJob struct {
	sub   database.RosterSubscription
	round *sync.WaitGroup
}

func New(store *database.Store, engine *rcon.Engine, healthy ...func(string) bool) *Manager {
	m := &Manager{store: store, engine: engine, snapshots: make(map[string]Snapshot), healthy: func(string) bool { return false }}
	if len(healthy) > 0 && healthy[0] != nil {
		m.healthy = healthy[0]
	}
	return m
}
func (m *Manager) Run(ctx context.Context) {
	jobs := make(chan pollJob, 16)
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for job := range jobs {
				m.collect(ctx, job.sub)
				job.round.Done()
			}
		})
	}
	defer func() { close(jobs); workers.Wait() }()
	for ctx.Err() == nil {
		subs, err := m.store.RosterSubscriptions(ctx)
		if err == nil {
			enabled := make(map[string]bool, len(subs))
			for _, sub := range subs {
				enabled[sub.ServerID] = true
			}
			m.mu.Lock()
			for id := range m.snapshots {
				if !enabled[id] {
					delete(m.snapshots, id)
				}
			}
			m.mu.Unlock()
			var round sync.WaitGroup
			// Enqueue bounded work; one round must complete before the next.
			for _, sub := range subs {
				if ctx.Err() != nil {
					break
				}
				round.Add(1)
				select {
				case jobs <- pollJob{sub, &round}:
				case <-ctx.Done():
					round.Done()
				}
			}
			round.Wait()
		}
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
func (m *Manager) collect(ctx context.Context, sub database.RosterSubscription) {
	config, err := m.store.RCONSettings(ctx, sub.ServerID)
	if err != nil || !config.RosterPolling {
		return
	}
	generation, _ := m.generation(ctx, sub.ServerID)
	result := Snapshot{Status: "unavailable", CheckedAt: time.Now().UnixMilli(), Players: []Player{}, revision: config.Revision, host: config.BoundHost, port: config.BoundPort}
	defer func() { m.mu.Lock(); m.snapshots[sub.ServerID] = result; m.mu.Unlock() }()
	command, err := m.engine.Submit(ctx, sub.ServerID, sub.ActorID, rcon.Request{Action: "status"})
	if err != nil {
		return
	}
	pollCtx, cancel := context.WithTimeout(ctx, 31*time.Second)
	defer cancel()
	defer func() {
		cancelCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()
		m.engine.Cancel(cancelCtx, sub.ServerID, command.ID, sub.ActorID)
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-pollCtx.Done():
			return
		case <-ticker.C:
			view, err := m.engine.Command(pollCtx, sub.ServerID, command.ID)
			if err != nil {
				return
			}
			if view.Response == nil {
				if view.CompletionRecorded {
					return
				}
				continue
			}
			if !view.CompletionRecorded {
				continue
			}
			if view.Response.State != "response_received" || view.Response.Limited {
				return
			}
			name, players, err := ParseStatus(view.Response.Output)
			if err != nil {
				return
			}
			id, counts, err := m.store.MatchCounts(pollCtx, sub.ServerID, name)
			if err != nil || id != generation {
				id = ""
				counts = nil
			}
			summary, err := m.store.PipelineSummary(pollCtx)
			if err != nil || summary.Pending > 0 || !m.healthy(sub.ServerID) {
				id = ""
				counts = nil
			}
			for i := range players {
				if counts != nil {
					v := counts[players[i].GUID]
					players[i].Kills = &v.Kills
					players[i].Deaths = &v.Deaths
				}
				hash := sha256.Sum256([]byte("iw4x\x00" + players[i].GUID))
				profile := hex.EncodeToString(hash[:])
				if _, err := m.store.PublicPlayer(pollCtx, profile); err == nil {
					players[i].ProfileID = profile
				}
			}
			sort.SliceStable(players, func(i, j int) bool {
				if players[i].Score != players[j].Score {
					return players[i].Score > players[j].Score
				}
				return players[i].Slot < players[j].Slot
			})
			result.Status = "ready"
			result.Map = name
			result.MatchID = id
			result.Players = players
			result.CheckedAt = time.Now().UnixMilli()
			return
		}
	}
}
func (m *Manager) generation(ctx context.Context, server string) (string, error) {
	var id string
	err := m.store.DB.QueryRowContext(ctx, m.store.Bind(`SELECT match_id FROM current_matches WHERE server_id=? AND active=1`), server).Scan(&id)
	return id, err
}
func (m *Manager) Public(ctx context.Context, server database.Server) Snapshot {
	empty := func(state string) Snapshot { return Snapshot{Status: state, Players: []Player{}} }
	settings, err := m.store.RCONSettings(ctx, server.ID)
	if err != nil || !settings.RosterPolling {
		return empty("disabled")
	}
	var actor string
	if err = m.store.DB.QueryRowContext(ctx, m.store.Bind(`SELECT actor_id FROM roster_subscriptions WHERE server_id=?`), server.ID).Scan(&actor); err != nil {
		return empty("disabled")
	}
	allowed, err := m.store.ServerAllowed(ctx, actor, server.ID, "rcon.execute")
	if err != nil || !allowed {
		return empty("disabled")
	}
	m.mu.RLock()
	v, ok := m.snapshots[server.ID]
	m.mu.RUnlock()
	if !ok {
		return empty("waiting")
	}
	if settings.Revision != v.revision || server.Address != v.host || server.Port != v.port {
		return empty("waiting")
	}
	if time.Now().UnixMilli()-v.CheckedAt > 90000 {
		return empty("stale")
	}
	id, _ := m.generation(ctx, server.ID)
	if v.MatchID != "" && id != v.MatchID {
		return empty("waiting")
	}
	v.Players = append([]Player{}, v.Players...)
	summary, summaryErr := m.store.PipelineSummary(ctx)
	if !m.healthy(server.ID) || summaryErr != nil || summary.Pending > 0 {
		v.MatchID = ""
		for i := range v.Players {
			v.Players[i].Kills = nil
			v.Players[i].Deaths = nil
		}
	}
	return v
}
