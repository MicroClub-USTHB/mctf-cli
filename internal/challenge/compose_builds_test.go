package challenge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readBuilds(t *testing.T, body string) (string, []ComposeBuild, error) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := ReadComposeBuilds(p)
	return dir, b, err
}

func TestReadComposeBuilds_MainImageThenOthers(t *testing.T) {
	dir, got, err := readBuilds(t, `services:
  nginx:
    build: ./nginx
  renderer:
    build: .
  worker:
    build: { context: ., target: worker, args: { A: 1, B: } }
  twin:
    build: { context: . }
  db:
    image: postgres:16
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("builds = %+v, want 3", got)
	}
	if got[0].Suffix != "" || strings.Join(got[0].Services, ",") != "renderer,twin" || got[0].Context != dir {
		t.Errorf("main = %+v", got[0])
	}
	for _, b := range got[1:] {
		switch b.Suffix {
		case "nginx":
			if b.Dockerfile != filepath.Join(dir, "nginx", "Dockerfile") {
				t.Errorf("nginx = %+v", b)
			}
		case "worker":
			if b.Target != "worker" || strings.Join(b.Args, ",") != "A=1,B" {
				t.Errorf("worker = %+v", b)
			}
		default:
			t.Errorf("unexpected %+v", b)
		}
	}
}

func TestReadComposeBuilds_SingleBuildKeepsPlainName(t *testing.T) {
	_, got, err := readBuilds(t, "services:\n  app:\n    build: ./src\n")
	if err != nil || len(got) != 1 || got[0].Suffix != "" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestReadComposeBuilds_AmbiguousNames(t *testing.T) {
	_, _, err := readBuilds(t, "services:\n  a_b:\n    build: ./x\n  a-b:\n    build: ./y\n  app:\n    build: .\n")
	if err == nil {
		t.Error("a_b and a-b map to the same image name and must be rejected")
	}
}
