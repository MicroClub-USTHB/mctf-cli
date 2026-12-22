package instancer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

func TestExport(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "docker-compose.yml"), []byte("services:\n  app:\n    build: .\n  db:\n    image: redis\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &challenge.Challenge{ChallengeDir: src, Manifest: challenge.Manifest{
		Deploy: &challenge.DeployBlock{Resources: &challenge.Resources{Memory: "64M"}}}}
	if err := Export(dst, "web-x", []byte("id = \"web-x\"\n"), c); err != nil {
		t.Fatal(err)
	}
	// A second export drops files the event no longer has.
	stale := filepath.Join(dst, "web-x", "challenge", "stale")
	if err := os.WriteFile(stale, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Export(dst, "web-x", []byte("id = \"web-x\"\n"), c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale file kept")
	}
	compose, err := os.ReadFile(filepath.Join(dst, "web-x", "challenge", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(compose), "mem_limit: 64M") != 1 {
		t.Errorf("limit must be on the built service only:\n%s", compose)
	}
	if fi, err := os.Stat(filepath.Join(dst, "web-x", "challenge", "run.sh")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("run.sh lost its mode: %v %v", fi, err)
	}
}
