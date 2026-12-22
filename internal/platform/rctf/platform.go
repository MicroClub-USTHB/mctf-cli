package rctf

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/platform"
)

// Platform adapts the rCTF client to the platform.Platform interface.
type Platform struct {
	client *Client
}

// NewPlatform returns an rCTF platform target.
func NewPlatform(baseURL, token string) (*Platform, error) {
	c, err := NewClient(baseURL, token)
	if err != nil {
		return nil, err
	}
	return &Platform{client: c}, nil
}

// Action represents a sync action for one challenge.
type Action string

const (
	ActionCreate Action = "create"
	ActionUpdate Action = "update"
	ActionSkip   Action = "skip"
)

// PlanItem represents one planned challenge sync operation.
type PlanItem struct {
	Slug     string    // <category>/<slug>
	ID       string    // rCTF challenge ID
	Action   Action    // create, update, skip
	Reason   string    // explanation for action
	Payload  Challenge // payload to submit to rCTF
	Existing *Challenge
	Assets   []asset // local files; Payload.Files is set from them
}

// asset is one local handout and its rCTF URL, "" until uploaded.
type asset struct {
	name, path, sha256, url string
}

// PlanItemJSON is the JSON representation emitted when --json is passed.
type PlanItemJSON struct {
	Action   string `json:"action"`
	Slug     string `json:"slug"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
}

// Sync compares local challenges with remote rCTF challenges, renders
// the plan (human-readable or JSON), and applies changes if not dry-run.
func (p *Platform) Sync(ctx context.Context, req platform.SyncRequest) error {
	challs := filterChallenges(req.Challenges, req.CategoryFilter, req.SlugFilter)
	if len(challs) == 0 && !req.DryRun {
		return errors.New("no challenges matched the filters — nothing to send")
	}

	remoteList, err := p.client.ListChallenges(ctx)
	if err != nil {
		return fmt.Errorf("fetch rCTF challenges: %w", err)
	}

	remoteMap := make(map[string]Challenge, len(remoteList))
	for _, r := range remoteList {
		remoteMap[r.ID] = r
	}

	plan, err := p.diff(ctx, req.Config, challs, remoteMap, req.AllowUpdate)
	if err != nil {
		return err
	}

	if req.JSON {
		if err := printPlanJSON(req.Out, plan); err != nil {
			return err
		}
	} else {
		printPlanHuman(req.Out, plan)
	}

	if req.DryRun {
		return nil
	}

	applied := 0
	for _, item := range plan {
		if item.Action == ActionSkip {
			continue
		}
		if err := p.uploadAssets(ctx, &item); err != nil {
			return fmt.Errorf("sync %s: %w", item.Slug, err)
		}
		if _, err := p.client.PutChallenge(ctx, item.ID, item.Payload); err != nil {
			return fmt.Errorf("sync %s: %w", item.Slug, err)
		}
		applied++
	}

	if !req.JSON {
		fmt.Fprintf(req.Out, "\napplied %d action(s)\n", applied)
	}
	return nil
}

// ResolveUnsync finds the rCTF challenge matching the given category and slug.
func (p *Platform) ResolveUnsync(ctx context.Context, category, slug, wantName string) (platform.Target, error) {
	existing, err := p.client.ListChallenges(ctx)
	if err != nil {
		return platform.Target{}, fmt.Errorf("list challenges: %w", err)
	}

	var match *Challenge
	candidateID := category + "-" + slug

	for i := range existing {
		c := &existing[i]
		if c.ID == candidateID || c.ID == slug {
			match = c
			break
		}
		if strings.EqualFold(c.Category, category) && (strings.EqualFold(c.Name, wantName) || strings.EqualFold(c.ID, slug)) {
			match = c
			break
		}
	}

	if match == nil {
		return platform.Target{}, fmt.Errorf("no rCTF challenge matched %s/%s (looked for category=%s, name=%q)",
			category, slug, category, wantName)
	}

	return platform.Target{
		Category:    category,
		Slug:        slug,
		ID:          match.ID,
		Description: fmt.Sprintf("delete rCTF challenge id=%q name=%q category=%q", match.ID, match.Name, match.Category),
		Done:        fmt.Sprintf("deleted id=%q", match.ID),
	}, nil
}

// Unsync deletes a challenge on the rCTF instance.
func (p *Platform) Unsync(ctx context.Context, t platform.Target) error {
	if t.ID == "" {
		return errors.New("empty rCTF challenge id")
	}
	return p.client.DeleteChallenge(ctx, t.ID)
}

// Configure always fails: rCTF reads the event name, start and end from
// its own configuration files and has no API to change them.
func (p *Platform) Configure(context.Context, platform.EventConfig) error {
	return errors.New("rCTF has no API for event settings: set ctfName, startTime and endTime in its config files (rctf.d/) and restart it")
}

func (p *Platform) diff(ctx context.Context, cfg *config.Config, challs []*challenge.Challenge, remote map[string]Challenge, allowUpdate bool) ([]PlanItem, error) {
	items := make([]PlanItem, 0, len(challs))

	for _, c := range challs {
		id := c.CategoryDir + "-" + c.Slug
		existing, found := remote[id]
		if !found {
			// Fall back to a challenge created under its bare slug.
			if existing, found = remote[c.Slug]; found {
				id = c.Slug
			}
		}
		payload := buildChallengePayload(cfg, c, id)
		item := PlanItem{Slug: c.CategoryDir + "/" + c.Slug, ID: id, Action: ActionSkip, Payload: payload}
		if found {
			item.Existing = &existing
		}

		switch {
		case platform.Hidden(cfg, c) && found:
			item.Reason = "hidden locally but public on rCTF, which has no hidden state — remove it with `mctf platform unsync`"
		case platform.Hidden(cfg, c):
			item.Reason = "hidden (force_hidden or unreleased wave)"
		case payload.Flag == "":
			item.Reason = "no static flag — rCTF does not support per-team flags"
		default:
			assets, err := p.findAssets(ctx, c)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", item.Slug, err)
			}
			item.Assets = assets
			item.Payload.Files = assetLinks(assets)
			switch {
			case !found:
				item.Action, item.Reason = ActionCreate, "new challenge"
			case challengesEqual(item.Payload, existing):
				item.Reason = "up to date"
			case allowUpdate:
				item.Action, item.Reason = ActionUpdate, "changed"
			default:
				item.Reason = "changed — re-run with --update to apply"
			}
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Slug < items[j].Slug
	})
	return items, nil
}

// findAssets lists the challenge's handouts with the URL of those rCTF
// already stores.
func (p *Platform) findAssets(ctx context.Context, c *challenge.Challenge) ([]asset, error) {
	if c.AssetsDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(c.AssetsDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []asset
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(c.AssetsDir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		a := asset{name: e.Name(), path: path, sha256: fmt.Sprintf("%x", sha256.Sum256(data))}
		if a.url, err = p.client.FileURL(ctx, a.name, a.sha256); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (p *Platform) uploadAssets(ctx context.Context, item *PlanItem) error {
	for i := range item.Assets {
		a := &item.Assets[i]
		if a.url != "" {
			continue
		}
		data, err := os.ReadFile(a.path)
		if err != nil {
			return err
		}
		if a.url, err = p.client.Upload(ctx, a.name, data); err != nil {
			return err
		}
	}
	item.Payload.Files = assetLinks(item.Assets)
	return nil
}

func assetLinks(assets []asset) []ChallengeFile {
	out := make([]ChallengeFile, 0, len(assets)) // [] rather than null in JSON
	for _, a := range assets {
		out = append(out, ChallengeFile{Name: a.name, URL: a.url})
	}
	return out
}

func buildChallengePayload(cfg *config.Config, c *challenge.Challenge, id string) Challenge {
	desc := platform.Description(c)
	if conn := platform.ConnectionInfo(cfg, c); conn != "" {
		desc += "\n\n**Connection:** `" + conn + "`"
	}
	cat := c.Manifest.Challenge.Category
	if cat == "" {
		cat = c.CategoryDir
	}
	chall := Challenge{
		ID:               id,
		Name:             c.Manifest.Challenge.Name,
		Author:           c.Manifest.Challenge.Author,
		Description:      desc,
		Category:         cat,
		TiebreakEligible: true,
		Files:            []ChallengeFile{},
	}
	for _, f := range c.Manifest.Challenge.Flags {
		if f.Flag != "" {
			chall.Flag = f.Flag
			break
		}
	}
	// rCTF computes the decay itself between max and min.
	if s := platform.ResolveScoring(cfg, c.Manifest.Challenge.Scoring); s.Type == "dynamic" {
		chall.Points = Points{Max: s.Initial, Min: s.Minimum}
	} else {
		chall.Points = Points{Max: s.Points, Min: s.Points}
	}
	return chall
}

func challengesEqual(a, b Challenge) bool {
	files := func(c Challenge) []ChallengeFile { return append([]ChallengeFile{}, c.Files...) }
	fa, fb := files(a), files(b)
	a.Files, b.Files = nil, nil
	return reflect.DeepEqual(a, b) && slices.Equal(fa, fb)
}

func filterChallenges(challs []*challenge.Challenge, catFilter, slugFilter string) []*challenge.Challenge {
	var out []*challenge.Challenge
	for _, c := range challs {
		if catFilter != "" && c.CategoryDir != catFilter {
			continue
		}
		if slugFilter != "" && c.Slug != slugFilter {
			continue
		}
		out = append(out, c)
	}
	return out
}

func printPlanHuman(out any, items []PlanItem) {
	w, ok := out.(interface{ Write([]byte) (int, error) })
	if !ok {
		return
	}

	fmt.Fprintln(w, "Planned rCTF sync:")
	for _, it := range items {
		fmt.Fprintf(w, "  %-6s  %-24s  (%s)\n", it.Action, it.Slug, it.Reason)
	}
}

func printPlanJSON(out any, items []PlanItem) error {
	w, ok := out.(interface{ Write([]byte) (int, error) })
	if !ok {
		return nil
	}

	rows := make([]PlanItemJSON, 0, len(items))
	for _, it := range items {
		rows = append(rows, PlanItemJSON{
			Action:   string(it.Action),
			Slug:     it.Slug,
			ID:       it.ID,
			Name:     it.Payload.Name,
			Category: it.Payload.Category,
			Reason:   it.Reason,
		})
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}
