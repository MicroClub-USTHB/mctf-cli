package cmd

import (
	"runtime/debug"
	"testing"
)

func TestResolveVersion(t *testing.T) {
	info := func(v string, settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: v}, Settings: settings}, true
		}
	}
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "0123456789abcdef"}
	at := debug.BuildSetting{Key: "vcs.time", Value: "2026-12-06T00:00:00Z"}

	cases := []struct {
		name         string
		v, c, d      string
		read         func() (*debug.BuildInfo, bool)
		wantV, wantC string
		wantD        string
	}{
		{"go install @version", "0.0.0-dev", "unknown", "unknown", info("v0.1.0"), "0.1.0", "unknown", "unknown"},
		{"local build with vcs", "0.0.0-dev", "unknown", "unknown", info("(devel)", rev, at), "0.0.0-dev", "0123456", "2026-12-06T00:00:00Z"},
		{"ldflags win", "0.1.0", "abc1234", "2026-01-01", info("v9.9.9", rev, at), "0.1.0", "abc1234", "2026-01-01"},
		{"no build info", "0.0.0-dev", "unknown", "unknown", func() (*debug.BuildInfo, bool) { return nil, false }, "0.0.0-dev", "unknown", "unknown"},
	}
	for _, tc := range cases {
		v, c, d := resolveVersion(tc.v, tc.c, tc.d, tc.read)
		if v != tc.wantV || c != tc.wantC || d != tc.wantD {
			t.Errorf("%s: got (%s, %s, %s), want (%s, %s, %s)", tc.name, v, c, d, tc.wantV, tc.wantC, tc.wantD)
		}
	}
}
