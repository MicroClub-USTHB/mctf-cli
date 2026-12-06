package cmd

import "testing"

func TestParsePortRange(t *testing.T) {
	good := map[string][2]int{
		"30000-32999": {30000, 32999},
		"31337-31337": {31337, 31337}, // a single port is a valid range
		"1-65535":     {1, 65535},
	}
	for in, want := range good {
		lo, hi, err := parsePortRange(in)
		if err != nil || lo != want[0] || hi != want[1] {
			t.Errorf("parsePortRange(%q) = %d, %d, %v; want %d, %d", in, lo, hi, err, want[0], want[1])
		}
	}
	for _, in := range []string{"32999-30000", "0-10", "1-70000", "30000", "a-b"} {
		if _, _, err := parsePortRange(in); err == nil {
			t.Errorf("parsePortRange(%q): expected an error", in)
		}
	}
}
