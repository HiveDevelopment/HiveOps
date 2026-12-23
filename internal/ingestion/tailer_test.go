package ingestion

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTailerAppendPartialRotationAndRestart(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "games.log")
	write := func(p, text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	appendText := func(text string) {
		t.Helper()
		f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.WriteString(text)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	write(path, "0:01 J;first;0;First\n0:02 J;second;1;Sec")
	tailer, err := NewTailer(s, "server", path)
	if err != nil {
		t.Fatal(err)
	}
	defer tailer.Close()
	poll := func() {
		t.Helper()
		if _, err := tailer.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	events, _ := s.Events(ctx, "server")
	if len(events) != 1 {
		t.Fatalf("partial line consumed: %d", len(events))
	}
	appendText("ond\n")
	poll()
	tailer.Close()
	tailer, err = NewTailer(s, "server", path)
	if err != nil {
		t.Fatal(err)
	}
	defer tailer.Close()
	poll()
	events, _ = s.Events(ctx, "server")
	if len(events) != 2 {
		t.Fatalf("restart duplicated records: %d", len(events))
	}
	appendText("unfinished old fragment")
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal("rename while file is being followed", err)
	}
	write(path, "0:03 J;third;2;Third\n")
	// The old generation drains before the replacement is adopted.
	poll()
	poll()
	poll()
	activity, err := s.Activity(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := make(map[string]int)
	for _, v := range activity {
		kinds[v.Kind]++
	}
	if kinds["PlayerConnected"] != 3 || kinds["PartialRecord"] != 1 || kinds["LogStreamReset"] != 1 {
		t.Fatalf("rotation lost or duplicated records: %v", kinds)
	}
	for _, v := range activity {
		if v.Kind == "PartialRecord" {
			var record Record
			if err := json.Unmarshal([]byte(v.Payload), &record); err != nil || string(record.Raw) != "unfinished old fragment" {
				t.Fatalf("fragment was not preserved: %+v %v", record, err)
			}
		}
	}
	tailer.Close()
	tailer, err = NewTailer(s, "server", path)
	if err != nil {
		t.Fatal(err)
	}
	defer tailer.Close()
	poll()
	activity, err = s.Activity(ctx, 0)
	if err != nil || len(activity) != 5 {
		t.Fatalf("restart after rotation: %d %v", len(activity), err)
	}
}

func TestTailerRestartRecoversUnreadRotatedFile(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "games.log")
	if err := os.WriteFile(path, []byte("0:01 J;one;0;One\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tailer, _ := NewTailer(s, "server", path)
	if _, err := tailer.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	tailer.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("0:02 J;two;1;Two\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("0:03 J;three;2;Three\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tailer, _ = NewTailer(s, "server", path)
	defer tailer.Close()
	for range 4 {
		if _, err := tailer.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.Activity(ctx, 0)
	if err != nil || len(events) != 4 {
		t.Fatalf("unread rotated bytes were lost: %d %v", len(events), err)
	}
}

func TestTailerTruncationAndMissingRotation(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "games.log")
	if err := os.WriteFile(path, []byte("0:01 J;first;0;First\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tailer, _ := NewTailer(s, "server", path)
	if _, err := tailer.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	// Rewrite at the same inode; even regrowth beyond the old offset is detected
	// when the committed anchor differs.
	if err := os.WriteFile(path, []byte("0:02 J;different;0;Replacement With Longer Name\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := tailer.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := tailer.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := s.Activity(ctx, 0)
	if err != nil || len(events) != 3 {
		t.Fatalf("rewrite generation failed: %d %v", len(events), err)
	}
	tailer.Close()
	if err := os.Rename(path, filepath.Join(t.TempDir(), "unavailable-old.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("0:03 J;new;0;New\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tailer, _ = NewTailer(s, "server", path)
	defer tailer.Close()
	if _, err := tailer.Poll(ctx); err == nil {
		t.Fatal("missing previous source was silently skipped")
	}
}
