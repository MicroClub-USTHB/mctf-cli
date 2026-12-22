package cmd

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/deploy"
	"github.com/MicroClub-USTHB/mctf-cli/internal/kubernetes"
	"github.com/MicroClub-USTHB/mctf-cli/internal/status"
	"github.com/MicroClub-USTHB/mctf-cli/internal/validate"
)

var flagStatusTimeout time.Duration

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show runtime state for every challenge in the event",
	Long: "Walks the event repo and reports the runtime state of each\n" +
		"challenge, where deploy.mode runs them: the local docker, the\n" +
		"ssh host or the kubernetes cluster.\n\n" +
		"Static challenges report state=\"static\" (no runtime). Instanced\n" +
		"challenges report state=\"instanced\" — they're spawned per team\n" +
		"by the instancer at game time. Service-archetype challenges\n" +
		"report the actual compose-project state (running, exited, etc.).\n\n" +
		"With --json, emits machine-readable output suitable for dashboards.",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(flagDir)
		if err != nil {
			return err
		}
		challs, err := discoverLenient(flagDir, cfg)
		if err != nil {
			return err
		}

		ctx, cancel := context.WithTimeout(cmd.Context(), flagStatusTimeout)
		defer cancel()

		inspector, err := statusInspector(ctx, cfg)
		if err != nil {
			return err
		}
		rows, err := status.Run(ctx, cfg, challs, inspector)
		if err != nil {
			return err
		}

		if flagJSON {
			body, err := status.JSON(rows)
			if err != nil {
				return err
			}
			fmt.Println(string(body))
			return nil
		}
		fmt.Print(status.Render(rows))
		return nil
	},
}

// statusInspector returns where to look for the event's challenges; nil
// is the local docker.
func statusInspector(ctx context.Context, cfg *config.Config) (status.Inspector, error) {
	mode, err := deployMode(cfg, "")
	if err != nil {
		return nil, err
	}
	switch mode {
	case "ssh":
		c, err := deploy.NewSSHRunner(cfg.Deploy.SSH, false).Command(ctx, status.DockerPS)
		if err != nil {
			return nil, err
		}
		out, err := output(c)
		if err != nil {
			return nil, fmt.Errorf("docker ps on the ssh host: %w", err)
		}
		return status.NewDockerSnapshot(out)
	case "kubernetes":
		kubeconfig, ns := kubeTarget(cfg)
		out, err := output(kubernetes.Command(ctx, kubeconfig, "get", "deployments", "-n", ns, "-o", "json"))
		if err != nil {
			return nil, fmt.Errorf("kubectl get deployments: %w", err)
		}
		return status.NewKubeSnapshot(out, validate.K8sName)
	}
	return nil, nil
}

// output runs c and puts its stderr in the error.
func output(c *exec.Cmd) ([]byte, error) {
	out, err := c.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return nil, errors.New(strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
}

func kubeTarget(cfg *config.Config) (kubeconfig, namespace string) {
	namespace = "default"
	if cfg.Deploy != nil && cfg.Deploy.Kubernetes != nil {
		kubeconfig = cfg.Deploy.Kubernetes.Kubeconfig
		if ns := cfg.Deploy.Kubernetes.Namespace; ns != "" {
			namespace = ns
		}
	}
	return kubeconfig, namespace
}

func init() {
	statusCmd.Flags().DurationVar(&flagStatusTimeout, "timeout", 30*time.Second, "give up after this duration")
	rootCmd.AddCommand(statusCmd)
}
