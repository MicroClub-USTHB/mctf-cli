package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

// Main runs the CLI with a context canceled on SIGINT/SIGTERM and exits
// non-zero on error. It is the body of both entrypoints: the module root
// (used by goreleaser and the Makefile) and ./cmd/mctf (so that
// `go install github.com/MicroClub-USTHB/mctf-cli/cmd/mctf@latest`
// installs a binary named mctf).
func Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	promptIn = interruptibleReader{ctx: ctx, r: os.Stdin}

	// Once the first signal has started a clean shutdown, restore the
	// default behavior so that a second Ctrl-C kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()

	if err := ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

// interruptibleReader makes a blocked prompt react to Ctrl-C. Reading
// stdin does not honor the context, so without it the signal is caught
// and the prompt keeps waiting.
type interruptibleReader struct {
	ctx context.Context
	r   io.Reader
}

func (i interruptibleReader) Read(p []byte) (int, error) {
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	buf := make([]byte, len(p))
	go func() {
		n, err := i.r.Read(buf)
		done <- result{n, err}
	}()
	select {
	case res := <-done:
		return copy(p, buf[:res.n]), res.err
	case <-i.ctx.Done():
		// A prompt treats a read error as "keep the default", which would
		// carry on with the command. Nothing has started yet, so exit.
		fmt.Fprintln(os.Stderr, "\ninterrupted")
		os.Exit(130)
		return 0, i.ctx.Err()
	}
}
