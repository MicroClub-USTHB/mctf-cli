// Package build plans and executes container image builds for the
// deployable challenges in an event repo.
//
// Plan() is a pure function that returns ImageSpec entries for every
// challenge that requires a build. Apply() walks the plan with a
// caller-supplied Runner; the Docker implementation lives next door in
// runner.go but tests can substitute a fake.
package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	mctfgit "github.com/MicroClub-USTHB/mctf-cli/internal/git"
)

// ImageSpec is what the builder needs to produce one image.
type ImageSpec struct {
	Challenge  string // <category>/<slug>
	Category   string
	Slug       string
	Context    string            // absolute path to challenge/ folder
	Dockerfile string            // absolute path
	Tags       []string          // primary then :latest
	Labels     map[string]string // OCI labels stamped on the image
	Target     string            // build stage, from the compose file
	Args       []string          // build args, from the compose file
	// FlagValues are the manifest-declared flag values for this
	// challenge — used by the post-build leak scan. Empty for static
	// challenges (which never produce an image anyway).
	FlagValues []string
}

// Options narrows or alters the plan.
type Options struct {
	// CategoryFilter, if set, limits the plan to challenges whose
	// category equals this value.
	CategoryFilter string
	// SlugFilter, if set, limits the plan to a single challenge slug.
	SlugFilter string
	// SHA is stamped into the primary image tag. Callers usually
	// supply git rev-parse --short HEAD; if empty, "dev" is used.
	SHA string
	// NoCache passes --no-cache to docker.
	NoCache bool
	// Push pushes both tags after a successful build.
	Push bool
}

// ImageRef builds a canonical lowercase OCI image reference: [registry/]event-category-slug[:tag].
// Tag defaults to "latest" if empty.
func ImageRef(registry, eventSlug, category, slug, tag string) string {
	if tag == "" {
		tag = "latest"
	}
	var repo string
	if category == "" && slug == "" {
		repo = strings.ToLower(eventSlug)
	} else {
		repo = strings.ToLower(fmt.Sprintf("%s-%s-%s", eventSlug, category, slug))
	}
	reg := strings.TrimRight(strings.ToLower(registry), "/")
	if reg == "" {
		return fmt.Sprintf("%s:%s", repo, tag)
	}
	return fmt.Sprintf("%s/%s:%s", reg, repo, tag)
}

