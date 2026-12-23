package monitor

import (
	"context"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/game/iw4x"
)

type State struct {
	Status    string            `json:"status"`
	CheckedAt int64             `json:"checked_at"`
	LatencyMS int64             `json:"latency_ms"`
	Info      map[string]string `json:"info,omitempty"`
}
type Manager struct {
	store  *database.Store
	log    *slog.Logger
	mu     sync.RWMutex
	states map[string]State
}

func New(store *database.Store, log *slog.Logger) *Manager {
	return &Manager{store: store, log: log, states: make(map[string]State)}
}
func (m *Manager) Snapshot() map[string]State {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]State, len(m.states))
	for k, v := range m.states {
		result[k] = v
	}
	return result
}

// MaxClients is the slot count from a recent answer, or 0 when it is unknown.
func (m *Manager) MaxClients(server string) int {
	m.mu.RLock()
	v := m.states[server]
	m.mu.RUnlock()
	n, err := strconv.Atoi(v.Info["sv_maxclients"])
	if err != nil || n < 1 || n > 64 || time.Now().Unix()-v.CheckedAt > 120 {
		return 0
	}
	return n
}

// Four workers share a bounded queue. Each server appears once per completed
// round; rounds are separated by 30s. Slow networks lengthen the interval.
func (m *Manager) Run(ctx context.Context) {
	jobs := make(chan database.Server, 16)
	var workers sync.WaitGroup
	var round sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for server := range jobs {
				start := time.Now()
				info, err := iw4x.QueryInfo(ctx, net.JoinHostPort(server.Address, strconv.Itoa(server.Port)))
				state := State{Status: "online", CheckedAt: time.Now().Unix(), LatencyMS: time.Since(start).Milliseconds(), Info: info}
				if err != nil {
					state.Status = "unreachable"
				}
				m.mu.Lock()
				m.states[server.ID] = state
				m.mu.Unlock()
				if err := m.store.SavePopulation(ctx, server.ID, Population(state)); err != nil && ctx.Err() == nil {
					m.log.Warn("population observation could not be stored")
				}
				round.Done()
			}
		})
	}
	defer func() { close(jobs); workers.Wait() }()
	for {
		servers, err := m.store.Servers(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			m.log.Warn("monitor cannot load registered servers")
		} else {
			active := make(map[string]bool, len(servers))
			for _, s := range servers {
				active[s.ID] = true
			}
			m.mu.Lock()
			for id := range m.states {
				if !active[id] {
					delete(m.states, id)
				}
			}
			m.mu.Unlock()
			for _, server := range servers {
				if ctx.Err() != nil {
					break
				}
				round.Add(1)
				select {
				case jobs <- server:
				case <-ctx.Done():
					round.Done()
				}
			}
			round.Wait()
		}
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}
