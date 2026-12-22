package validate

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/generate"
)

var slugCharsetRe = regexp.MustCompile(`^[a-z0-9_-]+$`)

// Run runs every cross-cutting check from docs/spec/validation.md against
// the discovered challenges and the loaded event config.
//
// Schema-level errors (S001..S010, A001..A005) are reported by the loaders
// in internal/{config,challenge}; loadErrs threads those through here so
// the user sees them in one report.
func Run(cfg *config.Config, eventRoot string, challs []*challenge.Challenge, loadErrs map[string]error) *Report {
	r := &Report{}
	for path, err := range loadErrs {
		r.Errorf("S002", path, "manifest failed schema validation:\n%s", err)
	}
	cats := ResolveCategories(cfg)
	for _, c := range challs {
		if c.Manifest.Challenge.Name == "" {
			// Manifest didn't load — already reported via loadErrs.
			continue
		}
		checkOne(r, cfg, cats, c, eventRoot)
	}
	checkUniqueness(r, challs)
	checkKubernetes(r, cfg, eventRoot, challs)
	return r
}

// assetMentionRe matches `filename.ext` or [text](filename.ext) in markdown
// descriptions. The `.ext` requirement is what keeps inline code like
// `whoami` or `mctf{flag}` from being treated as asset references.
// Group 1: backtick-delimited filename, Group 2: markdown link URL.
var assetMentionRe = regexp.MustCompile("`([^`\\s]+\\.[a-zA-Z0-9]+)`|\\]\\(([^)\\s]+\\.[a-zA-Z0-9]+)\\)")

// mutableStateRe matches keywords that suggest a challenge has mutable state (DB, sessions, etc.)
var mutableStateRe = regexp.MustCompile(`(?i)\b(database|sql|login|register|account|session|admin|password)\b`)

// rateLimitRe matches keywords related to rate-limiting or proof-of-work.
// Use word boundary \b for "pow" to avoid matching "power", "powerful", etc.
var rateLimitRe = regexp.MustCompile(`(?i)(rate[ -]?limit|\bpow\b|proof[ -]of[ -]work|captcha|\d+\s*s(ecs?|econds)?|time.{0,2}delay)`)

