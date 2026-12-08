package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/ingress"

	"github.com/spf13/cobra"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/deploy"
	mctfgit "github.com/MicroClub-USTHB/mctf-cli/internal/git"
	"github.com/MicroClub-USTHB/mctf-cli/internal/kubernetes"
	"github.com/MicroClub-USTHB/mctf-cli/internal/notify"
	"github.com/MicroClub-USTHB/mctf-cli/internal/plugin"
)

var (
	flagDeployDryRun   bool
	flagDeployCat      string
	flagDeploySlug     string
	flagDeployRollback bool
	flagDeployPushTags bool
	flagDeployMode     string
)

var deployCmd = &cobra.Command{
	Use:   "deploy",
	Short: "Bring up service-archetype challenges via docker compose or kubectl",
	Long: "Runs `docker compose up -d` (or `kubectl apply`) for every deployable,\n" +
		"service-archetype challenge in the event repo. Each challenge gets its own compose\n" +
		"project named mctf-<event>-<category>-<slug>.\n\n" +
		"Instanced challenges are intentionally skipped — they are spawned\n" +
		"per-team at game time by the instancer, not at the event-deploy step.\n\n" +
		"For service challenges with internal_port set, PORT_<internal> is\n" +
		"stamped into the env so the compose's ${PORT_N:-N} convention picks\n" +
		"the right host port.\n\n" +
		"Examples:\n" +
		"  mctf deploy --dry-run\n" +
		"  mctf deploy --category misc\n" +
		"  mctf deploy --slug welcome\n" +
		"  mctf deploy --mode kubernetes --dry-run",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load(flagDir)
		if err != nil {
			return err
		}

		mode, err := deployMode(cfg, flagDeployMode)
		if err != nil {
			return err
		}

		// Kubernetes mode: delegate entirely to the K8s planner.
		if mode == "kubernetes" {
			if flagDeployRollback {
				return fmt.Errorf("--rollback is not supported in kubernetes mode yet (use `kubectl rollout undo`)")
			}
			release, err := acquireDeployLock(flagDir)
			if err != nil {
				return err
			}
			defer release()
			challs, _, err := challenge.Discover(flagDir, cfg.ChallengesDir)
			if err != nil {
				return err
			}
			return applyKube(cmd.Context(), cfg, challs, "up", flagDeployDryRun,
				flagDeployCat, flagDeploySlug)
		}

		hasRegistry := cfg.Registry != nil && cfg.Registry.URL != ""

		// Local deploy lock to prevent concurrent runs
		release, err := acquireDeployLock(flagDir)
		if err != nil {
			return err
		}
		defer release()

		// Determine target SHA and dir
		targetDir := flagDir
		targetSHA := ""
		if flagDeployRollback {
			if !hasRegistry {
				return fmt.Errorf("--rollback requires registry.url to be configured in mctf.config.yml")
			}
			targetSHA, err = mctfgit.GetSHA(flagDir, "mctf-deploy-previous")
			if err != nil {
				return fmt.Errorf("could not resolve mctf-deploy-previous: %w", err)
			}
			// Create temporary directory for rollback extraction
			tempDir, err := os.MkdirTemp("", "mctf-rollback-")
			if err != nil {
				return err
			}
			// Ensure cleanup of temporary directory
			defer func() {
				if err := os.RemoveAll(tempDir); err != nil {
					fmt.Fprintf(os.Stderr, "warning: failed to clean up temp dir: %v\n", err)
				}
			}()
			if err := mctfgit.Archive(flagDir, "mctf-deploy-previous", tempDir); err != nil {
				return fmt.Errorf("failed to extract rollback commit: %w", err)
			}
			targetDir = tempDir
		} else if hasRegistry {
			targetSHA, err = mctfgit.GetSHA(flagDir, "HEAD")
			if err != nil {
				return fmt.Errorf("could not resolve HEAD: %w", err)
			}
		}

		// Load target plan
		plan, runner, _, err := loadPlanAndRunner(targetDir, targetSHA, flagDeployDryRun, flagDeployCat, flagDeploySlug)
		if err != nil {
			return err
		}

		// Diff with active state for orphan cleanup (registry mode only)
		if hasRegistry {
			activeSHA, err := mctfgit.GetSHA(flagDir, "mctf-deploy-active")
			if err == nil && activeSHA != "" {
				tempDirActive, err := os.MkdirTemp("", "mctf-active-")
				if err == nil {
					defer func() {
						if err := os.RemoveAll(tempDirActive); err != nil && !os.IsNotExist(err) {
							fmt.Fprintf(os.Stderr, "warning: failed to remove temp dir %s: %v\n", tempDirActive, err)
						}
					}()
					if err := mctfgit.Archive(flagDir, "mctf-deploy-active", tempDirActive); err == nil {
						activePlan, activeRunner, _, err := loadPlanAndRunner(tempDirActive, activeSHA, flagDeployDryRun, flagDeployCat, flagDeploySlug)
						if err == nil {
							// Compute orphans: in activePlan but not in plan
							targetMap := make(map[string]bool)
							for _, u := range plan {
								targetMap[u.ProjectName] = true
							}
							var orphans []deploy.Unit
							for _, au := range activePlan {
								if !targetMap[au.ProjectName] {
									orphans = append(orphans, au)
								}
							}
							if len(orphans) > 0 {
								fmt.Printf("found %d orphan(s) to clean up...\n", len(orphans))
								for _, o := range orphans {
									if err := deploy.TranslateCompose(o, cfg.Registry.URL); err != nil {
										fmt.Fprintf(os.Stderr, "warning: failed to translate compose for orphan %s: %v\n", o.Challenge, err)
									} else {
										o.ComposeFile = filepath.Join(o.Cwd, "docker-compose.mctf.yml")
									}
								}
								if err := deploy.ApplyDown(cmd.Context(), activeRunner, orphans, false); err != nil {
									fmt.Fprintf(os.Stderr, "warning: orphan cleanup failed: %v\n", err)
								}
							}
						}
					}
				}
			}
		}

		if len(plan) == 0 {
			fmt.Println("nothing to deploy — no service-archetype challenges matched the filters")
			return nil
		}
		printPlan("up", plan)

		// Translate every compose file: inject the manifest's resource
		// limits and, for registry-pinned deploys, the pinned images.
		// Simple mode keeps the build sections.
		registryURL := ""
		if hasRegistry {
			registryURL = cfg.Registry.URL
		}
		for i, u := range plan {
			if !flagDeployDryRun {
				if err := deploy.TranslateCompose(u, registryURL); err != nil {
					return fmt.Errorf("translate %s: %w", u.Challenge, err)
				}
			}
			plan[i].ComposeFile = filepath.Join(u.Cwd, "docker-compose.mctf.yml")
		}

		ctx := cmd.Context()

		// Lifecycle plugins (best-effort; a no-op without a `plugins:` block).
		pm := plugin.Load(ctx, cfg.Plugins, plugin.Options{HostVersion: version, Dir: flagDir})
		defer pm.Close()
		if err := pm.Dispatch(ctx, plugin.HookBeforeDeploy,
			deployHookPayload(cfg, mode, "before", flagDeployDryRun, plan, "", nil)); err != nil {
			return fmt.Errorf("deployment blocked by plugin: %w", err)
		}

		err = deploy.ApplyUp(ctx, runner, plan)
		if err == nil {
			// The ingress comes up after the challenges it routes to.
			err = upIngress(ctx, runner, targetDir, flagDeployDryRun)
		}
		if err != nil {
			_ = pm.Dispatch(ctx, plugin.HookAfterDeploy, deployHookPayload(cfg, mode, "after", flagDeployDryRun, plan, "failed", err))
			notifyDiscord(ctx, "deploy failed", "error", fmt.Sprintf("%s: %v", planSlugs(plan), err))
			return err
		}

		// Update deploy tags (registry mode only — tags track image SHAs)
		if !flagDeployDryRun && hasRegistry {
			if flagDeployRollback {
				// Swap active and previous
				oldActive, _ := mctfgit.GetSHA(flagDir, "mctf-deploy-active")
				if err := mctfgit.UpdateTag(flagDir, "mctf-deploy-active", targetSHA); err != nil {
					return fmt.Errorf("failed to update active tag: %w", err)
				}
				if oldActive != "" {
					if err := mctfgit.UpdateTag(flagDir, "mctf-deploy-previous", oldActive); err != nil {
						return fmt.Errorf("failed to update previous tag: %w", err)
					}
				}
			} else {
				// Normal deploy
				oldActive, _ := mctfgit.GetSHA(flagDir, "mctf-deploy-active")
				if oldActive != "" {
					if err := mctfgit.UpdateTag(flagDir, "mctf-deploy-previous", oldActive); err != nil {
						return fmt.Errorf("failed to update previous tag: %w", err)
					}
				}
				if err := mctfgit.UpdateTag(flagDir, "mctf-deploy-active", targetSHA); err != nil {
					return fmt.Errorf("failed to update active tag: %w", err)
				}
			}
			if flagDeployPushTags {
				if err := mctfgit.PushTags(flagDir, "origin", "mctf-deploy-active", "mctf-deploy-previous"); err != nil {
					return fmt.Errorf("failed to push tags: %w", err)
				}
			}
		}

		fmt.Println("\ndeploy complete")
		if !flagDeployDryRun {
			if err := pm.Dispatch(ctx, plugin.HookAfterDeploy, deployHookPayload(cfg, mode, "after", false, plan, "success", nil)); err != nil {
				return fmt.Errorf("after_deploy hook failed: %w", err)
			}
			notifyDiscord(ctx, "deploy succeeded", "success", fmt.Sprintf("%d challenge(s) up:\n%s", len(plan), planSlugs(plan)))
		}
		return nil
	},
}

