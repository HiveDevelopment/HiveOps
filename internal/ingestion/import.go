package ingestion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

const MaxLineBytes = 16 * 1024
const BatchSize = 128

type Report struct {
	Imported    int64  `json:"imported"`
	Unparsed    int64  `json:"unparsed"`
	Position    int64  `json:"position"`
	PartialLine bool   `json:"partial_line"`
	SourceID    string `json:"source_id"`
	lines       []Line
}

func Import(ctx context.Context, s *database.Store, serverID, path string) (Report, error) {
	return ImportWithPause(ctx, s, serverID, path, 0)
}

// ImportWithPause processes immutable snapshots using the same bounded reader as
// live ingestion. A pause between commits gives live work database time.
func ImportWithPause(ctx context.Context, s *database.Store, serverID, path string, pause time.Duration) (Report, error) {
	var report Report
	absolute, err := filepath.Abs(path)
	if err != nil {
		return report, err
	}
	sourceID := digest([]byte(serverID + "\x00" + absolute))
	report.SourceID = sourceID
	f, err := os.Open(absolute)
	if err != nil {
		return report, errors.New("cannot open log snapshot")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return report, errors.New("log source must be a regular file")
	}
	cp, err := s.Source(ctx, sourceID, serverID)
	if err != nil {
		return report, errors.New("cannot register ingestion source; verify the server ID")
	}
	report.Position = cp.Position
	for {
		next, batch, ended, err := readBatch(ctx, s, f, cp, false, false)
		if errors.Is(err, errSourceChanged) {
			return report, errors.New("snapshot changed or was truncated; use a separate immutable snapshot path")
		}
		if err != nil {
			return report, err
		}
		cp = next
		report.Imported += batch.Imported
		report.Unparsed += batch.Unparsed
		report.Position = batch.Position
		report.PartialLine = batch.PartialLine
		if ended {
			return report, nil
		}
		if pause > 0 {
			timer := time.NewTimer(pause)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return report, ctx.Err()
			}
		}
	}
}
func anchorAt(f io.ReaderAt, position int64) (string, error) {
	size := min(position, 256)
	buffer := make([]byte, size)
	if _, err := f.ReadAt(buffer, position-size); err != nil {
		return "", err
	}
	return digest(buffer), nil
}
func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
