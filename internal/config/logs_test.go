package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogSourceConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs.json")
	if err := os.WriteFile(path, []byte(`{"sources":[{"server_id":"server","path":"games.log"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	sources, err := loadLogSources(path)
	if err != nil || len(sources) != 1 || sources[0].Path != filepath.Join(filepath.Dir(path), "games.log") {
		t.Fatalf("sources %+v %v", sources, err)
	}
	for _, text := range []string{`{"sources":[{"server_id":"server","path":"a"},{"server_id":"server","path":"b"}]}`, `{"sources":[{"server_id":"server","path":"a","unknown":true}]}`, `{"sources":[]} {}`} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadLogSources(path); err == nil {
			t.Fatalf("invalid config accepted: %s", text)
		}
	}
}

func TestStatisticsFileNeedsTheGameLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs.json")
	for text, valid := range map[string]bool{
		`{"sources":[{"server_id":"a","path":"a.log"},{"server_id":"a","path":"a.stats","stats":true}]}`:                                     true,
		`{"sources":[{"server_id":"a","path":"a.stats","stats":true}]}`:                                                                      false,
		`{"sources":[{"server_id":"a","path":"a.log"},{"server_id":"a","path":"a.log","stats":true}]}`:                                       false,
		`{"sources":[{"server_id":"a","path":"a.log"},{"server_id":"a","path":"b","stats":true},{"server_id":"a","path":"c","stats":true}]}`: false,
		`{"sources":[{"server_id":"a","path":"a.log"},{"server_id":"b","path":"b","stats":true}]}`:                                           false,
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadLogSources(path); (err == nil) != valid {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestRemoteLogConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sources.json")
	for _, raw := range []string{
		`{"sources":[{"server_id":"server","url":"http://example.com/v1/logs/server","token_file":"token"}]}`,
		`{"sources":[{"server_id":"server","url":"https://user:secret@example.com/log","token_file":"token"}]}`,
		`{"sources":[{"server_id":"server","url":"https://example.com/log?token=secret","token_file":"token"}]}`,
		`{"sources":[{"server_id":"server","path":"file","url":"https://example.com/log","token_file":"token"}]}`,
		`{"sources":[{"server_id":"server","url":"https://example.com/log"}]}`,
	} {
		os.WriteFile(path, []byte(raw), 0600)
		if _, err := loadLogSources(path); err == nil {
			t.Fatal("invalid remote configuration accepted")
		}
	}
	os.WriteFile(path, []byte(`{"sources":[{"server_id":"server","url":"https://logs.example.com/v1/logs/server","token_file":"token"}]}`), 0600)
	sources, err := loadLogSources(path)
	if err != nil || len(sources) != 1 || sources[0].TokenFile != filepath.Join(filepath.Dir(path), "token") {
		t.Fatal("remote config", err)
	}
}
