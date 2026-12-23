package security

import (
	"errors"
	"io"
	"os"
	"strings"
)

// ReadDatabaseDSNFile reads a bounded single-line secret without including its
// content or path in errors. Unix private-file permissions are enforced; Windows
// manually supplied ACLs remain the operator's responsibility, as with keys.
func ReadDatabaseDSNFile(path string) (string, error) {
	infoBefore, statErr := os.Stat(path)
	if statErr != nil || !infoBefore.Mode().IsRegular() {
		return "", errors.New("database DSN file must be a readable regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open database DSN file")
	}
	defer f.Close()
	if err := checkPrivateFile(f); err != nil {
		return "", errors.New("database DSN file must be regular and private to the application account")
	}
	body, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(body) > 8192 {
		return "", errors.New("database DSN file exceeds 8 KiB or cannot be read")
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
	if value == "" || strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("database DSN file must contain one nonempty line")
	}
	return value, nil
}
