package security

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDatabaseDSNFileBoundsPrivacyAndExactValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dsn.txt")
	for _, body := range []string{"user:secret@host/database", "user:secret@host/database\n", "user:secret@host/database\r\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		value, err := ReadDatabaseDSNFile(path)
		if err != nil || value != "user:secret@host/database" {
			t.Fatal("DSN changed", err)
		}
	}
	for _, body := range []string{"", "secret\nsecond-line", "secret\x00value", strings.Repeat("secret", 1400)} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := ReadDatabaseDSNFile(path)
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), path) {
			t.Fatal("invalid DSN accepted or reflected")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte("valid-provider-dsn"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadDatabaseDSNFile(path); err == nil {
			t.Fatal("public DSN permissions accepted")
		}
	}
	if _, err := ReadDatabaseDSNFile(filepath.Dir(path)); err == nil {
		t.Fatal("directory DSN accepted")
	}
}
