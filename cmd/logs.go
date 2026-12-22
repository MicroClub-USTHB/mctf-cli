package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/deploy"
	"github.com/MicroClub-USTHB/mctf-cli/internal/kubernetes"
	"github.com/MicroClub-USTHB/mctf-cli/internal/validate"
)

var (
	flagLogsFollow bool
	flagLogsTail   int
)

var logsCmd = &cobra.Command{
	Use:   "logs <category>/<slug>",
	Short: "Stream logs from a deployed challenge's compose project",
	Long: "Shows the logs of what `mctf deploy` brought up, on the local\n" +
		"docker, the ssh host or the kubernetes cluster (deploy.mode).\n\n" +
		"Examples:\n" +
		"  mctf logs misc/welcome\n" +
		"  mctf logs misc/welcome -f\n" +
		"  mctf logs misc/welcome --tail 50",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		category, slug, ok := splitCategorySlug(args[0])
		if !ok {
			return fmt.Errorf("argument must be <category>/<slug>, got %q", args[0])
		}

		cfg, err := config.Load(flagDir)
		if err != nil {
			return err
		}
		challs, err := discoverLenient(flagDir, cfg)
		if err != nil {
			return err
		}

		var found *challenge.Challenge
		for _, c := range challs {
			if c.CategoryDir == category && c.Slug == slug {
				found = c
				break
			}
		}
		if found == nil {
			return fmt.Errorf("no challenge at %s/%s%s", category, slug, didYouMean(challs, args[0]))
		}
		if !found.Manifest.Challenge.NeedDeploy {
			return fmt.Errorf("%s/%s is a static challenge — nothing to log", category, slug)
		}
		if !found.HasCompose() {
			return fmt.Errorf("%s/%s: challenge/docker-compose.yml is missing", category, slug)
		}

		project := deploy.ProjectName(cfg, found)
		// Forward SIGINT/SIGTERM to the subprocess so Ctrl-C doesn't
		// leave a stray `logs -f` behind.
		ctx, cancel := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()

		c, err := logsCommand(ctx, cfg, project)
		if err != nil {
			return err
		}
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		c.Stdin = os.Stdin
		if err := c.Run(); err != nil {
			// In follow mode, exit-on-signal is normal; suppress that case.
			if flagLogsFollow && ctx.Err() != nil {
				return nil
			}
			return err
		}
		return nil
	},
}

// logsCommand reads the logs where deploy.mode runs the project. Compose
// finds a running project by name, so it needs no compose file.
func logsCommand(ctx context.Context, cfg *config.Config, project string) (*exec.Cmd, error) {
	mode, err := deployMode(cfg, "")
	if err != nil {
		return nil, err
	}
	var opts []string
	if flagLogsFollow {
		opts = append(opts, "-f")
	}
	if flagLogsTail > 0 {
		opts = append(opts, "--tail", strconv.Itoa(flagLogsTail))
	}
	if mode == "kubernetes" {
		kubeconfig, ns := kubeTarget(cfg)
		args := append([]string{"logs", "-n", ns, "deployment/" + validate.K8sName(project)}, opts...)
		return kubernetes.Command(ctx, kubeconfig, args...), nil
	}
	args := append([]string{"compose", "-p", project, "logs"}, opts...)
	if mode == "ssh" {
		return deploy.NewSSHRunner(cfg.Deploy.SSH, false).Command(ctx, "docker "+strings.Join(args, " "))
	}
	return exec.CommandContext(ctx, "docker", args...), nil
}

func init() {
	logsCmd.Flags().BoolVarP(&flagLogsFollow, "follow", "f", false, "follow log output (Ctrl-C to stop)")
	logsCmd.Flags().IntVar(&flagLogsTail, "tail", 0, "show only the last N lines (0 = all)")
	rootCmd.AddCommand(logsCmd)
}
