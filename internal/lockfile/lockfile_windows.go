//go:build windows

package lockfile

import (
	"fmt"
	"os"
)

// acquire relies on exclusive creation: the standard library exposes no
// flock on Windows. A crash can therefore leave the file behind, and the
// error names its owner so an operator can tell whether to delete it.
func acquire(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return nil, &HeldError{Path: path, Owner: readOwner(path)}
		}
		return nil, fmt.Errorf("create lock file: %w", err)
	}
	_, _ = f.WriteString(owner() + "\n")
	_ = f.Close()
	return func() { _ = os.Remove(path) }, nil
}
