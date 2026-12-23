package pipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

const BatchSize = 128

type Processor struct {
	store              *database.Store
	log                *slog.Logger
	mu                 sync.RWMutex
	lastError          string
	playerHistoryError string
	lastProcessedAt    int64
	hidden             func(message string) bool
}

// HideChat adds messages that must stay out of public chat. Call it before Run.
func (p *Processor) HideChat(hidden func(message string) bool) { p.hidden = hidden }

func New(store *database.Store, log *slog.Logger) *Processor {
	return &Processor{store: store, log: log}
}

type Health struct {
	PlayerHistoryError string `json:"player_history_error,omitempty"`
	Error              string `json:"error,omitempty"`
	LastProcessedAt    int64  `json:"last_processed_at"`
}

func (p *Processor) Health() Health {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return Health{PlayerHistoryError: p.playerHistoryError, Error: p.lastError, LastProcessedAt: p.lastProcessedAt}
}
func (p *Processor) Run(ctx context.Context) {
	var workers sync.WaitGroup
	workers.Go(func() { p.runEvents(ctx) })
	workers.Go(func() { p.runPlayerHistory(ctx) })
	workers.Go(func() { p.runPlayerSessions(ctx) })
	workers.Go(func() { p.runStats(ctx) })
	workers.Wait()
}
func (p *Processor) runEvents(ctx context.Context) {
	for {
		batchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := p.ProcessBatch(batchCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		p.lastError = ""
		if err != nil {
			p.lastError = "Event processing paused; durable work is retained for retry"
		} else if n > 0 {
			p.lastProcessedAt = time.Now().UnixMilli()
		}
		p.mu.Unlock()
		wait := 200 * time.Millisecond
		if n == BatchSize && err == nil {
			wait = 10 * time.Millisecond
		}
		if err != nil {
			p.log.Warn("event processing failed; pending records retained")
			wait = 5 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

type pending struct {
	sequence            int64
	id, server          string
	source              string
	kind, payload, game string
	observed            int64
}

// ProcessBatch commits derived identity data and acknowledgements together. A
// crash before commit replays work; a crash after commit cannot apply it twice.
// No raw record is deleted and no historical rating is calculated here.
func (p *Processor) ProcessBatch(ctx context.Context) (int, error) {
	// Avoid taking the projection write lock on every idle poll. A producer that
	// arrives after this check is picked up by the next bounded worker pass.
	var pendingRecord int
	if err := p.store.DB.QueryRowContext(ctx, `SELECT 1 FROM event_outbox WHERE processed=0 LIMIT 1`).Scan(&pendingRecord); errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	tx, err := p.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := p.store.LockPlayerHistory(ctx, tx); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.sequence,e.kind,e.payload,e.ingested_at,g.game,e.id,e.server_id,e.source_id FROM event_outbox o JOIN events e ON e.id=o.event_id JOIN game_servers g ON g.id=e.server_id WHERE o.processed=0 ORDER BY o.sequence LIMIT 128`)
	if err != nil {
		return 0, err
	}
	batch := make([]pending, 0, BatchSize)
	for rows.Next() {
		var v pending
		if err := rows.Scan(&v.sequence, &v.kind, &v.payload, &v.observed, &v.game, &v.id, &v.server, &v.source); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, event := range batch {
		result, err := tx.ExecContext(ctx, p.store.Bind(`UPDATE event_outbox SET processed=1 WHERE sequence=? AND processed=0`), event.sequence)
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		var record struct {
			Fields map[string]string `json:"fields"`
		}
		if err := json.Unmarshal([]byte(event.payload), &record); err != nil {
			return 0, errors.New("invalid durable event payload")
		}
		for guid, name := range identity.Observations(event.kind, record.Fields) {
			if guid == "" || len(guid) > 128 {
				continue
			}
			if err := p.observe(ctx, tx, event.game, guid, name, event.observed); err != nil {
				return 0, err
			}
		}
		if err := p.store.RecordPlayerObservations(ctx, tx, event.id, event.server, event.game, event.kind, record.Fields, event.observed, event.sequence); err != nil {
			return 0, err
		}
		if err := p.community(ctx, tx, event, record.Fields); err != nil {
			return 0, err
		}
		if err := p.match(ctx, tx, event, record.Fields); err != nil {
			return 0, err
		}
		processed++
	}
	if processed > 0 {
		if _, err := tx.ExecContext(ctx, p.store.Bind(`UPDATE pipeline_counters SET processed=processed+? WHERE id=1`), processed); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return processed, nil
}

func (p *Processor) observe(ctx context.Context, tx *sql.Tx, game, guid, name string, at int64) error {
	id := identity.ID(game, guid)
	name = identity.Name(name, guid)
	var oldName string
	var first, last int64
	err := tx.QueryRowContext(ctx, p.store.Bind(`SELECT name,first_observed_at,last_observed_at FROM players WHERE id=?`), id).Scan(&oldName, &first, &last)
	if errors.Is(err, sql.ErrNoRows) {
		classification := identity.Classification(guid)
		if _, err := tx.ExecContext(ctx, p.store.Bind(`INSERT INTO players(id,game,guid,name,classification,first_observed_at,last_observed_at,observations) VALUES (?,?,?,?,?,?,?,1)`), id, game, guid, name, classification, at, at); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE pipeline_counters SET players=players+1 WHERE id=1`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		currentName := name
		if last > at {
			currentName = oldName
		}
		if _, err := tx.ExecContext(ctx, p.store.Bind(`UPDATE players SET name=?,first_observed_at=?,last_observed_at=?,observations=observations+1 WHERE id=?`), currentName, min(first, at), max(last, at), id); err != nil {
			return err
		}
	}
	var aliasFirst, aliasLast int64
	err = tx.QueryRowContext(ctx, p.store.Bind(`SELECT first_observed_at,last_observed_at FROM player_aliases WHERE player_id=? AND name=?`), id, name).Scan(&aliasFirst, &aliasLast)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, p.store.Bind(`INSERT INTO player_aliases(player_id,name,first_observed_at,last_observed_at) VALUES (?,?,?,?)`), id, name, at, at)
	} else if err == nil {
		_, err = tx.ExecContext(ctx, p.store.Bind(`UPDATE player_aliases SET first_observed_at=?,last_observed_at=? WHERE player_id=? AND name=?`), min(aliasFirst, at), max(aliasLast, at), id, name)
	}
	return err
}
