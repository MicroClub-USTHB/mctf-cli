package kubernetes

import (
	"context"
	"reflect"
	"testing"
)

func TestKubectlArgs(t *testing.T) {
	t.Run("without kubeconfig", func(t *testing.T) {
		got := kubectlArgs("", "get", "namespace", "mctf")
		want := []string{"get", "namespace", "mctf"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("kubectlArgs() = %v, want %v", got, want)
		}
	})

	t.Run("with kubeconfig", func(t *testing.T) {
		got := kubectlArgs("/path/to/kubeconfig", "get", "namespace", "mctf")
		want := []string{"--kubeconfig", "/path/to/kubeconfig", "get", "namespace", "mctf"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("kubectlArgs() = %v, want %v", got, want)
		}
	})
}

func TestEnsureNamespace_CommandArgs(t *testing.T) {
	// Verify that constructing a command with kubectlArgs preserves argv[0] = "kubectl"
	args := kubectlArgs("/path/to/kubeconfig", "get", "namespace", "mctf")
	cmd := checkNamespaceCommand(context.Background(), "/path/to/kubeconfig", "mctf")
	if cmd.Args[0] != "kubectl" {
		t.Errorf("expected argv[0] to be 'kubectl', got %q", cmd.Args[0])
	}
	wantArgs := append([]string{"kubectl"}, args...)
	if !reflect.DeepEqual(cmd.Args, wantArgs) {
		t.Errorf("cmd.Args = %v, want %v", cmd.Args, wantArgs)
	}
}
