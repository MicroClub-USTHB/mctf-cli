package cmd

import "testing"

func TestMonitoringCommandRegistered(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"monitoring", "up"})
	if err != nil {
		t.Fatalf("monitoring up not registered: %v", err)
	}
	if cmd.Name() != "up" {
		t.Errorf("resolved command = %q, want up", cmd.Name())
	}
	if _, _, err := rootCmd.Find([]string{"monitoring", "down"}); err != nil {
		t.Fatalf("monitoring down not registered: %v", err)
	}
}
