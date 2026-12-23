package ingestion

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

type SourceStatus struct {
	ServerID  string `json:"server_id"`
	Status    string `json:"status"`
	Position  int64  `json:"position"`
	Imported  int64  `json:"imported_this_run"`
	UpdatedAt int64  `json:"updated_at"`
	Error     string `json:"error,omitempty"`
	CaughtUp  bool   `json:"caught_up"`
	// StatsFile is the state of the server's statistics file, if it has one.
	StatsFile *SourceStatus `json:"stats_file,omitempty"`
}
type Supervisor struct {
	store   *database.Store
	sources []config.LogSource
	log     *slog.Logger
	mu      sync.RWMutex
	status  map[string]SourceStatus

	listener Listener
}

func statusKey(source config.LogSource) string {
	if source.Stats {
		return source.ServerID + "/stats"
	}
	return source.ServerID
}

// Listen must be called before Run.
func (s *Supervisor) Listen(listener Listener) { s.listener = listener }

func NewSupervisor(s *database.Store, sources []config.LogSource, log *slog.Logger) *Supervisor {
	status := make(map[string]SourceStatus, len(sources))
	for _, source := range sources {
		status[statusKey(source)] = SourceStatus{ServerID: source.ServerID, Status: "waiting"}
	}
	return &Supervisor{store: s, sources: sources, log: log, status: status}
}
func (s *Supervisor) Snapshot() map[string]SourceStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make(map[string]SourceStatus, len(s.status))
	for k, v := range s.status {
		if strings.HasSuffix(k, "/stats") {
			continue
		}
		if stats, ok := s.status[k+"/stats"]; ok {
			v.StatsFile = &stats
		}
		result[k] = v
	}
	return result
}
func (s *Supervisor) Run(ctx context.Context) {
	// Kills in a game log count only while the server's statistics file is quiet.
	// After a start both may hold the same backlog, so the file has to be read
	// first, or its kills would be counted from the log as well.
	files := map[string]*sync.WaitGroup{}
	for _, source := range s.sources {
		if files[source.ServerID] == nil {
			files[source.ServerID] = &sync.WaitGroup{}
		}
		if source.Stats {
			files[source.ServerID].Add(1)
		}
	}
	var workers sync.WaitGroup
	for _, source := range s.sources {
		file := files[source.ServerID]
		workers.Go(func() {
			if source.Stats {
				read := sync.OnceFunc(file.Done)
				defer read()
				s.follow(ctx, source, read)
				return
			}
			// Ends on shutdown too, because the file's reader then returns.
			file.Wait()
			s.follow(ctx, source, func() {})
		})
	}
	workers.Wait()
}

// follow calls read after the first successful poll. It does so after a second
// failure as well, so that a missing statistics file cannot hold up the game log.
func (s *Supervisor) follow(ctx context.Context, source config.LogSource, read func()) {
	tailer, err := NewTailer(s.store, source.ServerID, source.Path)
	if source.URL != "" {
		tailer, err = NewRemoteTailer(s.store, source)
	}
	if err != nil {
		s.log.Error("invalid live log source", "server_id", source.ServerID)
		s.mu.Lock()
		s.status[statusKey(source)] = SourceStatus{ServerID: source.ServerID, Status: "error", Error: "Log source unavailable; check local path or relay URL/token configuration."}
		s.mu.Unlock()
		return
	}
	defer tailer.Close()
	if source.Stats {
		tailer.followStats()
	} else {
		tailer.listener = s.listener
	}
	status, failures := SourceStatus{ServerID: source.ServerID, Status: "waiting"}, 0
	for {
		pollCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		report, err := tailer.Poll(pollCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		status.UpdatedAt = time.Now().UnixMilli()
		status.Error = ""
		status.Status = "following"
		status.CaughtUp = err == nil && report.Imported < BatchSize
		pause := time.Second
		if err != nil {
			status.Status = "error"
			status.Error = "Log reading paused; checkpoints retained for retry. Check source availability, relay authentication/TLS, rotation retention and the 16 KiB line limit."
			pause = 5 * time.Second
			s.log.Warn("live log read failed; checkpoint retained", "server_id", source.ServerID)
		} else {
			status.Position = report.Position
			status.Imported += report.Imported
			if report.Imported == BatchSize {
				pause = 10 * time.Millisecond
			}
		}
		if err != nil {
			failures++
		}
		if err == nil || failures == 2 {
			read()
		}
		s.mu.Lock()
		s.status[statusKey(source)] = status
		s.mu.Unlock()
		timer := time.NewTimer(pause)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

// K/D requires one configured live source that has reached its captured tail.
func (s *Supervisor) HealthyServer(id string) bool {
	count := 0
	for _, source := range s.sources {
		if source.ServerID == id && !source.Stats {
			count++
		}
	}
	if count != 1 {
		return false
	}
	s.mu.RLock()
	v, ok := s.status[id]
	s.mu.RUnlock()
	return ok && v.Status == "following" && v.CaughtUp && time.Now().UnixMilli()-v.UpdatedAt < 5000
}
