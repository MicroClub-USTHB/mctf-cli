package platform

import (
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
)

func TestResolveScoring_DefaultsStatic100(t *testing.T) {
	got := ResolveScoring(nil, nil)
	want := Scoring{Type: "static", Points: 100}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestResolveScoring_EventDynamicDefaults(t *testing.T) {
	cfg := &config.Config{Event: config.Event{Scoring: &config.Scoring{Type: "dynamic"}}}
	got := ResolveScoring(cfg, nil)
	want := Scoring{Type: "dynamic", Initial: 500, Decay: 10, Minimum: 100}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestResolveScoring_OverrideWins(t *testing.T) {
	cfg := &config.Config{Event: config.Event{Scoring: &config.Scoring{Type: "dynamic", Initial: 400}}}
	got := ResolveScoring(cfg, &challenge.Scoring{Type: "static", Points: 250})
	want := Scoring{Type: "static", Points: 250}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The rules are tested in internal/connection; this pins that sync
// payloads use them.
func TestConnectionInfo(t *testing.T) {
	port := 10500
	c := &challenge.Challenge{
		Archetype: challenge.ArchetypeService,
		Manifest: challenge.Manifest{
			Challenge: challenge.ChallengeBlock{NeedDeploy: true},
			Deploy:    &challenge.DeployBlock{Subdomain: "web1", Port: &port},
		},
	}
	cfg := &config.Config{
		Event:  config.Event{Domain: "mctf.example"},
		Deploy: &config.Deploy{Mode: "docker", Docker: &config.DockerDeploy{Ingress: "traefik"}},
	}
	if got := ConnectionInfo(cfg, c); got != "https://web1.mctf.example" {
		t.Errorf("behind traefik: got %q", got)
	}
	cfg.Deploy.Docker.Ingress = "none"
	if got := ConnectionInfo(cfg, c); got != "http://web1.mctf.example:10500" {
		t.Errorf("direct port: got %q", got)
	}
}

func TestDescriptionWithAuthor(t *testing.T) {
	if got := DescriptionWithAuthor("desc\n\n", "bob"); got != "desc\n\n**Author: bob**" {
		t.Errorf("with author: got %q", got)
	}
	if got := DescriptionWithAuthor("desc\n", ""); got != "desc" {
		t.Errorf("no author: got %q", got)
	}
}
