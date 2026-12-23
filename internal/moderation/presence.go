package moderation

import (
	"context"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/roster"
)

const (
	presencePoll = 10 * time.Second
	// One answer can miss a player, so somebody has gone only after two.
	absences = 2
)

type playerList struct {
	source database.SilentSource
	text   string
	ok     bool
}

// Follow tells the manager which servers have a healthy live log. Call it before
// Run. Without it, only logged joins and chat show that a player is connected.
func (m *Manager) Follow(healthy func(string) bool) { m.healthy = healthy }

// watch reads the player list of servers whose log records no joins. Everything
// that waits for a connection, such as a ban, then works there too.
func (m *Manager) watch(ctx context.Context) {
	if m.healthy == nil {
		return
	}
	lists := make(chan playerList, 32)
	asking := map[string]time.Time{}
	missed := map[string]map[string]int{}
	ticker := time.NewTicker(m.presence)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case v := <-lists:
			delete(asking, v.source.ServerID)
			if !v.ok || !m.healthy(v.source.ServerID) {
				continue
			}
			if err := m.present(ctx, v, missed); err != nil && ctx.Err() == nil {
				m.log.Warn("the player list could not be compared with known connections", "server_id", v.source.ServerID)
			}
		case <-ticker.C:
			sources, err := m.store.SilentSources(ctx)
			if err != nil {
				if ctx.Err() == nil {
					m.log.Warn("servers without logged joins could not be read")
				}
				continue
			}
			for _, source := range sources {
				if since, waiting := asking[source.ServerID]; waiting && time.Since(since) < time.Minute || !m.healthy(source.ServerID) {
					continue
				}
				err = m.engine.Watch(ctx, source.ServerID, func(context.Context) bool { return true }, func(text string, ok bool) {
					select {
					case lists <- playerList{source, text, ok}:
					default:
					}
				})
				if err == nil {
					asking[source.ServerID] = time.Now()
				}
			}
		}
	}
}

func (m *Manager) present(ctx context.Context, v playerList, missed map[string]map[string]int) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, rows, err := roster.Connected(v.text)
	if err != nil {
		return err
	}
	open, err := m.store.OpenConnections(ctx, v.source.ServerID)
	if err != nil {
		return err
	}
	absent, gone := map[string]int{}, []string{}
	for guid := range open {
		// Locate refuses to call somebody absent when a row was unreadable.
		if _, connected, err := roster.Locate(v.text, guid); err != nil || connected {
			continue
		}
		if absent[guid] = missed[v.source.ServerID][guid] + 1; absent[guid] >= absences {
			gone = append(gone, guid)
		}
	}
	missed[v.source.ServerID] = absent
	seen := make([]database.SeenPlayer, 0, len(rows))
	for _, row := range rows {
		seen = append(seen, database.SeenPlayer{GUID: row.GUID, Name: row.Name, Slot: row.Slot})
	}
	return m.store.SyncConnections(ctx, v.source, seen, gone, time.Now().UnixMilli())
}
