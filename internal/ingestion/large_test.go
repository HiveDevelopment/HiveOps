package ingestion

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLargeSnapshot(t *testing.T) {
	if os.Getenv("HIVEOPS_LARGE_LOG_TEST") != "1" {
		t.Skip("set HIVEOPS_LARGE_LOG_TEST=1 for a 256 MiB streaming import")
	}
	s := testStore(t)
	path := filepath.Join(t.TempDir(), "256mb.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	line := []byte(strings.Repeat("x", 8191) + "\n")
	const lines = 32768
	for range lines {
		if _, err := f.Write(line); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := Import(context.Background(), s, "server", path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Imported != lines || report.Unparsed != lines || report.Position != 256*1024*1024 {
		t.Fatalf("large import %+v", report)
	}
	report, err = Import(context.Background(), s, "server", path)
	if err != nil || report.Imported != 0 {
		t.Fatalf("large import restart %+v %v", report, err)
	}
}
