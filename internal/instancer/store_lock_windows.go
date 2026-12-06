//go:build windows

package instancer

import "os"

// lockFile is a no-op on Windows: the standard library has no flock
// equivalent and the instancer daemon targets Linux hosts. Writers in
// the same process are still serialized by Store.mu, and the atomic
// temp-file + rename in persistLocked keeps the file from being torn.
func (s *Store) lockFile() (*os.File, error) { return nil, nil }

func (s *Store) unlockFile(*os.File) {}
