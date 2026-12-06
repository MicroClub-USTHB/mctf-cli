package cmd

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

// Populated at build time via -ldflags.
var (
	version = "0.0.0-dev"
	commit  = "unknown"
	date    = "unknown"
)

func init() {
	version, commit, date = resolveVersion(version, commit, date, debug.ReadBuildInfo)
}

// resolveVersion fills in what -ldflags did not set from the Go build
// info, so binaries from `go install ...@vX.Y.Z` report their module
// version and VCS revision instead of 0.0.0-dev.
func resolveVersion(v, c, d string, read func() (*debug.BuildInfo, bool)) (string, string, string) {
	bi, ok := read()
	if !ok {
		return v, c, d
	}
	if v == "0.0.0-dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		v = strings.TrimPrefix(bi.Main.Version, "v")
	}
	for _, s := range bi.Settings {
		switch {
		case s.Key == "vcs.revision" && c == "unknown" && len(s.Value) >= 7:
			c = s.Value[:7]
		case s.Key == "vcs.time" && d == "unknown":
			d = s.Value
		}
	}
	return v, c, d
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the MCTF CLI version",
	RunE: func(cmd *cobra.Command, args []string) error {
		if flagJSON {
			fmt.Printf(`{"version":%q,"commit":%q,"date":%q}`+"\n", version, commit, date)
			return nil
		}
		fmt.Printf("mctf %s (commit %s, built %s)\n", version, commit, date)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(versionCmd)
}
