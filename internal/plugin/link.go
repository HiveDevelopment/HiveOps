package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime/debug"
	"sync"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

// HiveOps and a plugin program talk over the program's standard input and output, one
// JSON message on each line. Both sides can ask, and both answer.

const (
	mostMessage = 32 << 20
	mostAtOnce  = 64
)

type message struct {
	ID     int64           `json:"id"`
	Method string          `json:"method,omitempty"` // empty for an answer
	Value  json.RawMessage `json:"value,omitempty"`
	Error  *failure        `json:"error,omitempty"`
}

// failure is an error on its way to the other side.
type failure struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Status int    `json:"status,omitempty"`
}

var errEnded = errors.New("the plugin program ended")

func failed(err error) *failure {
	var page PageError
	switch {
	case errors.As(err, &page):
		return &failure{"page", page.Text, page.Status}
	case chat.Refused(err):
		return &failure{"answer", err.Error(), 0}
	case errors.Is(err, ErrSettings):
		return &failure{"settings", err.Error(), 0}
	case errors.Is(err, ErrUnknown):
		return &failure{"unknown", "", 0}
	case errors.Is(err, database.ErrAccessDenied):
		return &failure{"denied", "", 0}
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return &failure{"ended", "", 0}
	}
	return &failure{"", err.Error(), 0}
}

func (f *failure) err() error {
	switch f.Kind {
	case "page":
		if f.Status < 400 || f.Status > 599 {
			f.Status = 500
		}
		return PageError{f.Status, f.Text}
	case "answer":
		return chat.Refuse(f.Text)
	case "settings":
		return settingsError(f.Text)
	case "unknown":
		return ErrUnknown
	case "denied":
		return database.ErrAccessDenied
	case "ended":
		return context.Canceled
	}
	return errors.New(f.Text)
}

type link struct {
	// handle answers the other side. Several may run at once.
	handle func(ctx context.Context, method string, value json.RawMessage) (any, error)
	// panicked is told where a mistake in handle was. It may be nil.
	panicked func(stack string)

	writing sync.Mutex
	out     io.Writer

	mu      sync.Mutex
	next    int64
	waiting map[int64]chan message
	working map[int64]context.CancelFunc
	ended   bool
	done    chan struct{}
}

func newLink(out io.Writer, handle func(context.Context, string, json.RawMessage) (any, error)) *link {
	return &link{handle: handle, out: out, waiting: map[int64]chan message{}, working: map[int64]context.CancelFunc{}, done: make(chan struct{})}
}

func (l *link) send(m message) error {
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(line) >= mostMessage {
		return errors.New("a message to or from the plugin is too long")
	}
	l.writing.Lock()
	defer l.writing.Unlock()
	if _, err = l.out.Write(append(line, '\n')); err != nil {
		return errEnded
	}
	return nil
}

// tell sends something that has no answer.
func (l *link) tell(method string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return l.send(message{Method: method, Value: raw})
}

func (l *link) ask(ctx context.Context, method string, value, answer any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	reply := make(chan message, 1)
	l.mu.Lock()
	if l.ended {
		l.mu.Unlock()
		return errEnded
	}
	l.next++
	id := l.next
	l.waiting[id] = reply
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.waiting, id)
		l.mu.Unlock()
	}()
	if err = l.send(message{ID: id, Method: method, Value: raw}); err != nil {
		return err
	}
	select {
	case m := <-reply:
		if m.Error != nil {
			return m.Error.err()
		}
		if answer == nil {
			return nil
		}
		return json.Unmarshal(m.Value, answer)
	case <-ctx.Done():
		_ = l.tell("cancel", id)
		return ctx.Err()
	case <-l.done:
		return errEnded
	}
}

// follow reads until the other side ends. ctx ends the work that it asked for.
func (l *link) follow(ctx context.Context, in io.Reader) error {
	ctx, cancel := context.WithCancel(ctx)
	var work sync.WaitGroup
	defer func() {
		cancel()
		l.mu.Lock()
		l.ended = true
		l.mu.Unlock()
		close(l.done)
		work.Wait()
	}()
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 0, 64<<10), mostMessage)
	slots := make(chan struct{}, mostAtOnce)
	for scan.Scan() {
		var m message
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			return errors.New("the plugin program wrote something that is not a message")
		}
		switch {
		case m.Method == "":
			l.mu.Lock()
			reply := l.waiting[m.ID]
			delete(l.waiting, m.ID)
			l.mu.Unlock()
			if reply != nil {
				reply <- m
			}
		case m.Method == "cancel":
			var id int64
			if json.Unmarshal(m.Value, &id) == nil {
				l.mu.Lock()
				stop := l.working[id]
				l.mu.Unlock()
				if stop != nil {
					stop()
				}
			}
		case m.ID == 0: // in order, such as log lines
			_, _ = l.answer(ctx, m)
		default:
			select {
			case slots <- struct{}{}:
			default:
				_ = l.send(message{ID: m.ID, Error: &failure{Text: "too much at once"}})
				continue
			}
			step, stop := context.WithCancel(ctx)
			l.mu.Lock()
			l.working[m.ID] = stop
			l.mu.Unlock()
			work.Go(func() {
				defer func() {
					stop()
					l.mu.Lock()
					delete(l.working, m.ID)
					l.mu.Unlock()
					<-slots
				}()
				reply := message{ID: m.ID}
				value, err := l.answer(step, m)
				if err == nil {
					reply.Value, err = json.Marshal(value)
				}
				if err != nil {
					reply.Value, reply.Error = nil, failed(err)
				}
				if err = l.send(reply); err != nil && !errors.Is(err, errEnded) {
					_ = l.send(message{ID: m.ID, Error: &failure{Text: err.Error()}})
				}
			})
		}
	}
	return scan.Err()
}

func (l *link) answer(ctx context.Context, m message) (value any, err error) {
	defer func() {
		if recover() != nil {
			// What it says may hold player text, so only the place is passed on.
			if l.panicked != nil {
				l.panicked(string(debug.Stack()))
			}
			value, err = nil, errors.New("internal error")
		}
	}()
	return l.handle(ctx, m.Method, m.Value)
}
