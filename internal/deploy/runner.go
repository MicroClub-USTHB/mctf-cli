package deploy

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// DockerRunner shells out to `docker compose`.
type DockerRunner struct {
	Stdout io.Writer
	Stderr io.Writer
}

// NewDockerRunner returns a runner that streams output to stdout/stderr.
func NewDockerRunner() *DockerRunner {
	return &DockerRunner{Stdout: os.Stdout, Stderr: os.Stderr}
}

// Up runs `docker compose up -d` for the unit, then its healthcheck.
func (d *DockerRunner) Up(ctx context.Context, u Unit) error {
	cmd := exec.CommandContext(ctx, "docker", UpArgs(u)...)
	cmd.Dir = u.Cwd
	cmd.Stdout = d.Stdout
	cmd.Stderr = d.Stderr
	cmd.Env = mergeEnv(u.Env)
	if err := cmd.Run(); err != nil {
		return err
	}
	return probeLocal(ctx, u)
}

// Down runs `docker compose down` for the unit. volumes=true strips
// named volumes too.
func (d *DockerRunner) Down(ctx context.Context, u Unit, volumes bool) error {
	cmd := exec.CommandContext(ctx, "docker", DownArgs(u, volumes)...)
	cmd.Dir = u.Cwd
	cmd.Stdout = d.Stdout
	cmd.Stderr = d.Stderr
	cmd.Env = mergeEnv(u.Env)
	return cmd.Run()
}

// Remove force-removes the project's containers, if it has any.
func (d *DockerRunner) Remove(ctx context.Context, project string) error {
	list := exec.CommandContext(ctx, "docker", "ps", "-aq", "--filter", projectFilter(project))
	list.Stderr = d.Stderr
	out, err := list.Output()
	if err != nil {
		return fmt.Errorf("list containers of %s: %w", project, err)
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil
	}
	rm := exec.CommandContext(ctx, "docker", append([]string{"rm", "-f"}, ids...)...)
	rm.Stdout = d.Stdout
	rm.Stderr = d.Stderr
	return rm.Run()
}

func mergeEnv(extra map[string]string) []string {
	env := os.Environ()
	env = append(env, EnvSlice(extra)...)
	return env
}

// DryRunner prints what would be run instead of running it.
type DryRunner struct {
	Stdout io.Writer
}

// NewDryRunner returns a runner that prints to stdout.
func NewDryRunner() *DryRunner { return &DryRunner{Stdout: os.Stdout} }

// Up prints the would-be `docker compose up -d` invocation.
func (d *DryRunner) Up(_ context.Context, u Unit) error {
	fmt.Fprintf(d.Stdout, "(cd %s; %s)\n", u.Cwd, CommandPreview(UpArgs(u), u.Env))
	if t := probeTarget(u); t != "" {
		fmt.Fprintf(d.Stdout, "(wait for %s)\n", t)
	}
	return nil
}

// Down prints the would-be `docker compose down` invocation.
func (d *DryRunner) Down(_ context.Context, u Unit, volumes bool) error {
	fmt.Fprintf(d.Stdout, "(cd %s; %s)\n", u.Cwd, CommandPreview(DownArgs(u, volumes), u.Env))
	return nil
}

// Remove prints the would-be container removal.
func (d *DryRunner) Remove(_ context.Context, project string) error {
	fmt.Fprintf(d.Stdout, "(%s)\n", removeScript(project))
	return nil
}
