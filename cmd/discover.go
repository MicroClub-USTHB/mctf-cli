package cmd

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/validate"
)

// selected reports whether c passes the --category / --slug filters.
func selected(c *challenge.Challenge, cat, slug string) bool {
	return (cat == "" || c.CategoryDir == cat) && (slug == "" || c.Slug == slug)
}

// splitBroken separates the challenges whose manifest loaded from an
// error naming the selected ones whose manifest did not.
func splitBroken(challs []*challenge.Challenge, loadErrs map[string]error, cat, slug string) ([]*challenge.Challenge, error) {
	ok := make([]*challenge.Challenge, 0, len(challs))
	var broken []string
	for _, c := range challs {
		err, bad := loadErrs[c.ManifestPath()]
		if !bad {
			ok = append(ok, c)
			continue
		}
		if selected(c, cat, slug) {
			broken = append(broken, fmt.Sprintf("  %s/%s: %v", c.CategoryDir, c.Slug, err))
		}
	}
	if len(broken) == 0 {
		return ok, nil
	}
	sort.Strings(broken)
	return ok, errors.New("invalid challenge manifest(s):\n" + strings.Join(broken, "\n"))
}

// discoverStrict loads the challenges for a command that acts on them.
// A selected challenge whose manifest does not load is an error: leaving
// it out silently would report success for a challenge that is missing.
func discoverStrict(dir string, cfg *config.Config, cat, slug string) ([]*challenge.Challenge, error) {
	challs, loadErrs, err := challenge.Discover(dir, cfg.ChallengesDir)
	if err != nil {
		return nil, err
	}
	challs, err = splitBroken(challs, loadErrs, cat, slug)
	if err != nil {
		return nil, fmt.Errorf("%w\nfix them (see `mctf validate`) and retry", err)
	}
	return challs, nil
}

// discoverLenient loads the challenges for a command that only reports,
// or that must keep working on a partly broken repo such as `mctf down`.
// Broken manifests are skipped with a warning on stderr.
func discoverLenient(dir string, cfg *config.Config) ([]*challenge.Challenge, error) {
	challs, loadErrs, err := challenge.Discover(dir, cfg.ChallengesDir)
	if err != nil {
		return nil, err
	}
	challs, broken := splitBroken(challs, loadErrs, "", "")
	if broken != nil {
		fmt.Fprintf(os.Stderr, "warning: skipping %v\n", broken)
	}
	return challs, nil
}

// checkBeforeDeploy runs `mctf validate` and fails when a selected
// challenge has an error, so a deploy never ships a challenge that the
// spec rejects (a flag baked into an image, a port collision, ...).
func checkBeforeDeploy(dir string, cfg *config.Config, cat, slug string) error {
	challs, loadErrs, err := challenge.Discover(dir, cfg.ChallengesDir)
	if err != nil {
		return err
	}
	report := validate.Run(cfg, dir, challs, loadErrs)

	prefixes := []string{}
	for _, c := range challs {
		// Static challenges are not deployed, so their errors don't matter
		// here. A manifest that failed to load has no archetype.
		if selected(c, cat, slug) && c.Archetype != challenge.ArchetypeStatic {
			prefixes = append(prefixes, c.CategoryDir+"/"+c.Slug+"/")
		}
	}
	var bad []string
	for _, i := range report.Issues {
		if i.Severity != validate.SeverityError {
			continue
		}
		for _, p := range prefixes {
			if strings.Contains("/"+strings.ReplaceAll(i.File, "\\", "/"), "/"+p) {
				bad = append(bad, fmt.Sprintf("  [%s] %s: %s", i.Rule, i.File, i.Message))
				break
			}
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("validation failed, nothing was deployed:\n%s\nfix them, or pass --skip-validation to deploy anyway", strings.Join(bad, "\n"))
}
