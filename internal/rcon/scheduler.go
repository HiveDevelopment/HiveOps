package rcon

import (
	"context"
	"sync"
	"time"
)

const GlobalQueueLimit = 256
const CommandLifetime = 30 * time.Second

type task struct {
	id, server, peer string
	priority         int
	order            uint64
	ctx              context.Context
	cancel           context.CancelFunc
	run              func(context.Context) Reply
	finish           func(Reply)
	started          bool
}
type Scheduler struct {
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	pending            []*task
	all                map[string]*task
	busy               map[string]bool
	next               map[string]time.Time
	failures           map[string]int
	active             int
	sequence           uint64
	workers, perServer int
	interval           time.Duration
	wake               chan struct{}
	jobs               chan *task
	stopped            chan struct{}
}
type QueueStatus struct {
	Queued         int   `json:"queued"`
	Running        int   `json:"running"`
	NextDispatchAt int64 `json:"next_dispatch_at,omitempty"`
}

func NewScheduler(ctx context.Context, workers, perServer int, interval time.Duration) *Scheduler {
	if workers < 1 {
		workers = 4
	}
	if perServer < 1 {
		perServer = 32
	}
	if interval <= 0 {
		interval = time.Second
	}
	child, cancel := context.WithCancel(ctx)
	s := &Scheduler{ctx: child, cancel: cancel, all: make(map[string]*task), busy: make(map[string]bool), next: make(map[string]time.Time), failures: make(map[string]int), workers: workers, perServer: perServer, interval: interval, wake: make(chan struct{}, 1), jobs: make(chan *task, workers), stopped: make(chan struct{})}
	go s.loop()
	return s
}
func (s *Scheduler) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *Scheduler) Enqueue(t *task, persist func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return ErrStopped
	}
	if len(s.pending) >= GlobalQueueLimit {
		return ErrFull
	}
	count := 0
	for _, queued := range s.pending {
		if queued.server == t.server {
			count++
		}
	}
	if count >= s.perServer {
		return ErrFull
	}
	// Nothing is dispatchable until its durable intent and audit entry exist.
	if err := persist(); err != nil {
		return err
	}
	s.sequence++
	t.order = s.sequence
	s.pending = append(s.pending, t)
	s.all[t.id] = t
	s.notify()
	return nil
}
func (s *Scheduler) Cancel(server, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.all[id]
	if t == nil || t.server != server {
		return false
	}
	t.cancel()
	s.notify()
	return true
}
func (s *Scheduler) CancelServer(server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.all {
		if t.server == server {
			t.cancel()
		}
	}
	s.notify()
}
func (s *Scheduler) Snapshot(server string) QueueStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	var status QueueStatus
	for _, t := range s.pending {
		if t.server == server {
			status.Queued++
			if next := s.next[t.peer].UnixMilli(); next > status.NextDispatchAt {
				status.NextDispatchAt = next
			}
		}
	}
	for _, t := range s.all {
		if t.server == server && t.started {
			status.Running = 1
		}
	}
	return status
}
func (s *Scheduler) Close() { s.cancel(); s.notify(); <-s.stopped }

func (s *Scheduler) loop() {
	var workers sync.WaitGroup
	for range s.workers {
		workers.Go(func() {
			for t := range s.jobs {
				reply := Reply{State: "cancelled", Detail: "Command cancelled before dispatch"}
				if t.ctx.Err() == nil {
					reply = t.run(t.ctx)
				}
				t.finish(reply)
				t.cancel()
				s.mu.Lock()
				delete(s.all, t.id)
				delete(s.busy, t.peer)
				s.active--
				if reply.State == "unknown" || reply.State == "not_sent" {
					s.failures[t.peer] = min(s.failures[t.peer]+1, 3)
				} else if reply.State == "response_received" {
					delete(s.failures, t.peer)
				}
				delay := s.interval * time.Duration(1<<s.failures[t.peer])
				delay = max(s.interval, min(delay, 30*time.Second))
				s.next[t.peer] = time.Now().Add(delay)
				s.mu.Unlock()
				s.notify()
			}
		})
	}
	defer func() { close(s.jobs); workers.Wait(); close(s.stopped) }()
	for {
		s.mu.Lock()
		now := time.Now()
		expired := make([]*task, 0)
		pending := s.pending[:0]
		for _, t := range s.pending {
			if t.ctx.Err() != nil {
				expired = append(expired, t)
				delete(s.all, t.id)
			} else {
				pending = append(pending, t)
			}
		}
		s.pending = pending
		used := make(map[string]bool)
		for _, t := range s.pending {
			used[t.peer] = true
		}
		for peer, next := range s.next {
			if !s.busy[peer] && !used[peer] && !next.After(now) {
				delete(s.next, peer)
				delete(s.failures, peer)
			}
		}
		dispatch := make([]*task, 0, s.workers)
		for s.active < s.workers {
			selected := -1
			for i, t := range s.pending {
				if s.busy[t.peer] || s.next[t.peer].After(now) {
					continue
				}
				if selected < 0 || t.priority < s.pending[selected].priority || (t.priority == s.pending[selected].priority && t.order < s.pending[selected].order) {
					selected = i
				}
			}
			if selected < 0 {
				break
			}
			t := s.pending[selected]
			s.pending = append(s.pending[:selected], s.pending[selected+1:]...)
			s.busy[t.peer] = true
			t.started = true
			s.active++
			dispatch = append(dispatch, t)
		}
		wait := time.Second
		for _, t := range s.pending {
			if next := s.next[t.peer]; next.After(now) {
				wait = min(wait, time.Until(next))
			}
		}
		stopping := s.ctx.Err() != nil
		if stopping {
			for _, t := range s.all {
				t.cancel()
			}
			for _, t := range s.pending {
				expired = append(expired, t)
				delete(s.all, t.id)
			}
			s.pending = nil
		}
		s.mu.Unlock()
		for _, t := range expired {
			t.finish(Reply{State: "cancelled", Detail: "Command expired or was cancelled before dispatch"})
			t.cancel()
		}
		for _, t := range dispatch {
			s.jobs <- t
		}
		if stopping {
			return
		}
		timer := time.NewTimer(max(wait, time.Millisecond))
		select {
		case <-s.ctx.Done():
			timer.Stop()
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
