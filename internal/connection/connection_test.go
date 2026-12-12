package connection

import (
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
)

func TestInfo(t *testing.T) {
	port := func(p int) *int { return &p }
	cfg := func(mode, ingress string) *config.Config {
		return &config.Config{
			Event:  config.Event{Domain: "ctf.example"},
			Deploy: &config.Deploy{Mode: mode, Docker: &config.DockerDeploy{Ingress: ingress}},
		}
	}
	service := func(d challenge.DeployBlock) *challenge.Challenge {
		return &challenge.Challenge{
			Archetype: challenge.ArchetypeService,
			Manifest:  challenge.Manifest{Challenge: challenge.ChallengeBlock{NeedDeploy: true}, Deploy: &d},
		}
	}
	instanced := &challenge.Challenge{
		Archetype: challenge.ArchetypeInstanced,
		Manifest:  challenge.Manifest{Challenge: challenge.ChallengeBlock{NeedDeploy: true}, Deploy: &challenge.DeployBlock{}},
	}
	web := service(challenge.DeployBlock{Subdomain: "web1", Port: port(10500)})

	cases := []struct {
		name string
		cfg  *config.Config
		c    *challenge.Challenge
		want string
	}{
		{"static", cfg("docker", "none"), &challenge.Challenge{Archetype: challenge.ArchetypeStatic}, ""},
		// The published port serves plain HTTP: https://host:port never worked.
		{"direct port is plain http", cfg("docker", "none"), web, "http://web1.ctf.example:10500"},
		{"traefik docker", cfg("docker", "traefik"), web, "https://web1.ctf.example"},
		{"traefik ssh", cfg("ssh", "traefik"), web, "https://web1.ctf.example"},
		{"traefik no_ssl", cfg("docker", "traefik"), service(challenge.DeployBlock{Subdomain: "web1", Port: port(10500), NoSSL: true}), "http://web1.ctf.example"},
		{"kubernetes ingress", cfg("kubernetes", ""), web, "https://web1.ctf.example"},
		{"no port, no ingress", cfg("docker", "none"), service(challenge.DeployBlock{Subdomain: "web1"}), ""},
		{"tcp", cfg("docker", "traefik"), service(challenge.DeployBlock{Subdomain: "pwn1", TCP: true, Port: port(13000)}), "nc pwn1.ctf.example 13000"},
		{"tcp no port", cfg("docker", "none"), service(challenge.DeployBlock{Subdomain: "pwn1", TCP: true}), ""},
		{"no subdomain", cfg("docker", "traefik"), service(challenge.DeployBlock{Port: port(10500)}), ""},
		{"instanced from domain", cfg("docker", "none"), instanced, "https://instancer.ctf.example"},
		// Traefik answers for *.<domain> without a route to the instancer.
		{"instanced, no default behind traefik", cfg("docker", "traefik"), instanced, ""},
		{"instanced explicit url", &config.Config{Instancer: &config.Instancer{URL: "https://inst.example"}}, instanced, "https://inst.example"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Info(tc.cfg, tc.c); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
