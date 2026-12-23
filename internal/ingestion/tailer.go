package ingestion

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

// Tailer owns one read-only handle and one ordered persistent stream. Poll must
// have a single caller. The supervisor supplies cancellation and bounded cadence.
type Tailer struct {
	store                    *database.Store
	serverID, path, streamID string
	file                     logFile
	remote                   *remoteLog
	restrictedRecovery       bool
	stream                   database.Stream
	checkpoint               database.Checkpoint
	drainSize                int64
	drainStable              int
	listener                 Listener
	live                     bool
	stats                    bool
	tailAt                   time.Time
}

type logFile interface {
	io.ReaderAt
	Stat() (os.FileInfo, error)
	Close() error
}

func (t *Tailer) openCurrent() (logFile, string, error) {
	if t.remote != nil {
		return t.remote.open("")
	}
	f, id, err := openLog(t.path)
	if err != nil {
		return nil, "", err
	}
	return f, id, nil
}

func NewTailer(s *database.Store, serverID, path string) (*Tailer, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	identityPath := absolute
	if runtime.GOOS == "windows" {
		identityPath = strings.ToLower(identityPath)
	}
	return &Tailer{store: s, serverID: serverID, path: absolute, streamID: digest([]byte("live\x00" + serverID + "\x00" + identityPath)), drainSize: -1}, nil
}

// followStats makes this the reader of a server's statistics file. Its position
// is kept apart from the game log's, and nothing in it acts on the live server.
func (t *Tailer) followStats() {
	t.stats = true
	t.streamID = digest([]byte("stats\x00" + t.streamID))
}
func (t *Tailer) Close() error {
	if t.remote != nil {
		t.remote.client.CloseIdleConnections()
	}
	if t.file != nil {
		err := t.file.Close()
		t.file = nil
		return err
	}
	return nil
}
func (t *Tailer) initialize(ctx context.Context) error {
	current, currentID, err := t.openCurrent()
	if err != nil {
		return errors.New("log file unavailable")
	}
	t.stream, err = t.store.Stream(ctx, t.streamID, t.stats)
	if errors.Is(err, sql.ErrNoRows) {
		if err := t.advance(ctx, currentID, "initial"); err != nil {
			current.Close()
			return err
		}
	} else if err != nil {
		current.Close()
		return err
	} else if currentID != t.stream.FileIdentity {
		current.Close()
		current, err = t.recoverPrevious(ctx)
		if err != nil {
			return err
		}
	}
	cp, err := t.store.Source(ctx, t.stream.SourceID, t.serverID)
	if err != nil {
		current.Close()
		return err
	}
	t.checkpoint = cp
	t.file = current
	return nil
}
func (t *Tailer) advance(ctx context.Context, fileID, reason string) error {
	next := database.Stream{ID: t.streamID, ServerID: t.serverID, FileIdentity: fileID, Generation: t.stream.Generation + 1, Stats: t.stats}
	next.SourceID = digest([]byte(fmt.Sprintf("%s:%d", t.streamID, next.Generation)))
	var boundary *database.Event
	if t.stream.Generation > 0 {
		kind := "LogStreamReset"
		if t.stats {
			kind = "StatsStreamReset"
		}
		payload, _ := json.Marshal(map[string]any{"reason": reason, "previous_source_id": t.stream.SourceID, "previous_position": t.checkpoint.Position, "generation": next.Generation})
		boundary = &database.Event{ID: digest([]byte(next.SourceID + ":boundary")), ServerID: t.serverID, SourceID: next.SourceID, Position: -1, Kind: kind, Payload: string(payload), IngestedAt: time.Now().UnixMilli()}
	}
	if err := t.store.AdvanceStream(ctx, t.stream, next, boundary); err != nil {
		return err
	}
	t.stream = next
	t.checkpoint = database.Checkpoint{SourceID: next.SourceID, ServerID: t.serverID}
	return nil
}

// Recovery scans metadata for at most 1024 siblings, retaining a bounded set of
// directory entries. Missing rotated data pauses ingestion rather than skipping it.
func (t *Tailer) recoverPrevious(ctx context.Context) (logFile, error) {
	if t.remote != nil {
		f, _, err := t.remote.open(t.stream.FileIdentity)
		return f, err
	}
	dir, err := os.Open(filepath.Dir(t.path))
	if err != nil {
		return nil, errors.New("previous log file unavailable after rotation")
	}
	defer dir.Close()
	for scanned := 0; scanned < 1024; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			scanned++
			if t.restrictedRecovery && entry.Name() != filepath.Base(t.path) && !strings.HasPrefix(entry.Name(), filepath.Base(t.path)+".") {
				continue
			}
			if !entry.Type().IsRegular() {
				continue
			}
			f, id, e := openLog(filepath.Join(filepath.Dir(t.path), entry.Name()))
			if e != nil {
				continue
			}
			if id == t.stream.FileIdentity {
				return f, nil
			}
			f.Close()
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("cannot inspect previous log file")
		}
	}
	return nil, errors.New("previous log file missing; retain rotated files for recovery")
}

func (t *Tailer) Poll(ctx context.Context) (Report, error) {
	report, err := t.poll(ctx)
	if err != nil {
		t.unfollow()
	}
	return report, err
}

func (t *Tailer) poll(ctx context.Context) (Report, error) {
	if t.remote != nil {
		t.remote.ctx = ctx
	}
	if t.file == nil {
		if err := t.initialize(ctx); err != nil {
			return Report{}, err
		}
	}
	candidate, candidateID, candidateErr := t.openCurrent()
	if candidate != nil {
		defer func() {
			if candidate != nil {
				candidate.Close()
			}
		}()
	}
	next, report, atEnd, err := readBatch(ctx, t.store, t.file, t.checkpoint, false, t.stats)
	if errors.Is(err, errSourceChanged) {
		if err := t.advance(ctx, t.stream.FileIdentity, "truncation-or-rewrite"); err != nil {
			return report, err
		}
		t.unfollow()
		report.SourceID = t.stream.SourceID
		report.Position = 0
		t.drainStable = 0
		return report, nil
	}
	if err != nil {
		return report, err
	}
	t.checkpoint = next
	t.follow(report, atEnd)
	if candidateErr != nil || candidateID == t.stream.FileIdentity {
		t.drainStable = 0
		return report, nil
	}
	if !atEnd {
		t.drainStable = 0
		return report, nil
	}
	info, err := t.file.Stat()
	if err != nil {
		return report, err
	}
	if info.Size() != t.drainSize {
		t.drainSize = info.Size()
		t.drainStable = 0
	}
	t.drainStable++
	if t.drainStable < 2 {
		return report, nil
	}
	// Preserve a rotated trailing fragment separately; never concatenate files.
	final, extra, ended, err := readBatch(ctx, t.store, t.file, t.checkpoint, true, t.stats)
	if err != nil {
		return report, err
	}
	t.checkpoint = final
	report.Imported += extra.Imported
	report.Unparsed += extra.Unparsed
	report.Position = final.Position
	if !ended {
		t.drainStable = 0
		return report, nil
	}
	if err := t.advance(ctx, candidateID, "rotation"); err != nil {
		return report, err
	}
	t.unfollow()
	t.file.Close()
	t.file = candidate
	candidate = nil
	t.drainStable = 0
	t.drainSize = -1
	report.SourceID = t.stream.SourceID
	report.Position = 0
	return report, nil
}