// checkOne runs the per-challenge rules (those that don't need event-wide context).
func checkOne(r *Report, cfg *config.Config, cats map[string]CategoryInfo, c *challenge.Challenge, eventRoot string) {
	m := c.Manifest
	manifestPath := relTo(eventRoot, c.ManifestPath())

	// S003 — category dir match
	if m.Challenge.Category != c.CategoryDir {
		r.Errorf("S003", manifestPath,
			"category %q does not match parent directory %q", m.Challenge.Category, c.CategoryDir)
	}

	// S004 — category in active catalog
	cat, known := cats[m.Challenge.Category]
	if !known {
		r.Errorf("S004", manifestPath,
			"category %q is not in the active catalog (core + extended + custom)", m.Challenge.Category)
	}

	// S008 — flag prefix
	prefix := "mctf"
	if cfg != nil && cfg.Event.FlagPrefix != "" {
		prefix = cfg.Event.FlagPrefix
	}
	flagRe := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `\{[^}]+\}$`)
	for i, f := range m.Challenge.Flags {
		if f.Dynamic {
			continue // S008 doesn't apply to dynamic flags
		}
		if !flagRe.MatchString(f.Flag) {
			r.Errorf("S008", manifestPath,
				"flags[%d].flag %q does not match the event flag prefix %q",
				i, f.Flag, prefix+"{...}")
		}
	}

	// S010 — wave bounds
	wmax := 3
	if cfg != nil && cfg.Event.WavesNumber > 0 {
		wmax = cfg.Event.WavesNumber
	}
	if m.Challenge.Wave < 1 || m.Challenge.Wave > wmax {
		r.Errorf("S010", manifestPath,
			"wave %d outside event range 1..%d", m.Challenge.Wave, wmax)
	}

	// S011 — directory name charset (must be lowercase alphanumeric, dashes, or underscores)
	if !slugCharsetRe.MatchString(c.CategoryDir) {
		r.Errorf("S011", manifestPath, "category directory %q must match ^[a-z0-9_-]+$ (lowercase only)", c.CategoryDir)
	}
	if !slugCharsetRe.MatchString(c.Slug) {
		r.Errorf("S011", manifestPath, "challenge slug %q must match ^[a-z0-9_-]+$ (lowercase only)", c.Slug)
	}

	// W005 — slug-vs-name case mismatch
	if challenge.SlugFromName(m.Challenge.Name) != strings.ToLower(c.Slug) {
		r.Warnf("W005", manifestPath,
			"directory %q does not match name %q (case/punctuation diff)", c.Slug, m.Challenge.Name)
	}

	archetype := challenge.DeriveArchetype(m)
	deployable := known && cat.Deployable

	// A001 — need_deploy=true requires deploy block (already enforced by schema's allOf,
	// but a friendlier rule code helps if someone ever bypasses schema).
	if m.Challenge.NeedDeploy && m.Deploy == nil {
		r.Errorf("A001", manifestPath, "need_deploy is true but no deploy block declared")
	}

	// A006 — deployable category needs Dockerfile + compose
	if archetype != challenge.ArchetypeStatic {
		if !c.HasDockerfile() {
			r.Errorf("A006", manifestPath, "deployable challenge missing challenge/Dockerfile")
		}
		if !c.HasCompose() {
			r.Errorf("A006", manifestPath, "deployable challenge missing challenge/docker-compose.yml")
		}
	}
	if deployable && !m.Challenge.NeedDeploy {
		r.Warnf("W001", manifestPath,
			"category %q is typically deployable but need_deploy is false", m.Challenge.Category)
	}

	// SOL001 — solution/writeup.md required and non-empty
	if !c.HasWriteup() {
		r.Errorf("SOL001", relTo(eventRoot, filepath.Join(c.SolutionDir, "writeup.md")),
			"missing or empty solution/writeup.md")
	}

	// D006 — service-archetype port within category range
	if archetype == challenge.ArchetypeService && m.Deploy != nil && m.Deploy.Port != nil && known && !cat.Range.Empty() {
		if !cat.Range.Contains(*m.Deploy.Port) {
			r.Warnf("D006", manifestPath,
				"deploy.port %d outside %s range %d-%d (use a port in the category slice)",
				*m.Deploy.Port, m.Challenge.Category, cat.Range.Min, cat.Range.Max)
		}
	}

	// D004 — instanced archetype needs a healthcheck
	if archetype == challenge.ArchetypeInstanced {
		hasHC := (m.Deploy != nil && m.Deploy.Healthcheck != nil) || hasDockerfileHealthcheck(c.ChallengeDir)
		if !hasHC {
			r.Errorf("D004", manifestPath,
				"instanced challenge has no healthcheck (set deploy.healthcheck or add a HEALTHCHECK to the Dockerfile)")
		}
	}

	// D005 — instanced archetype needs CPU and memory limits
	if archetype == challenge.ArchetypeInstanced {
		if m.Deploy == nil || m.Deploy.Resources == nil || m.Deploy.Resources.CPU == "" || m.Deploy.Resources.Memory == "" {
			r.Warnf("D005", manifestPath,
				"instanced challenge should declare deploy.resources.cpu and deploy.resources.memory")
		}
	}

	// W004 — static archetype with empty assets/.
	// `.gitkeep` is treated as an "intentionally empty" opt-out signal:
	// the author has explicitly committed the dir as empty (probably a
	// no-assets challenge by design), so don't nag.
	if archetype == challenge.ArchetypeStatic {
		if isEmptyDir(c.AssetsDir) && !hasGitkeep(c.AssetsDir) {
			r.Warnf("W004", relTo(eventRoot, c.AssetsDir),
				"static challenge has no assets/ — what do players download? (commit a `.gitkeep` to silence)")
		}
	}

	// W013 — platforms take a flat list of files, so a subdirectory of
	// assets/ never reaches the players.
	entries, _ := os.ReadDir(c.AssetsDir)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !isEmptyDir(filepath.Join(c.AssetsDir, e.Name())) {
			r.Warnf("W013", relTo(eventRoot, filepath.Join(c.AssetsDir, e.Name())),
				"subdirectories of assets/ are not uploaded — move the files up or ship an archive")
		}
	}

	// W012 — schema field omitted from manifest (defaults to 1).
	if c.SchemaOmitted {
		r.Warnf("W012", manifestPath,
			"manifest has no top-level `schema:` field — defaulting to 1; set it explicitly to future-proof against schema changes")
	}

	// I001 — category-typical sub-tag missing.
	if subs, ok := categorySubTags[m.Challenge.Category]; ok {
		hasSub := false
		for _, t := range m.Challenge.Tags {
			for _, s := range subs {
				if strings.EqualFold(t, s) {
					hasSub = true
					break
				}
			}
			if hasSub {
				break
			}
		}
		if !hasSub {
			r.Infof("I001", manifestPath,
				"no category-typical sub-tag for %s (suggested: %s)",
				m.Challenge.Category, strings.Join(subs, ", "))
		}
	}

	// SEC001 — image-leak guard: static flag value found in challenge/src/.
	// A static challenge has no image to leak it.
	for _, f := range m.Challenge.Flags {
		if f.Flag == "" || archetype == challenge.ArchetypeStatic {
			continue
		}
		if hits := scanForFlag(filepath.Join(c.ChallengeDir, "src"), f.Flag); len(hits) > 0 {
			for _, hit := range hits {
				r.Errorf("SEC001", relTo(eventRoot, hit),
					"static flag value found in source — bake it into flag.txt or load via env to avoid image-layer leak")
			}
		}
	}

	// SEC002–004, W006: privileged-mode policy, dangerous capabilities,
	// pwn/jailbreak non-root user, asset-size limits.
	SecurityChecks(r, cfg, c, eventRoot)

	// W010 — description length sanity. CTFd's challenge description
	// column tolerates ~4000 chars before truncating; long descriptions
	// also hurt readability on the platform UI. Warn well below that.
	if n := len(m.Challenge.Description); n > 4000 {
		r.Errorf("W010", manifestPath,
			"description is %d chars — CTFd truncates near 4000", n)
	} else if n > 1500 {
		r.Warnf("W010", manifestPath,
			"description is %d chars — consider trimming for UX (hard cap at 4000)", n)
	}

	// W011 — asset filename referenced in description but missing from assets/
	matches := assetMentionRe.FindAllStringSubmatch(m.Challenge.Description, -1)
	if len(matches) > 0 {
		assetsOnDisk := make(map[string]bool)
		// Walk recursively through assets/ to collect all file basenames
		_ = filepath.WalkDir(c.AssetsDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			assetsOnDisk[d.Name()] = true
			return nil
		})

		for _, match := range matches {
			fileName := match[1]
			if fileName == "" {
				fileName = match[2]
			}
			// Skip URLs and absolute paths — markdown links to external
			// research pages, not handout references.
			if strings.Contains(fileName, "://") || strings.HasPrefix(fileName, "/") ||
				strings.HasPrefix(fileName, "mailto:") {
				continue
			}
			fileName = filepath.Base(fileName)
			if fileName != "" && !assetsOnDisk[fileName] {
				r.Warnf("W011", manifestPath,
					"asset %q referenced in description but missing from %s",
					fileName, relTo(eventRoot, c.AssetsDir))
			}
		}
	}

	// W002 — web archetype service but description hints at mutable state
	// (instanced archetype is preferred to avoid shared state issues)
	if m.Challenge.Category == "web" && archetype == challenge.ArchetypeService {
		if mutableStateRe.MatchString(m.Challenge.Description) {
			r.Warnf("W002", manifestPath,
				"web challenge is 'service' archetype but description hints at mutable state; consider 'instanced' to avoid player interference")
		}
	}

	// W009 — crypto service-archetype with no rate-limit hint
	if m.Challenge.Category == "crypto" && archetype == challenge.ArchetypeService {
		if !rateLimitRe.MatchString(m.Challenge.Description) {
			r.Warnf("W009", manifestPath,
				"crypto challenge is 'service' archetype but description has no rate-limit hint (rate-limit, POW, proof-of-work, captcha, or time-based delay); players might brute-force your oracle")
		}
	}

	// W006 — challenge has no hints in either supported form.
	hintsFile := filepath.Join(c.SolutionDir, "hints.md")
	hasHintsFile := fileExistsNonEmpty(hintsFile)
	if !hasHintsFile && len(m.Challenge.Hints) == 0 {
		r.Warnf("W006", manifestPath,
			"no hints declared — players may struggle without a structured nudge (set challenge.hints[] or write solution/hints.md)")
	}

	// W007 — wave value beyond a plausible event size.
	if m.Challenge.Wave > 5 {
		r.Warnf("W007", manifestPath,
			"wave %d is unusually high — typo? events rarely run more than 5 waves", m.Challenge.Wave)
	}

	// W008 — deployable challenge with no healthcheck of any kind.
	// (D004 escalates this to hard-fail for instanced specifically;
	// W008 covers service archetype for any profile.)
	if archetype == challenge.ArchetypeService {
		hasHC := (m.Deploy != nil && m.Deploy.Healthcheck != nil) || hasDockerfileHealthcheck(c.ChallengeDir)
		if !hasHC {
			r.Warnf("W008", manifestPath,
				"service-archetype challenge has no healthcheck — failures will surface as 502s to players (set deploy.healthcheck or add HEALTHCHECK to Dockerfile)")
		}
	}

	// A007 — service archetype needs internal_port for ingress
	// generation (Traefik routes by container port, not host port).
	if archetype == challenge.ArchetypeService {
		if m.Deploy == nil || m.Deploy.InternalPort == nil || *m.Deploy.InternalPort == 0 {
			r.Errorf("A007", manifestPath,
				"service-archetype challenge has no deploy.internal_port — required for ingress and instancer wiring (the container's listening port)")
		}
	}

	// A009 — dynamic flag requires dynamic instances (instanced archetype)
	for i, f := range m.Challenge.Flags {
		if f.Dynamic && archetype != challenge.ArchetypeInstanced {
			r.Errorf("A009", manifestPath,
				"flags[%d] is dynamic but the challenge is not instanced (set deploy.dynamic_instances=true)", i)
		}
	}
}