// Plan walks challs and produces an ImageSpec for each deployable one
// after applying filters. The result is sorted by Challenge for stable
// output.
func Plan(cfg *config.Config, eventRoot string, challs []*challenge.Challenge, opts Options) ([]ImageSpec, error) {
	if cfg == nil {
		return nil, fmt.Errorf("nil config")
	}
	registry := ""
	if cfg.Registry != nil {
		registry = strings.TrimRight(cfg.Registry.URL, "/")
	}
	if registry == "" {
		return nil, fmt.Errorf("registry.url not set in mctf.config.yml — required for build")
	}
	sha := opts.SHA
	if sha == "" {
		sha = "dev"
	}

	var out []ImageSpec
	for _, c := range challs {
		if !c.Manifest.Challenge.NeedDeploy {
			continue
		}
		if opts.CategoryFilter != "" && c.CategoryDir != opts.CategoryFilter {
			continue
		}
		if opts.SlugFilter != "" && c.Slug != opts.SlugFilter {
			continue
		}
		builds, err := challengeBuilds(c)
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", c.CategoryDir, c.Slug, err)
		}
		flagVals := make([]string, 0, len(c.Manifest.Challenge.Flags))
		for _, f := range c.Manifest.Challenge.Flags {
			if f.Flag != "" {
				flagVals = append(flagVals, f.Flag)
			}
		}
		for _, b := range builds {
			name := ServiceSlug(c.Slug, b.Suffix)
			out = append(out, ImageSpec{
				Challenge:  c.CategoryDir + "/" + c.Slug,
				Category:   c.CategoryDir,
				Slug:       c.Slug,
				Context:    b.Context,
				Dockerfile: b.Dockerfile,
				Target:     b.Target,
				Args:       b.Args,
				Tags: []string{
					ImageRef(registry, cfg.Event.Slug, c.CategoryDir, name, sha),
					ImageRef(registry, cfg.Event.Slug, c.CategoryDir, name, "latest"),
				},
				Labels: map[string]string{
					"mctf.event":     cfg.Event.Slug,
					"mctf.category":  c.CategoryDir,
					"mctf.challenge": c.Slug,
					"mctf.archetype": string(c.Archetype),
				},
				FlagValues: flagVals,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Challenge < out[j].Challenge })
	// Two challenges can only collide through a service suffix, e.g.
	// web/shop's "db" service and a challenge named web/shop-db.
	owner := map[string]string{}
	for _, s := range out {
		if other, dup := owner[s.Tags[0]]; dup {
			return nil, fmt.Errorf("%s and %s both build image %s, rename one", other, s.Challenge, s.Tags[0])
		}
		owner[s.Tags[0]] = s.Challenge
	}
	return out, nil
}

// ServiceSlug is the slug part of an image name: the challenge slug,
// plus the compose service for every image but the main one.
func ServiceSlug(slug, suffix string) string {
	if suffix == "" {
		return slug
	}
	return slug + "-" + suffix
}

// challengeBuilds lists the images to build for one challenge: those of
// its compose file, or challenge/Dockerfile when no service builds.
func challengeBuilds(c *challenge.Challenge) ([]challenge.ComposeBuild, error) {
	if c.HasCompose() {
		builds, err := challenge.ReadComposeBuilds(filepath.Join(c.ChallengeDir, "docker-compose.yml"))
		if err != nil {
			return nil, err
		}
		for _, b := range builds {
			if _, err := os.Stat(b.Dockerfile); err != nil {
				return nil, fmt.Errorf("compose service %s: %w", b.Services[0], err)
			}
		}
		if len(builds) > 0 {
			return builds, nil
		}
	}
	if !c.HasDockerfile() {
		return nil, fmt.Errorf("need_deploy=true but challenge/Dockerfile is missing")
	}
	dir, err := filepath.Abs(c.ChallengeDir)
	if err != nil {
		return nil, err
	}
	return []challenge.ComposeBuild{{Context: dir, Dockerfile: filepath.Join(dir, "Dockerfile")}}, nil
}

// Runner executes one build. Returns the command stdout/stderr only on
// failure; success returns nil with no output (callers stream output
// directly through stdout/stderr).
type Runner interface {
	Build(ctx context.Context, spec ImageSpec, opts Options) error
	Push(ctx context.Context, spec ImageSpec, opts Options) error
}

// Apply runs the plan in order with the given Runner. Stops on the first
// error and returns it; the caller decides how to surface partial state.
func Apply(ctx context.Context, r Runner, plan []ImageSpec, opts Options) error {
	for _, spec := range plan {
		if err := r.Build(ctx, spec, opts); err != nil {
			return fmt.Errorf("%s: build failed: %w", spec.Challenge, err)
		}
	}
	if opts.Push {
		return ApplyPush(ctx, r, plan, opts)
	}
	return nil
}

// ApplyPush pushes the built images for every spec in plan.
func ApplyPush(ctx context.Context, r Runner, plan []ImageSpec, opts Options) error {
	for _, spec := range plan {
		if err := r.Push(ctx, spec, opts); err != nil {
			return fmt.Errorf("%s: push failed: %w", spec.Challenge, err)
		}
	}
	return nil
}

// BuildArgs renders the docker CLI args for one ImageSpec. Pure
// function — no exec — so tests can pin the command shape.
func BuildArgs(spec ImageSpec, opts Options) []string {
	args := []string{"build"}
	if opts.NoCache {
		args = append(args, "--no-cache")
	}
	for _, tag := range spec.Tags {
		args = append(args, "-t", tag)
	}
	keys := make([]string, 0, len(spec.Labels))
	for k := range spec.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", fmt.Sprintf("%s=%s", k, spec.Labels[k]))
	}
	if spec.Target != "" {
		args = append(args, "--target", spec.Target)
	}
	for _, a := range spec.Args {
		args = append(args, "--build-arg", a)
	}
	args = append(args, "-f", spec.Dockerfile, spec.Context)
	return args
}

// PushArgs renders the docker CLI args for one push (one per tag).
func PushArgs(tag string) []string {
	return []string{"push", tag}
}

// GitSHA returns the short HEAD sha of the repo at dir, or "" if dir
// isn't a git repo or git isn't installed.
func GitSHA(dir string) string {
	sha, _ := mctfgit.GetSHA(dir, "HEAD")
	return sha
}
