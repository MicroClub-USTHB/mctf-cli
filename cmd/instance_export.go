package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/generate"
	"github.com/MicroClub-USTHB/mctf-cli/internal/instancer"
	"github.com/MicroClub-USTHB/mctf-cli/internal/platform/ctfd"
)

var instanceExportCmd = &cobra.Command{
	Use:   "export <dir>",
	Short: "Copy the instanced challenges into the challenges directory of mctf-instancer",
	Long: "Writes <dir>/<id>/instance.toml and <dir>/<id>/challenge/ for every\n" +
		"instanced challenge, the layout mctf-instancer loads from its\n" +
		"CHALLENGES_DIR. Solutions are never copied. Restart or reload the\n" +
		"instancer afterwards.\n\n" +
		"Example:\n" +
		"  mctf instance export ../mctf-instancer/challenges",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, challs, err := instancedChallenges()
		if err != nil {
			return err
		}
		for _, c := range challs {
			if err := checkBeforeDeploy(flagDir, cfg, c.CategoryDir, c.Slug); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(args[0], 0o755); err != nil {
			return err
		}
		for _, c := range challs {
			toml, err := generate.InstanceTOML(cfg, c)
			if err != nil {
				return err
			}
			id := generate.InstanceID(c)
			if err := instancer.Export(args[0], id, toml, c); err != nil {
				return fmt.Errorf("export %s/%s: %w", c.CategoryDir, c.Slug, err)
			}
			fmt.Printf("  exported  %s/%s -> %s\n", c.CategoryDir, c.Slug, filepath.Join(args[0], id))
		}
		fmt.Printf("\n%d challenge(s) exported\n", len(challs))
		return nil
	},
}

var instanceLinkCmd = &cobra.Command{
	Use:   "link",
	Short: "Tell mctf-instancer which CTFd challenge each per-team flag belongs to",
	Long: "The instancer registers the flags it mints on a CTFd challenge, and\n" +
		"needs that challenge's id. Run this after `mctf platform sync` for\n" +
		"events with `dynamic: true` flags; it is safe to repeat.\n\n" +
		"Needs MCTF_CTFD_TOKEN and MCTF_INSTANCER_ADMIN_KEY.",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, challs, err := instancedChallenges()
		if err != nil {
			return err
		}
		url, ok := remoteInstancerURL()
		if !ok {
			return fmt.Errorf("instancer.url is empty in mctf.config.yml")
		}
		if platformType(cfg) != "ctfd" {
			return fmt.Errorf("per-team flags need platform.type ctfd")
		}
		target, err := newPlatform(cfg)
		if err != nil {
			return err
		}
		remote, err := target.(*ctfd.Platform).ChallengeIDs(cmd.Context())
		if err != nil {
			return err
		}
		client := newRemoteClient(url)
		linked := 0
		for _, c := range challs {
			if !generate.HasDynamicFlag(c) {
				continue
			}
			key := ctfd.Key(c.Manifest.Challenge.Category, c.Manifest.Challenge.Name)
			ctfdID, ok := remote[key]
			if !ok {
				return fmt.Errorf("%s/%s is not on CTFd yet — run `mctf platform sync` first", c.CategoryDir, c.Slug)
			}
			id := generate.InstanceID(c)
			if err := client.MapChallenge(cmd.Context(), id, ctfdID); err != nil {
				return fmt.Errorf("link %s: %w", id, err)
			}
			fmt.Printf("  linked  %s -> CTFd challenge %d\n", id, ctfdID)
			linked++
		}
		fmt.Printf("\n%d challenge(s) linked\n", linked)
		return nil
	},
}

// instancedChallenges returns the event's instanced challenges, and an
// error when a manifest is broken or when there are none.
func instancedChallenges() (*config.Config, []*challenge.Challenge, error) {
	cfg, err := config.Load(flagDir)
	if err != nil {
		return nil, nil, err
	}
	all, err := discoverStrict(flagDir, cfg, "", "")
	if err != nil {
		return nil, nil, err
	}
	var out []*challenge.Challenge
	for _, c := range all {
		if c.Archetype == challenge.ArchetypeInstanced {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("this event has no instanced challenge")
	}
	return cfg, out, nil
}

func init() {
	instanceCmd.AddCommand(instanceExportCmd, instanceLinkCmd)
}
