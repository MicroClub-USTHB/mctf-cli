//go:build !windows

package lockfile

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// acquire uses flock: the kernel drops the lock when the process dies,
// however it dies, so a crash never leaves a stale lock. The file itself
// stays on disk; removing it would let a second process lock a new file
// while a third still waits on the old one.
func acquire(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, &HeldError{Path: path, Owner: readOwner(path)}
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	// The owner line is only informative, so a write error is harmless.
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(owner()+"\n"), 0)
	}
	return func() {
		_ = f.Truncate(0)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
