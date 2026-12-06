package validate

import (
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

func TestU003_DynamicFlagsIgnored(t *testing.T) {
	c1 := &challenge.Challenge{
		CategoryDir: "web",
		Slug:        "dyn1",
		Manifest: challenge.Manifest{
			Challenge: challenge.ChallengeBlock{
				Name: "dyn1",
				Flags: []challenge.Flag{
					{Dynamic: true, Flag: ""},
				},
			},
		},
	}
	c2 := &challenge.Challenge{
		CategoryDir: "pwn",
		Slug:        "dyn2",
		Manifest: challenge.Manifest{
			Challenge: challenge.ChallengeBlock{
				Name: "dyn2",
				Flags: []challenge.Flag{
					{Dynamic: true, Flag: ""},
				},
			},
		},
	}

	r := &Report{}
	checkUniqueness(r, []*challenge.Challenge{c1, c2})

	if hasRule(r, "U003", SeverityError) {
		t.Fatalf("expected U003 to ignore dynamic flags with empty values, got: %s", r.String())
	}
}

func TestU003_StaticDuplicateFlagDetected(t *testing.T) {
	c1 := &challenge.Challenge{
		CategoryDir: "web",
		Slug:        "static1",
		Manifest: challenge.Manifest{
			Challenge: challenge.ChallengeBlock{
				Name: "static1",
				Flags: []challenge.Flag{
					{Flag: "mctf{duplicate}"},
				},
			},
		},
	}
	c2 := &challenge.Challenge{
		CategoryDir: "crypto",
		Slug:        "static2",
		Manifest: challenge.Manifest{
			Challenge: challenge.ChallengeBlock{
				Name: "static2",
				Flags: []challenge.Flag{
					{Flag: "mctf{duplicate}"},
				},
			},
		},
	}

	r := &Report{}
	checkUniqueness(r, []*challenge.Challenge{c1, c2})

	if !hasRule(r, "U003", SeverityError) {
		t.Fatalf("expected U003 for duplicate static flag, got: %s", r.String())
	}
}

func TestS011_UppercaseSlugsAndCategoriesRejected(t *testing.T) {
	cases := []struct {
		name        string
		category    string
		slug        string
		expectError bool
		errMsgPart  string
	}{
		{
			name:        "slug Tji_karta rejected",
			category:    "crypto",
			slug:        "Tji_karta",
			expectError: true,
			errMsgPart:  "challenge slug \"Tji_karta\" must match ^[a-z0-9_-]+$",
		},
		{
			name:        "slug Memory-Safe rejected",
			category:    "pwn",
			slug:        "Memory-Safe",
			expectError: true,
			errMsgPart:  "challenge slug \"Memory-Safe\" must match ^[a-z0-9_-]+$",
		},
		{
			name:        "category with uppercase Pwn rejected",
			category:    "Pwn",
			slug:        "easy-pwn",
			expectError: true,
			errMsgPart:  "category directory \"Pwn\" must match ^[a-z0-9_-]+$",
		},
		{
			name:        "valid lowercase slug and category allowed",
			category:    "pwn",
			slug:        "memory-safe",
			expectError: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &challenge.Challenge{
				CategoryDir: tc.category,
				Slug:        tc.slug,
				Manifest: challenge.Manifest{
					Challenge: challenge.ChallengeBlock{
						Name:     tc.slug,
						Category: tc.category,
						Wave:     1,
					},
				},
			}
			r := &Report{}
			checkOne(r, nil, nil, c, "")
			hasS011 := hasRule(r, "S011", SeverityError)
			if tc.expectError && !hasS011 {
				t.Fatalf("expected S011 error for %s/%s, got report: %s", tc.category, tc.slug, r.String())
			}
			if !tc.expectError && hasS011 {
				t.Fatalf("unexpected S011 error for %s/%s, got report: %s", tc.category, tc.slug, r.String())
			}
			if tc.expectError && tc.errMsgPart != "" && !strings.Contains(r.String(), tc.errMsgPart) {
				t.Errorf("expected error message to contain %q, got %s", tc.errMsgPart, r.String())
			}
		})
	}
}
