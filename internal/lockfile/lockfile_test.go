package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAcquire_SecondHolderIsRejectedUntilRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".mctf", "deploy.lock")
	release, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Acquire(path)
	var held *HeldError
	if !errors.As(err, &held) || !strings.Contains(held.Owner, "pid ") {
		t.Fatalf("want HeldError naming the owner, got %v", err)
	}
	release()
	release, err = Acquire(path)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	release()
}

// A crashed deploy (or an older mctf) leaves the file behind without a
// holder. It must not block the next deploy.
func TestAcquire_LeftoverFileIsNotALock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exclusive creation on windows")
	}
	path := filepath.Join(t.TempDir(), "deploy.lock")
	if err := os.WriteFile(path, []byte("locked"), 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := Acquire(path)
	if err != nil {
		t.Fatalf("leftover lock file blocked: %v", err)
	}
	release()
}
