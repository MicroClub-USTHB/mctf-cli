package generate

import (
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

func TestInstanceID(t *testing.T) {
	for name, want := range map[string]string{
		"SQL Injection":           "sql-injection",
		"What's up?":              "what-s-up",
		"my_chall":                "my-chall",
		"مرحبا":                   "the-slug",
		strings.Repeat("ab ", 30): strings.TrimRight(strings.Repeat("ab-", 15), "-"),
	} {
		c := &challenge.Challenge{Slug: "the_slug", Manifest: challenge.Manifest{Challenge: challenge.ChallengeBlock{Name: name}}}
		if got := InstanceID(c); got != want {
			t.Errorf("InstanceID(%q) = %q, want %q", name, got, want)
		}
	}
}
