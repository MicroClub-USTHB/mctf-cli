// Package deploy plans and executes per-challenge `docker compose` runs.
//
// v0 scope: Docker mode only, service archetype only. Instanced
// challenges are intentionally skipped here — they are spawned per-team
// at game time by the instancer, not at the event-deploy step.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
)

// Unit is one compose project corresponding to one challenge.
type Unit struct {
	Challenge   string // <category>/<slug>
	Category    string
	Slug        string
	EventSlug   string
	ProjectName string            // mctf-<event>-<cat>-<slug>
	Cwd         string            // working dir for `docker compose` (the challenge/ folder)
	ComposeFile string            // absolute path to docker-compose.yml
	Env         map[string]string // env passed to docker compose (PORT_<n>, etc.)
	ImageTag    string            // sha tag used for image interpolation
	// Resources are the manifest's deploy.resources, applied by
	// TranslateCompose as compose cpus / mem_limit / pids_limit.
	Resources *challenge.Resources
	// Healthcheck is the manifest's deploy.healthcheck. A cmd check is
	// written into the compose file by TranslateCompose; http and tcp
	// checks run from the deploy host once the containers are up.
	Healthcheck *challenge.Healthcheck
	// Port is deploy.port, the host port the healthcheck probes.
	Port int
	// Build rebuilds the images on `up`. Without a registry the compose
	// file builds them, and plain `up` would keep serving the image of
	// the first deploy after the sources change.
	Build bool
}

// Options narrow or alter the plan.
type Options struct {
	CategoryFilter   string
	SlugFilter       string
	IncludeInstanced bool   // override v0 default (skip instanced)
	ImageTag         string // optional: sha used to stamp images
}

// Plan returns one Unit per deployable, service-archetype challenge
// (after filters), in stable order.
func Plan(cfg *config.Config, eventRoot string, challs []*challenge.Challenge, opts Options) ([]Unit, error) {
	if cfg == nil {
		return nil, fmt.Errorf("nil config")
	}
	if cfg.Deploy == nil || cfg.Deploy.Mode != "docker" && cfg.Deploy.Mode != "ssh" {
		return nil, fmt.Errorf("deploy.mode must be 'docker' or 'ssh' (got %q) — other modes ship in later releases",
			deployMode(cfg))
	}

	var out []Unit
	for _, c := range challs {
		if !c.Manifest.Challenge.NeedDeploy {
			continue
		}
		if c.Archetype == challenge.ArchetypeInstanced && !opts.IncludeInstanced {
			continue
		}
		if opts.CategoryFilter != "" && c.CategoryDir != opts.CategoryFilter {
			continue
		}
		if opts.SlugFilter != "" && c.Slug != opts.SlugFilter {
			continue
		}
		if !c.HasCompose() {
			return nil, fmt.Errorf("%s/%s: need_deploy=true but challenge/docker-compose.yml is missing", c.CategoryDir, c.Slug)
		}
		cwd, _ := filepath.Abs(c.ChallengeDir)
		u := Unit{
			Challenge:   c.CategoryDir + "/" + c.Slug,
			Category:    c.CategoryDir,
			Slug:        c.Slug,
			EventSlug:   cfg.Event.Slug,
			ProjectName: ProjectName(cfg, c),
			Cwd:         cwd,
			ComposeFile: filepath.Join(cwd, "docker-compose.yml"),
			Env:         envForUnit(c),
			ImageTag:    opts.ImageTag,
			Build:       cfg.Registry == nil || cfg.Registry.URL == "",
		}
		if d := c.Manifest.Deploy; d != nil {
			u.Resources = d.Resources
			u.Healthcheck = d.Healthcheck
			if d.Port != nil {
				u.Port = *d.Port
			}
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Challenge < out[j].Challenge })
	return out, nil
}

// ProjectName builds the docker compose project name for one challenge.
//
// Format: mctf-<event-slug>-<category>-<slug>. The compose project name
// is the visible identity for `docker compose ls`, so making it stable
// and self-describing matters.
func ProjectName(cfg *config.Config, c *challenge.Challenge) string {
	return strings.ToLower(fmt.Sprintf("mctf-%s-%s-%s", cfg.Event.Slug, c.CategoryDir, c.Slug))
}

