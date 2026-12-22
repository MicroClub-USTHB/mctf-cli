package platform

import (
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/connection"
)

// Scoring is the effective scoring for one challenge. Static scoring
// sets Points; dynamic scoring sets Initial, Decay and Minimum.
type Scoring struct {
	Type    string
	Points  int
	Initial int
	Decay   int
	Minimum int
}

// ResolveScoring picks per-challenge scoring or falls back to the event
// default, or to a static-100pt default. Mirrors generate.resolveScoring.
func ResolveScoring(cfg *config.Config, override *challenge.Scoring) Scoring {
	if override != nil && override.Type != "" {
		return scoringFrom(override.Type, override.Points, override.Initial, override.Decay, override.Minimum)
	}
	if cfg != nil && cfg.Event.Scoring != nil {
		s := cfg.Event.Scoring
		return scoringFrom(s.Type, s.Points, s.Initial, s.Decay, s.Minimum)
	}
	return Scoring{Type: "static", Points: 100}
}

func scoringFrom(t string, points, initial, decay, minimum int) Scoring {
	if t == "static" {
		if points == 0 {
			points = 100
		}
		return Scoring{Type: "static", Points: points}
	}
	if initial == 0 {
		initial = 500
	}
	if decay == 0 {
		decay = 10
	}
	if minimum == 0 {
		minimum = 100
	}
	return Scoring{Type: "dynamic", Initial: initial, Decay: decay, Minimum: minimum}
}

// Description is the challenge text shown to players: the manifest's
// description, its links as a Markdown list, and the author line. The
// generated CTFd manifest and every platform target use it.
func Description(c *challenge.Challenge) string {
	m := c.Manifest.Challenge
	desc := strings.TrimRight(m.Description, "\n")
	if len(m.Links) > 0 {
		desc += "\n\n**Links:**\n"
		for _, l := range m.Links {
			desc += "\n- <" + l + ">"
		}
	}
	if m.Author != "" {
		desc += "\n\n**Author: " + m.Author + "**"
	}
	return desc
}

// Hidden reports whether players must not see the challenge yet: it is
// force_hidden, or its wave is after event.current_wave.
func Hidden(cfg *config.Config, c *challenge.Challenge) bool {
	m := c.Manifest.Challenge
	return m.ForceHidden || (cfg != nil && !cfg.Event.WaveReleased(m.Wave))
}

// ConnectionInfo is the URL shown to players alongside the description.
// For instanced challenges it's the instancer URL; for service it's
// the public ingress URL; for static it's empty.
func ConnectionInfo(cfg *config.Config, c *challenge.Challenge) string {
	return connection.Info(cfg, c)
}
