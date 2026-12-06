//go:build !windows

package instancer

import (
	"fmt"
	"os"
	"syscall"
)

// lockFile takes an exclusive advisory lock on "<store>.lock" so that
// separate processes (the daemon and CLI invocations) serialize their
// read-modify-write cycles on the store file.
func (s *Store) lockFile() (*os.File, error) {
	lockPath := s.path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", lockPath, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("acquire flock %s: %w", lockPath, err)
	}
	return f, nil
}

func (s *Store) unlockFile(f *os.File) {
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}