// deployHookPayload builds the plugin hook body for a deploy run.
func deployHookPayload(cfg *config.Config, mode, phase string, dryRun bool, plan []deploy.Unit, outcome string, err error) plugin.DeployPayload {
	p := plugin.DeployPayload{
		Event:   cfg.Event.Slug,
		Phase:   phase,
		Mode:    mode,
		DryRun:  dryRun,
		Outcome: outcome,
	}
	if err != nil {
		p.Error = err.Error()
	}
	for _, u := range plan {
		p.Units = append(p.Units, plugin.DeployUnit{
			Challenge:   u.Challenge,
			Category:    u.Category,
			Slug:        u.Slug,
			ProjectName: u.ProjectName,
			ImageTag:    u.ImageTag,
		})
	}
	return p
}

func kubeDeployHookPayload(
	cfg *config.Config,
	phase string,
	dryRun bool,
	plan []kubernetes.KubeUnit,
	outcome string,
	err error,
) plugin.DeployPayload {
	p := plugin.DeployPayload{
		Event:   cfg.Event.Slug,
		Phase:   phase,
		Mode:    "kubernetes",
		DryRun:  dryRun,
		Outcome: outcome,
	}
	if err != nil {
		p.Error = err.Error()
	}
	for _, u := range plan {
		p.Units = append(p.Units, plugin.DeployUnit{
			Challenge:   u.Challenge,
			Category:    u.Category,
			Slug:        u.Slug,
			ProjectName: u.Name,
			ImageTag:    u.Image,
		})
	}
	return p
}

