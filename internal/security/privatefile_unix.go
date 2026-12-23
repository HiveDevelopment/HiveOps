//go:build !windows

package security

import (
	"errors"
	"os"
)

func createPrivateFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}

func CreatePrivateDirectory(path string) error { return os.Mkdir(path, 0700) }
func checkPrivateFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("credential key must be a regular file")
	}
	if info.Mode().Perm()&0077 != 0 {
		return errors.New("credential key file must not be accessible to group or other users")
	}
	return nil
}