func fileExistsNonEmpty(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return fi.Size() > 0
}

// checkUniqueness runs the event-wide cross checks (U001/U002/U003/U005).
func checkUniqueness(r *Report, challs []*challenge.Challenge) {
	seenPort := map[int]string{} // port -> first challenge slug
	seenSubdomain := map[string]string{}
	seenFlag := map[string]string{}
	seenName := map[string]string{} // "<category>/<name>" -> first challenge
	seenInstance := map[string]string{}

	for _, c := range challs {
		key := c.CategoryDir + "/" + c.Slug
		m := c.Manifest
		// The platform finds a challenge by category and name, so with a
		// duplicate one of the two would overwrite the other.
		name := strings.ToLower(m.Challenge.Category + "/" + m.Challenge.Name)
		if other, ok := seenName[name]; ok {
			r.Errorf("U005", c.ManifestPath(), "challenge.name %q also used by %s", m.Challenge.Name, other)
		} else {
			seenName[name] = key
			// The instancer id comes from the name, whatever the category.
			if c.Archetype == challenge.ArchetypeInstanced {
				id := generate.InstanceID(c)
				if other, ok := seenInstance[id]; ok {
					r.Errorf("U005", c.ManifestPath(), "instancer id %q (from challenge.name) also used by %s", id, other)
				} else {
					seenInstance[id] = key
				}
			}
		}
		if m.Deploy != nil {
			if m.Deploy.Port != nil {
				if other, ok := seenPort[*m.Deploy.Port]; ok {
					r.Errorf("U001", c.ManifestPath(),
						"deploy.port %d also used by %s", *m.Deploy.Port, other)
				} else {
					seenPort[*m.Deploy.Port] = key
				}
			}
			if sd := m.Deploy.Subdomain; sd != "" {
				if other, ok := seenSubdomain[sd]; ok {
					r.Errorf("U002", c.ManifestPath(),
						"deploy.subdomain %q also used by %s", sd, other)
				} else {
					seenSubdomain[sd] = key
				}
			}
		}
		for _, f := range m.Challenge.Flags {
			if f.Dynamic || f.Flag == "" {
				continue
			}
			fkey := f.Flag
			if !f.CaseSensitive {
				fkey = strings.ToLower(fkey)
			}
			if other, ok := seenFlag[fkey]; ok {
				r.Errorf("U003", c.ManifestPath(),
					"flag %q also used by %s", f.Flag, other)
			} else {
				seenFlag[fkey] = key
			}
		}
	}
}