func loadPlanAndRunner(dir, sha string, dryRun bool, catFilter, slugFilter string) ([]deploy.Unit, deploy.Runner, *config.Config, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	challs, _, err := challenge.Discover(dir, cfg.ChallengesDir)
	if err != nil {
		return nil, nil, nil, err
	}
	opts := deploy.Options{
		CategoryFilter: catFilter,
		SlugFilter:     slugFilter,
		ImageTag:       sha,
	}
	plan, err := deploy.Plan(cfg, dir, challs, opts)
	if err != nil {
		return nil, nil, nil, err
	}
	runner, err := newDeployRunner(cfg, dryRun)
	if err != nil {
		return nil, nil, nil, err
	}
	return plan, runner, cfg, nil
}

func planSlugs(plan []deploy.Unit) string {
	if len(plan) == 0 {
		return "(none)"
	}
	out := make([]string, len(plan))
	for i, u := range plan {
		out[i] = u.Challenge
	}
	return strings.Join(out, ", ")
}

// notifyDiscord posts to MCTF_DISCORD_WEBHOOK if set. Best-effort:
// errors are surfaced on stderr but never fail the deploy.
func notifyDiscord(ctx context.Context, title, level, body string) {
	url := os.Getenv("MCTF_DISCORD_WEBHOOK")
	if url == "" {
		return
	}
	n := notify.NewDiscord(url)
	if err := n.Notify(ctx, notify.Message{Title: title, Body: body, Level: level}); err != nil {
		fmt.Fprintf(os.Stderr, "warning: discord notification failed: %v\n", err)
	}
}