// envForUnit derives the env vars the compose run needs. For service
// challenges with internal_port set, it stamps PORT_<internal> with
// the manifest's port so the compose's ${PORT_N:-N} convention picks
// the right host port.
//
// The pinned image tag is written literally into docker-compose.mctf.yml
// by TranslateCompose, so it is not passed through the environment.
func envForUnit(c *challenge.Challenge) map[string]string {
	if c.Manifest.Deploy == nil {
		return nil
	}
	d := c.Manifest.Deploy
	if d.InternalPort != nil && d.Port != nil {
		return map[string]string{
			fmt.Sprintf("PORT_%d", *d.InternalPort): fmt.Sprintf("%d", *d.Port),
		}
	}
	return nil
}

// waitTimeout bounds `up --wait`, in seconds, image build excluded.
// Compose otherwise waits forever for a container that keeps restarting,
// and the challenges after it never deploy.
const waitTimeout = "180"

// UpArgs renders the docker CLI args for `docker compose up`. --wait
// blocks until every service is healthy (or running, if it declares no
// healthcheck), so a crashing container fails the deploy instead of
// being reported as deployed.
func UpArgs(u Unit) []string {
	args := []string{"compose", "-p", u.ProjectName, "-f", u.ComposeFile, "up", "-d", "--wait", "--wait-timeout", waitTimeout}
	if u.Build {
		args = append(args, "--build")
	}
	return args
}

// DownArgs renders the docker CLI args for `docker compose down`.
// volumes=true also strips named volumes (-v).
func DownArgs(u Unit, volumes bool) []string {
	args := []string{"compose", "-p", u.ProjectName, "-f", u.ComposeFile, "down"}
	if volumes {
		args = append(args, "-v")
	}
	return args
}

// Runner executes one Unit. Implementations are in runner.go.
type Runner interface {
	Up(ctx context.Context, u Unit) error
	Down(ctx context.Context, u Unit, volumes bool) error
	// Remove force-removes a compose project's containers by project
	// name. It needs no compose file, keeps volumes, and does nothing
	// when the project has no containers.
	Remove(ctx context.Context, project string) error
}

// projectFilter selects a compose project's containers in `docker ps`.
func projectFilter(project string) string {
	return "label=com.docker.compose.project=" + project
}

// removeScript is the shell form of Remove.
func removeScript(project string) string {
	return "ids=$(docker ps -aq --filter " + shellQuote(projectFilter(project)) +
		") && { [ -z \"$ids\" ] || docker rm -f $ids; }"
}

// ApplyUp calls Up on each Unit in order. One broken challenge must not
// keep the rest of the event down, so it goes through the whole plan and
// returns every failure. It stops early only when ctx is canceled.
func ApplyUp(ctx context.Context, r Runner, plan []Unit) error {
	var errs []error
	for _, u := range plan {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if err := r.Up(ctx, u); err != nil {
			errs = append(errs, fmt.Errorf("%s: up failed: %w", u.Challenge, err))
		}
	}
	if len(errs) > 1 {
		errs = append(errs, fmt.Errorf("%d of %d challenges failed to deploy", len(errs), len(plan)))
	}
	return errors.Join(errs...)
}

// ApplyDown calls Down on each Unit in reverse order (last-up-first-down).
// Like ApplyUp it carries on past a failure and returns every error.
func ApplyDown(ctx context.Context, r Runner, plan []Unit, volumes bool) error {
	var errs []error
	for i := len(plan) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		u := plan[i]
		if err := r.Down(ctx, u, volumes); err != nil {
			errs = append(errs, fmt.Errorf("%s: down failed: %w", u.Challenge, err))
		}
	}
	return errors.Join(errs...)
}

func deployMode(cfg *config.Config) string {
	if cfg.Deploy == nil {
		return ""
	}
	return cfg.Deploy.Mode
}

// EnvSlice returns env as KEY=VALUE pairs, sorted by key, suitable for
// passing to exec.Cmd.Env (after appending os.Environ()).
func EnvSlice(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

// CommandPreview renders a human-readable command-line preview for one
// docker compose invocation. Used by --dry-run output and tests.
func CommandPreview(args []string, env map[string]string) string {
	var sb strings.Builder
	for _, kv := range EnvSlice(env) {
		sb.WriteString(kv)
		sb.WriteString(" ")
	}
	sb.WriteString("docker")
	for _, a := range args {
		sb.WriteString(" ")
		sb.WriteString(a)
	}
	return sb.String()
}
