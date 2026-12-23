package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultFileIsReadFromTheWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range []string{"HIVEOPS_CONFIG_FILE", "HIVEOPS_LISTEN", "HIVEOPS_DATA_DIR"} {
		t.Setenv(name, "")
	}
	if c, err := Load(); err != nil || c.File != "" || c.Listen != "127.0.0.1:8080" {
		t.Fatal("no file", c.File, c.Listen, err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(DefaultFile, `{"listen":"127.0.0.1:8101","data_dir":"./here"}`)
	write("other.json", `{"listen":"127.0.0.1:8102"}`)
	if c, err := Load(); err != nil || c.File != DefaultFile || c.Listen != "127.0.0.1:8101" || filepath.Base(c.DataDir) != "here" || !c.Shadow {
		t.Fatal("default file", c.File, c.Listen, err)
	}
	if c, err := LoadFile("other.json"); err != nil || c.Listen != "127.0.0.1:8102" {
		t.Fatal("a named file must win", c.Listen, err)
	}
	t.Setenv("HIVEOPS_CONFIG_FILE", "other.json")
	if c, err := Load(); err != nil || c.Listen != "127.0.0.1:8102" {
		t.Fatal("HIVEOPS_CONFIG_FILE must win", c.Listen, err)
	}
	t.Setenv("HIVEOPS_CONFIG_FILE", "")
	write(DefaultFile, `{broken`)
	if _, err := Load(); err == nil {
		t.Fatal("a broken file was ignored")
	}
}