var (
	flagDownDryRun  bool
	flagDownVolumes bool
	flagDownCat     string
	flagDownSlug    string
	flagDownMode    string
)

var downCmd = &cobra.Command{
	Use:   "down",
	Short: "Tear down service-archetype challenges via docker compose or kubectl",
	Long: "Reverse of `mctf deploy`. Runs `docker compose down` (or `kubectl delete`)\n" +
		"for every deployable, service-archetype challenge in reverse-deploy order.\n\n" +
		"With --volumes, also strips named volumes (passes -v to compose).\n\n" +
		"Examples:\n" +
		"  mctf down --dry-run\n" +
		"  mctf down --volumes\n" +
		"  mctf down --mode kubernetes",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, challs, err := discoverAll()
		if err != nil {
			return err
		}

		mode, err := deployMode(cfg, flagDownMode)
		if err != nil {
			return err
		}
		if mode == "kubernetes" {
			return applyKube(cmd.Context(), cfg, challs, "down", flagDownDryRun,
				flagDownCat, flagDownSlug)
		}

		// Reuse the deploy planner with the down-specific filters.
		targetSHA, _ := mctfgit.GetSHA(flagDir, "HEAD")
		plan, runner, cfg, err := loadPlanAndRunner(flagDir, targetSHA, flagDownDryRun, flagDownCat, flagDownSlug)
		if err != nil {
			return err
		}
		if len(plan) == 0 {
			fmt.Println("nothing to tear down — no service-archetype challenges matched the filters")
			return nil
		}

		printPlan("down", plan)

		ctx := cmd.Context()
		// Use translated compose when registry is configured and the
		// generated file exists; otherwise fall back to the original.
		if cfg.Registry != nil && cfg.Registry.URL != "" {
			for i, u := range plan {
				mctfCompose := filepath.Join(u.Cwd, "docker-compose.mctf.yml")
				if _, err := os.Stat(mctfCompose); err == nil {
					plan[i].ComposeFile = mctfCompose
				}
			}
		}
		pm := plugin.Load(ctx, cfg.Plugins, plugin.Options{
			HostVersion: version,
			Dir:         flagDir,
		})
		defer pm.Close()

		if err := pm.Dispatch(ctx, plugin.HookBeforeDown,
			deployHookPayload(cfg, mode, "before", flagDownDryRun, plan, "", nil)); err != nil {
			return fmt.Errorf("teardown blocked by plugin: %w", err)
		}

		err = deploy.ApplyDown(ctx, runner, plan, flagDownVolumes)
		if err == nil && flagDownCat == "" && flagDownSlug == "" {
			// A full teardown also stops the ingress; a filtered one
			// leaves it routing the remaining challenges.
			err = downIngress(ctx, runner, flagDir, flagDownVolumes)
		}
		if err != nil {
			hookErr := pm.Dispatch(ctx, plugin.HookAfterDown,
				deployHookPayload(cfg, mode, "after", flagDownDryRun, plan, "failed", err))
			notifyDiscord(ctx, "teardown failed", "error",
				fmt.Sprintf("%s: %v", planSlugs(plan), err))
			if hookErr != nil {
				return fmt.Errorf("after_down hook failed: %w (teardown also failed: %v)", hookErr, err)
			}
			return err
		}

		if !flagDownDryRun {
			if err := pm.Dispatch(ctx, plugin.HookAfterDown,
				deployHookPayload(cfg, mode, "after", false, plan, "success", nil)); err != nil {
				return fmt.Errorf("after_down hook failed: %w", err)
			}
		}
		fmt.Println("\ndown complete")
		if !flagDownDryRun {
			notifyDiscord(ctx, "teardown complete", "info",
				fmt.Sprintf("%d challenge(s) down:\n%s", len(plan), planSlugs(plan)))
		}
		return nil
	},
}

