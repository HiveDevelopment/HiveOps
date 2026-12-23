//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package ingestion

import (
	"fmt"
	"os"
	"syscall"
)

func openLog(path string) (*os.File, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, "", fmt.Errorf("log source must be a regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		f.Close()
		return nil, "", fmt.Errorf("file identity unavailable")
	}
	return f, fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), nil
}
