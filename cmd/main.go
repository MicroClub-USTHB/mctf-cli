package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

// Main runs the CLI with a context cancelled on SIGINT/SIGTERM and exits
// non-zero on error. It is the body of both entrypoints: the module root
// (used by goreleaser and the Makefile) and ./cmd/mctf (so that
// `go install github.com/MicroClub-USTHB/mctf-cli/cmd/mctf@latest`
// installs a binary named mctf).
func Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}