// ingressUnit returns the deploy unit that runs the event's Traefik
// ingress, rendering its files under root first when write is set. ok is
// false when the event does not use Traefik ingress.
func ingressUnit(root string, write bool) (u deploy.Unit, ok bool, err error) {
	cfg, err := config.Load(root)
	if err != nil {
		return u, false, err
	}
	challs, _, err := challenge.Discover(root, cfg.ChallengesDir)
	if err != nil {
		return u, false, err
	}
	files, err := ingress.Files(cfg, challs)
	if err != nil {
		return u, false, fmt.Errorf("ingress: %w", err)
	}
	if files == nil {
		return u, false, nil
	}
	if write {
		for rel, data := range files {
			path := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return u, false, err
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return u, false, err
			}
		}
	}
	dir, err := filepath.Abs(filepath.Join(root, ingress.Dir))
	if err != nil {
		return u, false, err
	}
	return deploy.Unit{
		Challenge:   "ingress/traefik",
		Category:    "ingress",
		Slug:        "traefik",
		EventSlug:   cfg.Event.Slug,
		ProjectName: ingress.ProjectName(cfg),
		Cwd:         dir,
		ComposeFile: filepath.Join(dir, "docker-compose.yml"),
	}, true, nil
}

// upIngress renders and starts the Traefik ingress when the event uses
// one. Re-running it is cheap: compose leaves an unchanged container
// alone and Traefik hot-reloads the dynamic routes.
func upIngress(ctx context.Context, runner deploy.Runner, root string, dryRun bool) error {
	u, ok, err := ingressUnit(root, !dryRun)
	if err != nil || !ok {
		return err
	}
	fmt.Printf("\ningress: %s (Traefik on :80/:443)\n", u.ProjectName)
	if err := runner.Up(ctx, u); err != nil {
		return fmt.Errorf("ingress: up failed: %w", err)
	}
	return nil
}

// downIngress stops the Traefik ingress when the event uses one.
func downIngress(ctx context.Context, runner deploy.Runner, root string, volumes bool) error {
	u, ok, err := ingressUnit(root, false)
	if err != nil || !ok {
		return err
	}
	if _, err := os.Stat(u.ComposeFile); err != nil {
		return nil // never deployed from this checkout
	}
	if err := runner.Down(ctx, u, volumes); err != nil {
		return fmt.Errorf("ingress: down failed: %w", err)
	}
	return nil
}

// validDeployModes is the closed set accepted by deploy.mode and --mode.
var validDeployModes = map[string]bool{"docker": true, "ssh": true, "kubernetes": true}

// deployMode resolves the effective deploy mode. The --mode flag may only
// switch to kubernetes or restate the configured mode: the docker/ssh
// runners are driven by deploy.mode in mctf.config.yml, so any other
// override would be silently ignored and is rejected instead.
func deployMode(cfg *config.Config, flag string) (string, error) {
	configured := "docker"
	if cfg != nil && cfg.Deploy != nil && cfg.Deploy.Mode != "" {
		configured = cfg.Deploy.Mode
	}
	if flag == "" {
		return configured, nil
	}
	if !validDeployModes[flag] {
		return "", fmt.Errorf("invalid --mode %q (want docker, ssh or kubernetes)", flag)
	}
	if flag != "kubernetes" && flag != configured {
		return "", fmt.Errorf("--mode %s conflicts with deploy.mode %q in mctf.config.yml; edit the config instead", flag, configured)
	}
	return flag, nil
}

