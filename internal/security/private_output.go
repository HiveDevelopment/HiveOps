package security

import "os"

// CreatePrivateFile reserves a new output; existing paths are never replaced.
func CreatePrivateFile(path string) (*os.File, error) { return createPrivateFile(path) }
