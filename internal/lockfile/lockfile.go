// Package lockfile provides a non-blocking, whole-process exclusive lock
// backed by a file.
package lockfile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HeldError reports that another process holds the lock.
type HeldError struct {
	Path  string
	Owner string // what the holder wrote, e.g. "pid 42 on ops1 since ..."
}

func (e *HeldError) Error() string {
	if e.Owner == "" {
		return e.Path + " is held by another process"
	}
	return fmt.Sprintf("%s is held by %s", e.Path, e.Owner)
}

// Acquire takes the lock at path, creating the file and its directory if
// needed, and returns the function that releases it. It returns a
// *HeldError at once when another process holds the lock.
func Acquire(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	return acquire(path)
}

func owner() string {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown host"
	}
	return fmt.Sprintf("pid %d on %s since %s", os.Getpid(), host, time.Now().UTC().Format(time.RFC3339))
}

func readOwner(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
