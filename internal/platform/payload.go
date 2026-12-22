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

// DescriptionWithAuthor matches the CTFd-manifest generator output so
// the description sent over the wire equals what `mctf generate`
// would have written.
func DescriptionWithAuthor(desc, author string) string {
	desc = strings.TrimRight(desc, "\n")
	if author == "" {
		return desc
	}
	return desc + "\n\n**Author: " + author + "**"
}

// ConnectionInfo is the URL shown to players alongside the description.
// For instanced challenges it's the instancer URL; for service it's
// the public ingress URL; for static it's empty.
func ConnectionInfo(cfg *config.Config, c *challenge.Challenge) string {
	return connection.Info(cfg, c)
}
