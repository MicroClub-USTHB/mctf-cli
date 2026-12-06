package cmd

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestCreateAndPushRelease_PushFailureCleansLocalTag(t *testing.T) {
	dir := t.TempDir()

	cmds := [][]string{
		{"git", "-C", dir, "init", "-b", "main"},
		{"git", "-C", dir, "config", "user.name", "Test User"},
		{"git", "-C", dir, "config", "user.email", "test@example.com"},
		{"git", "-C", dir, "commit", "--allow-empty", "-m", "feat: initial commit"},
		{"git", "-C", dir, "remote", "add", "origin", "https://invalid.example.com/repo.git"},
	}
	for _, c := range cmds {
		cmd := exec.Command(c[0], c[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("setup command %v failed: %v (%s)", c, err, string(out))
		}
	}

	testCmd := &cobra.Command{}
	var outBuf, errBuf bytes.Buffer
	testCmd.SetOut(&outBuf)
	testCmd.SetErr(&errBuf)
	testCmd.SetIn(strings.NewReader("y\n"))

	version := "v1.2.3"
	err := runReleaseIn(testCmd, dir, version, false)
	if err == nil {
		t.Fatalf("expected error pushing to invalid remote, got nil")
	}

	if !strings.Contains(err.Error(), "push tag v1.2.3 to origin") {
		t.Errorf("expected error to mention push tag to origin, got: %v", err)
	}

	tagListCmd := exec.Command("git", "-C", dir, "tag", "--list", version)
	out, err := tagListCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git tag --list failed: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("expected local tag %s to be deleted after failed push, but found: %q", version, string(out))
	}
}
