package validate

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

func TestUniqueness_U005(t *testing.T) {
	mk := func(cat, slug, name string, arch challenge.Archetype) *challenge.Challenge {
		return &challenge.Challenge{CategoryDir: cat, Slug: slug, Archetype: arch,
			Manifest: challenge.Manifest{Challenge: challenge.ChallengeBlock{Name: name, Category: cat}}}
	}
	inst, svc := challenge.ArchetypeInstanced, challenge.ArchetypeService
	for _, tt := range []struct {
		name string
		a, b *challenge.Challenge
		want int
	}{
		{"same category and name", mk("web", "a", "X", svc), mk("web", "b", "X", svc), 1},
		{"same name, other category", mk("web", "a", "X", svc), mk("pwn", "b", "X", svc), 0},
		{"same instancer id across categories", mk("web", "a", "My Chall", inst), mk("pwn", "b", "my-chall!", inst), 1},
	} {
		r := &Report{}
		checkUniqueness(r, []*challenge.Challenge{tt.a, tt.b})
		if len(r.Issues) != tt.want {
			t.Errorf("%s: %v", tt.name, r.Issues)
		}
	}
}

func TestInstancedCompose_D010AndPortPattern(t *testing.T) {
	c := &challenge.Challenge{Archetype: challenge.ArchetypeInstanced,
		Manifest: challenge.Manifest{Deploy: &challenge.DeployBlock{DynamicInstances: true}}}
	path := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(path, []byte(`services:
  ok: { ports: ["${PORT_80:-80}:80/tcp"] }
  wrong_port: { ports: ["${PORT_8000:-80}:80"] }
  named: { container_name: x }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	compose, ok := loadCompose(path)
	if !ok {
		t.Fatal("compose not loaded")
	}
	r := &Report{}
	checkComposePorts(r, c, compose, "m")
	got := rulesOf(r)
	slices.Sort(got)
	if !slices.Equal(got, []string{"D003", "D010"}) {
		t.Errorf("rules = %v", got)
	}
}
