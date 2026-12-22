package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCurrentWave_AbsentNullAndSet(t *testing.T) {
	for _, tc := range []struct {
		line         string
		wave1, wave2 bool
	}{
		{"", true, true},
		{"  current_wave: null\n", false, false},
		{"  current_wave: 1\n", true, false},
	} {
		dir := t.TempDir()
		body := "version: 1\nevent:\n  name: E\n  slug: e\n" + tc.line
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got1, got2 := cfg.Event.WaveReleased(1), cfg.Event.WaveReleased(2); got1 != tc.wave1 || got2 != tc.wave2 {
			t.Errorf("%q: wave 1 %v, wave 2 %v; want %v, %v", tc.line, got1, got2, tc.wave1, tc.wave2)
		}
	}
}
