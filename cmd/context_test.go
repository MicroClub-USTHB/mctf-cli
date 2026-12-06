package cmd

import (
	"context"
	"errors"
	"testing"

	"github.com/spf13/cobra"
)

func TestExecuteContext_PropagatesContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var receivedCtx context.Context
	testCmd := &cobra.Command{
		Use: "testcontext",
		RunE: func(c *cobra.Command, args []string) error {
			receivedCtx = c.Context()
			return c.Context().Err()
		},
	}
	rootCmd.AddCommand(testCmd)
	defer func() {
		rootCmd.RemoveCommand(testCmd)
		rootCmd.SetArgs(nil)
	}()

	rootCmd.SetArgs([]string{"testcontext"})
	err := ExecuteContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled error, got: %v", err)
	}
	if receivedCtx == nil || !errors.Is(receivedCtx.Err(), context.Canceled) {
		t.Fatalf("expected command context to be canceled, got: %v", receivedCtx)
	}
}