// acquireDeployLock creates .mctf/deploy.lock under dir and returns a
// release func. It fails if another deploy holds the lock.
func acquireDeployLock(dir string) (func(), error) {
	lockFile := filepath.Join(dir, ".mctf", "deploy.lock")
	if err := os.MkdirAll(filepath.Dir(lockFile), 0755); err != nil {
		return nil, fmt.Errorf("failed to create lock directory: %w", err)
	}
	// O_EXCL makes check-and-create atomic.
	f, err := os.OpenFile(lockFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		if os.IsExist(err) {
			return nil, fmt.Errorf("deploy already in progress (remove %s if stale)", lockFile)
		}
		return nil, fmt.Errorf("failed to create lock file: %w", err)
	}
	_, _ = f.WriteString("locked")
	_ = f.Close()
	return func() {
		if err := os.Remove(lockFile); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "warning: failed to remove lock file %s: %v\n", lockFile, err)
		}
	}, nil
}

// discoverAll loads the config and discovers all challenges from flagDir.
func discoverAll() (*config.Config, []*challenge.Challenge, error) {
	cfg, err := config.Load(flagDir)
	if err != nil {
		return nil, nil, err
	}
	challs, _, err := challenge.Discover(flagDir, cfg.ChallengesDir)
	if err != nil {
		return nil, nil, err
	}
	return cfg, challs, nil
}

// applyKube runs the kubernetes planner and applier for the given verb (up/down).
func applyKube(ctx context.Context, cfg *config.Config, challs []*challenge.Challenge,
	verb string, dry bool, cat, slug string) error {

	// Work on a copy: the caller's config must not be mutated.
	kcfg := *cfg
	kdeploy := config.Deploy{}
	if cfg.Deploy != nil {
		kdeploy = *cfg.Deploy
	}
	kdeploy.Mode = "kubernetes"
	kcfg.Deploy = &kdeploy
	cfg = &kcfg

	// Pin registry images to the commit `mctf build --push` tagged, as
	// docker mode does, so a new build actually rolls out.
	tag := ""
	if verb == "up" && cfg.Registry != nil && cfg.Registry.URL != "" {
		sha, err := mctfgit.GetSHA(flagDir, "HEAD")
		if err != nil {
			return fmt.Errorf("could not resolve HEAD: %w", err)
		}
		tag = sha
	}
	plan, err := kubernetes.Plan(cfg, challs, kubernetes.Options{
		CategoryFilter: cat,
		SlugFilter:     slug,
		ImageTag:       tag,
	})
	if err != nil {
		return err
	}
	if len(plan) == 0 {
		fmt.Printf("nothing to %s — no service-archetype challenges matched the filters\n", verb)
		return nil
	}

	printKubePlan(verb, plan)
	pm := plugin.Load(ctx, cfg.Plugins, plugin.Options{
		HostVersion: version,
		Dir:         flagDir,
	})
	defer pm.Close()

	beforeHook := plugin.HookBeforeDeploy
	afterHook := plugin.HookAfterDeploy
	operation := "deployment"

	if verb == "down" {
		beforeHook = plugin.HookBeforeDown
		afterHook = plugin.HookAfterDown
		operation = "teardown"
	}

	if err := pm.Dispatch(ctx, beforeHook,
		kubeDeployHookPayload(cfg, "before", dry, plan, "", nil)); err != nil {
		return fmt.Errorf("%s blocked by plugin: %w", operation, err)
	}

	kubeconfig := ""
	if cfg.Deploy.Kubernetes != nil {
		kubeconfig = cfg.Deploy.Kubernetes.Kubeconfig
	}
	var runner kubernetes.KubeApplier
	if dry {
		runner = kubernetes.NewDryKubeRunner()
	} else {
		runner = kubernetes.NewKubeRunner(kubeconfig)
	}

	var applyErr error
	if verb == "up" {
		applyErr = kubernetes.ApplyUp(ctx, runner, plan)
	} else {
		applyErr = kubernetes.ApplyDown(ctx, runner, plan)
	}

	if applyErr != nil {
		hookErr := pm.Dispatch(ctx, afterHook,
			kubeDeployHookPayload(cfg, "after", dry, plan, "failed", applyErr))

		if verb == "up" {
			notifyDiscord(ctx, "deploy failed", "error", applyErr.Error())
		} else {
			notifyDiscord(ctx, "teardown failed", "error", applyErr.Error())
		}
		if hookErr != nil {
			return fmt.Errorf("after_%s hook failed: %w (operation also failed: %v)", verb, hookErr, applyErr)
		}
		return applyErr
	}

	if !dry {
		if err := pm.Dispatch(ctx, afterHook,
			kubeDeployHookPayload(cfg, "after", false, plan, "success", nil)); err != nil {
			return fmt.Errorf("after_%s hook failed: %w", verb, err)
		}

		if verb == "up" {
			fmt.Println("\ndeploy complete")
			notifyDiscord(ctx, "deploy succeeded", "success",
				fmt.Sprintf("%d challenge(s) up [kubernetes]", len(plan)))
		} else {
			fmt.Println("\ndown complete")
			notifyDiscord(ctx, "teardown complete", "info",
				fmt.Sprintf("%d challenge(s) down [kubernetes]", len(plan)))
		}
	} else if verb == "up" {
		fmt.Println("\ndeploy complete")
	} else {
		fmt.Println("\ndown complete")
	}

	return nil
}