func hasDockerfileHealthcheck(challengeDir string) bool {
	data, err := os.ReadFile(filepath.Join(challengeDir, "Dockerfile"))
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`(?im)^\s*HEALTHCHECK\b`)
	return re.Match(data)
}

// hasGitkeep reports whether `.gitkeep` is present in dir. Treated as
// an explicit author signal that the dir is intentionally empty.
func hasGitkeep(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".gitkeep"))
	return err == nil
}

// categorySubTags lists conventional sub-classification tags per
// category — recommended (not required) hints that drive I001. The
// lists are reference-quality but intentionally open-ended; adding a
// tag here only changes which categories trigger the info-level rule.
var categorySubTags = map[string][]string{
	"pwn":        {"kernel", "browser", "heap", "format-string", "rop", "bof", "uaf"},
	"web":        {"sqli", "xss", "ssrf", "xxe", "idor", "jwt", "prototype-pollution", "deserialization", "auth-bypass"},
	"crypto":     {"rsa", "aes", "ecc", "lattice", "hash", "prng", "padding-oracle"},
	"ai":         {"prompt-injection", "model-extraction", "jailbreak", "data-poisoning"},
	"forensics":  {"pcap", "memory", "disk", "windows", "linux", "mobile"},
	"jailbreak":  {"container-escape", "vm-escape", "sandbox-escape"},
	"blockchain": {"evm", "solidity", "defi", "nft", "mev"},
}

func isEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		// Tolerate placeholder .gitkeep / README.md
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if strings.EqualFold(e.Name(), "README.md") {
			continue
		}
		return false
	}
	return true
}

// scanForFlag returns relative file paths under root that contain needle.
// Files exempt from the leak guard are flag.txt and *.flag.
func scanForFlag(root, needle string) []string {
	var hits []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		base := strings.ToLower(d.Name())
		if base == "flag.txt" || strings.HasSuffix(base, ".flag") {
			return nil
		}
		// Only scan reasonably small text-ish files to avoid huge binaries.
		fi, err := d.Info()
		if err != nil || fi.Size() > 1<<20 { // 1 MiB
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if strings.Contains(string(data), needle) {
			hits = append(hits, p)
		}
		return nil
	})
	return hits
}

func relTo(root, path string) string {
	if root == "" {
		return path
	}
	if rel, err := filepath.Rel(root, path); err == nil {
		return rel
	}
	return path
}

// ensure fmt is used (kept for future formatting)
var _ = fmt.Sprintf
