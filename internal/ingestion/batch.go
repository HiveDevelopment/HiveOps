package ingestion

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

var errSourceChanged = errors.New("log bytes changed at the committed checkpoint")

// readBatch reads a fixed-size view of the file and at most 128 records. EOF
// never consumes a partial record unless retiring a rotated file explicitly.
func readBatch(ctx context.Context, s *database.Store, f logFile, cp database.Checkpoint, flushPartial, stats bool) (database.Checkpoint, Report, bool, error) {
	report := Report{Position: cp.Position, SourceID: cp.SourceID}
	next := cp
	info, err := f.Stat()
	if err != nil {
		return cp, report, false, err
	}
	if info.Size() < cp.Position {
		return cp, report, false, errSourceChanged
	}
	if cp.Position > 0 {
		anchor, err := anchorAt(f, cp.Position)
		if err != nil {
			return cp, report, false, err
		}
		if anchor != cp.Anchor {
			return cp, report, false, errSourceChanged
		}
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(f, cp.Position, info.Size()-cp.Position), MaxLineBytes+1)
	tail := make([]byte, min(cp.Position, 256), 256)
	if len(tail) > 0 {
		if _, err := f.ReadAt(tail, cp.Position-int64(len(tail))); err != nil {
			return cp, report, false, err
		}
	}
	events := make([]database.Event, 0, BatchSize)
	lines := []Line{}
	atEnd := false
	for len(events) < BatchSize {
		if err := ctx.Err(); err != nil {
			return cp, report, false, err
		}
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) || len(line) > MaxLineBytes {
			return cp, report, false, fmt.Errorf("log record exceeds %d bytes; pending batch retained", MaxLineBytes)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return cp, report, false, err
		}
		partial := errors.Is(err, io.EOF) && len(line) > 0
		if errors.Is(err, io.EOF) {
			atEnd = true
			report.PartialLine = partial
			if !partial || !flushPartial {
				break
			}
		}
		raw := line
		if !partial {
			raw = line[:len(line)-1]
		}
		record := Parse(raw)
		if stats && record.Kind != "ScriptReport" {
			record.Kind, record.Fields = "Unparsed", nil
		}
		if partial {
			record.Kind = "PartialRecord"
			record.Fields = nil
			record.GameSeconds = nil
		}
		if record.Kind == "Unparsed" || record.Kind == "PartialRecord" {
			report.Unparsed++
		}
		event := database.Event{ID: digest([]byte(fmt.Sprintf("%s:%d", cp.SourceID, next.Position))), ServerID: cp.ServerID, SourceID: cp.SourceID, Position: next.Position, Kind: record.Kind, Payload: record.JSON(), IngestedAt: time.Now().UnixMilli()}
		events = append(events, event)
		if live, ok := liveLine(raw, record); ok {
			live.EventID, live.ServerID, live.ObservedAt = event.ID, event.ServerID, event.IngestedAt
			lines = append(lines, live)
		}
		if len(line) >= 256 {
			tail = append(tail[:0], line[len(line)-256:]...)
		} else {
			if len(tail)+len(line) > 256 {
				drop := len(tail) + len(line) - 256
				copy(tail, tail[drop:])
				tail = tail[:len(tail)-drop]
			}
			tail = append(tail, line...)
		}
		next.Position += int64(len(line))
		if partial {
			break
		}
	}
	if len(events) == 0 {
		return cp, report, atEnd, nil
	}
	// A truncate/rewrite during reading must not publish a checkpoint for stale bytes.
	if cp.Position > 0 {
		anchor, err := anchorAt(f, cp.Position)
		if err != nil && !errors.Is(err, io.EOF) {
			return cp, report, false, err
		}
		if err != nil || anchor != cp.Anchor {
			return cp, report, false, errSourceChanged
		}
	}
	next.Anchor, err = anchorAt(f, next.Position)
	if err != nil && !errors.Is(err, io.EOF) {
		return cp, report, false, err
	}
	if err != nil || next.Anchor != digest(tail) {
		return cp, report, false, errSourceChanged
	}
	if err := s.AppendEvents(ctx, cp, next, events); err != nil {
		return cp, report, false, err
	}
	report.Position = next.Position
	report.Imported = int64(len(events))
	report.lines = lines
	return next, report, atEnd, nil
}