func newDeployRunner(cfg *config.Config, dryRun bool) (deploy.Runner, error) {
	if cfg == nil || cfg.Deploy == nil {
		return nil, fmt.Errorf("deploy config is missing")
	}
	switch cfg.Deploy.Mode {
	case "ssh":
		// SSHRunner owns its own DryRun behavior; no wrapper needed.
		return deploy.NewSSHRunner(cfg.Deploy.SSH, dryRun), nil
	case "docker":
		if dryRun {
			return deploy.NewDryRunner(), nil
		}
		return deploy.NewDockerRunner(), nil
	default:
		return nil, fmt.Errorf("unsupported deploy mode %q", cfg.Deploy.Mode)
	}
}

func printPlan(verb string, plan []deploy.Unit) {
	abs, _ := filepath.Abs(flagDir)
	fmt.Printf("planned: %s %d challenge(s)\n", verb, len(plan))
	for _, u := range plan {
		fmt.Printf("  %-30s -> %s\n", relPath(abs, u.Cwd), u.ProjectName)
	}
	fmt.Println()
}

func printKubePlan(verb string, plan []kubernetes.KubeUnit) {
	fmt.Printf("planned: %s %d challenge(s) [kubernetes]\n", verb, len(plan))
	for _, u := range plan {
		fmt.Printf("  %-30s -> %s/%s\n", u.Challenge, u.Namespace, u.Name)
	}
	fmt.Println()
}

func init() {
	deployCmd.Flags().BoolVar(&flagDeployDryRun, "dry-run", false, "print docker compose commands instead of executing")
	deployCmd.Flags().BoolVar(&flagDeployRollback, "rollback", false, "rollback to mctf-deploy-previous tag")
	deployCmd.Flags().BoolVar(&flagDeployPushTags, "push-tags", false, "push active and previous tags to origin")
	deployCmd.Flags().StringVar(&flagDeployMode, "mode", "", "override deploy mode: docker, ssh or kubernetes")
	deployCmd.Flags().StringVar(&flagDeployCat, "category", "", "deploy only challenges in this category")
	deployCmd.Flags().StringVar(&flagDeploySlug, "slug", "", "deploy only the challenge with this slug")
	rootCmd.AddCommand(deployCmd)

	downCmd.Flags().BoolVar(&flagDownDryRun, "dry-run", false, "print docker compose commands instead of executing")
	downCmd.Flags().StringVar(&flagDownMode, "mode", "", "override deploy mode: docker, ssh or kubernetes")
	downCmd.Flags().BoolVar(&flagDownVolumes, "volumes", false, "also strip named volumes (-v on docker compose down)")
	downCmd.Flags().StringVar(&flagDownCat, "category", "", "tear down only challenges in this category")
	downCmd.Flags().StringVar(&flagDownSlug, "slug", "", "tear down only the challenge with this slug")
	rootCmd.AddCommand(downCmd)
}
