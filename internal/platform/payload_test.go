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

func TestDescription(t *testing.T) {
	c := &challenge.Challenge{}
	c.Manifest.Challenge.Description = "desc\n\n"
	if got := Description(c); got != "desc" {
		t.Errorf("got %q", got)
	}
	c.Manifest.Challenge.Author = "bob"
	c.Manifest.Challenge.Links = []string{"https://a.example/x"}
	want := "desc\n\n**Links:**\n\n- <https://a.example/x>\n\n**Author: bob**"
	if got := Description(c); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHidden(t *testing.T) {
	one := 1
	c := &challenge.Challenge{}
	c.Manifest.Challenge.Wave = 2
	if Hidden(&config.Config{}, c) {
		t.Error("no current_wave: every wave is visible")
	}
	if !Hidden(&config.Config{Event: config.Event{CurrentWave: &one}}, c) {
		t.Error("wave 2 must be hidden while current_wave is 1")
	}
	c.Manifest.Challenge.Wave = 1
	if Hidden(&config.Config{Event: config.Event{CurrentWave: &one}}, c) {
		t.Error("wave 1 is released")
	}
	if !Hidden(&config.Config{Event: config.Event{HideAll: true}}, c) {
		t.Error("current_wave: null hides everything")
	}
	c.Manifest.Challenge.ForceHidden = true
	if !Hidden(nil, c) {
		t.Error("force_hidden always hides")
	}
}
