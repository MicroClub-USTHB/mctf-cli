package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/deploy"
	"github.com/MicroClub-USTHB/mctf-cli/internal/ingress"
)

type fakeRunner struct {
	ups     []deploy.Unit
	removed []string
	upErr   error
}

func (f *fakeRunner) Up(_ context.Context, u deploy.Unit) error {
	f.ups = append(f.ups, u)
	return f.upErr
}
func (f *fakeRunner) Down(context.Context, deploy.Unit, bool) error { return nil }
func (f *fakeRunner) Remove(_ context.Context, p string) error {
	f.removed = append(f.removed, p)
	return nil
}

func sampleEventCopy(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "event")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "examples", "sample-event"))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func replaceInFile(t *testing.T, path, old, repl string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s does not contain %q", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), old, repl, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A rollback plans from an extracted commit that is deleted on exit, so
// Traefik's bind-mounted files must live under the other root.
func TestIngress_RunsFromPersistentRoot(t *testing.T) {
	event, root := sampleEventCopy(t), t.TempDir()
	p, err := planIngress(event, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(event); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{}
	if err := p.up(context.Background(), r, false); err != nil {
		t.Fatal(err)
	}
	if len(r.ups) != 1 {
		t.Fatalf("ups = %+v", r.ups)
	}
	u := r.ups[0]
	if want := filepath.Join(root, ingress.Dir); u.Cwd != want || !u.Wait {
		t.Errorf("Cwd = %q (want %q), Wait = %v", u.Cwd, want, u.Wait)
	}
	for _, f := range []string{"traefik.yml", "docker-compose.yml", filepath.Join("dynamic", "dynamic.yml")} {
		if _, err := os.Stat(filepath.Join(u.Cwd, f)); err != nil {
			t.Error(err)
		}
	}
}

func TestIngress_DryRunWritesNothingAndUpErrorIsExplained(t *testing.T) {
	root := t.TempDir()
	p, err := planIngress(sampleEventCopy(t), root)
	if err != nil {
		t.Fatal(err)
	}
	err = p.up(context.Background(), &fakeRunner{upErr: errors.New("unhealthy")}, true)
	if err == nil || !strings.Contains(err.Error(), "ports 80 and 443") {
		t.Errorf("err = %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("dry run wrote %v", entries)
	}
}

func TestIngress_BadServiceFailsAtPlanning(t *testing.T) {
	event := sampleEventCopy(t)
	replaceInFile(t, filepath.Join(event, "mctf.config.yml"), `domain: "ctf.example.com"`, `domain: ""`)
	if _, err := planIngress(event, t.TempDir()); err == nil || !strings.Contains(err.Error(), "event.domain") {
		t.Errorf("err = %v", err)
	}
}

func TestIngress_OffIsRemovable(t *testing.T) {
	event := sampleEventCopy(t)
	replaceInFile(t, filepath.Join(event, "mctf.config.yml"), "ingress: traefik", "ingress: none")
	p, err := planIngress(event, event)
	if err != nil {
		t.Fatal(err)
	}
	if p.files != nil {
		t.Error("want no files when ingress is off")
	}
	r := &fakeRunner{}
	if err := p.remove(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if len(r.removed) != 1 || r.removed[0] != "mctf-sample-event-ingress" {
		t.Errorf("removed = %v", r.removed)
	}
}
