package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/deploy"
	mctfgit "github.com/MicroClub-USTHB/mctf-cli/internal/git"
	"github.com/MicroClub-USTHB/mctf-cli/internal/ingress"
	"github.com/MicroClub-USTHB/mctf-cli/internal/kubernetes"
	"github.com/MicroClub-USTHB/mctf-cli/internal/lockfile"
	"github.com/MicroClub-USTHB/mctf-cli/internal/notify"
	"github.com/MicroClub-USTHB/mctf-cli/internal/plugin"
)

var (
	flagDeployDryRun         bool
	flagDeployCat            string
	flagDeploySlug           string
	flagDeployRollback       bool
	flagDeploySkipValidation bool
	flagDeployPushTags       bool
	flagDeployMode           string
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

		// A rollback redeploys a commit that already went out.
		if !flagDeploySkipValidation && !flagDeployRollback {
			if err := checkBeforeDeploy(flagDir, cfg, flagDeployCat, flagDeploySlug); err != nil {
				return err
			}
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
			challs, err := discoverStrict(flagDir, cfg, flagDeployCat, flagDeploySlug)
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
				return fmt.Errorf("images are tagged with the git commit, so the event must be a git repo with at least one commit: %w", err)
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

		// Plan the ingress first, so a bad ingress config fails before
		// any challenge is touched. A rollback runs it from .mctf/: the
		// extracted commit is deleted on exit, and Traefik bind-mounts
		// its config.
		ingressRoot := flagDir
		if flagDeployRollback {
			ingressRoot = filepath.Join(flagDir, ".mctf")
		}
		ing, err := planIngress(targetDir, ingressRoot)
		if err != nil {
			return err
		}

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

		if ing.files == nil {
			// Ingress is off: stop the one an earlier deploy may have
			// left holding :80/:443.
			err = ing.remove(ctx, runner)
		}
		if err == nil {
			err = deploy.ApplyUp(ctx, runner, plan)
		}
		if ing.files != nil && ctx.Err() == nil {
			// The ingress comes up after the challenges it routes to, even
			// when some failed: the others must stay reachable.
			err = errors.Join(err, ing.up(ctx, runner, flagDeployDryRun))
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
	challs, err := discoverStrict(dir, cfg, catFilter, slugFilter)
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
		release, err := acquireDeployLock(flagDir)
		if err != nil {
			return err
		}
		defer release()
		if mode == "kubernetes" {
			return applyKube(cmd.Context(), cfg, challs, "down", flagDownDryRun,
				flagDownCat, flagDownSlug)
		}

		// Reuse the deploy planner with the down-specific filters.
		targetSHA, _ := mctfgit.GetSHA(flagDir, "HEAD")
		plan, err := deploy.Plan(cfg, flagDir, challs, deploy.Options{
			CategoryFilter: flagDownCat,
			SlugFilter:     flagDownSlug,
			ImageTag:       targetSHA,
		})
		if err != nil {
			return err
		}
		runner, err := newDeployRunner(cfg, flagDownDryRun)
		if err != nil {
			return err
		}
		// A full teardown also stops the ingress, even one left over from
		// an earlier config; a filtered one leaves it routing the
		// remaining challenges.
		fullDown := flagDownCat == "" && flagDownSlug == ""
		ing := ingressPlan{project: ingress.ProjectName(cfg)}
		if len(plan) == 0 {
			if fullDown {
				if err := ing.remove(cmd.Context(), runner); err != nil {
					return err
				}
			}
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
		if err == nil && fullDown {
			err = ing.remove(ctx, runner)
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

// ingressPlan is the event's Traefik ingress, ready to run.
type ingressPlan struct {
	project string
	root    string            // directory the files are written under
	files   map[string][]byte // keyed by path relative to root; nil when ingress is off
}

// planIngress renders the ingress of the event in eventDir, to be run
// from root. It writes nothing.
func planIngress(eventDir, root string) (ingressPlan, error) {
	cfg, err := config.Load(eventDir)
	if err != nil {
		return ingressPlan{}, err
	}
	challs, err := discoverLenient(eventDir, cfg)
	if err != nil {
		return ingressPlan{}, err
	}
	files, err := ingress.Files(cfg, challs)
	if err != nil {
		return ingressPlan{}, fmt.Errorf("ingress: %w", err)
	}
	return ingressPlan{project: ingress.ProjectName(cfg), root: root, files: files}, nil
}

// up writes the ingress files and starts Traefik, waiting until it
// answers on :80. Re-running it is cheap: compose leaves an unchanged
// container alone and Traefik hot-reloads the dynamic routes.
func (p ingressPlan) up(ctx context.Context, runner deploy.Runner, dryRun bool) error {
	if !dryRun {
		for rel, data := range p.files {
			path := filepath.Join(p.root, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return err
			}
		}
	}
	dir, err := filepath.Abs(filepath.Join(p.root, ingress.Dir))
	if err != nil {
		return err
	}
	fmt.Printf("\ningress: %s (Traefik on :80/:443)\n", p.project)
	err = runner.Up(ctx, deploy.Unit{
		Challenge:   "ingress/traefik",
		Category:    "ingress",
		Slug:        "traefik",
		ProjectName: p.project,
		Cwd:         dir,
		ComposeFile: filepath.Join(dir, "docker-compose.yml"),
	})
	if err != nil {
		return fmt.Errorf("ingress: Traefik did not become healthy (are ports 80 and 443 free on the host? see `docker logs %s-traefik-1`): %w", p.project, err)
	}
	return nil
}

// remove stops the ingress by project name, whether or not the current
// config still enables it. The volume with the Let's Encrypt account and
// certificates is always kept: reissuing them runs into rate limits.
func (p ingressPlan) remove(ctx context.Context, runner deploy.Runner) error {
	if err := runner.Remove(ctx, p.project); err != nil {
		return fmt.Errorf("ingress: %w", err)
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

// acquireDeployLock takes .mctf/deploy.lock under dir and returns a
// release func. It fails if another deploy or teardown holds the lock.
func acquireDeployLock(dir string) (func(), error) {
	release, err := lockfile.Acquire(filepath.Join(dir, ".mctf", "deploy.lock"))
	if err != nil {
		return nil, fmt.Errorf("another deploy is in progress: %w", err)
	}
	return release, nil
}

// discoverAll loads the config and discovers all challenges from flagDir.
func discoverAll() (*config.Config, []*challenge.Challenge, error) {
	cfg, err := config.Load(flagDir)
	if err != nil {
		return nil, nil, err
	}
	challs, err := discoverLenient(flagDir, cfg)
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
			return fmt.Errorf("images are tagged with the git commit, so the event must be a git repo with at least one commit: %w", err)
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
	deployCmd.Flags().BoolVar(&flagDeploySkipValidation, "skip-validation", false, "deploy even if `mctf validate` reports errors")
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
