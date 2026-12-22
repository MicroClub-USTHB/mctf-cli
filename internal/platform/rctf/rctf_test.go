package rctf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/platform"
)

func TestNewClient_Validation(t *testing.T) {
	cases := []struct {
		url     string
		token   string
		wantErr bool
	}{
		{"https://rctf.example.com", "tok", false},
		{"http://localhost:8000", "tok", false},
		{"", "tok", true},
		{"not-a-url", "tok", true},
		{"ftp://rctf.example.com", "tok", true},
	}

	for _, tc := range cases {
		_, err := NewClient(tc.url, tc.token)
		if (err != nil) != tc.wantErr {
			t.Errorf("NewClient(%q) err = %v, wantErr = %v", tc.url, err, tc.wantErr)
		}
	}
}

func TestClient_AuthHeaderAndError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"kind":    "badToken",
				"message": "Token is invalid.",
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(Response[[]Challenge]{
			Kind: "goodChallenges",
			Data: []Challenge{},
		})
	}))
	defer srv.Close()

	// Bad token
	badClient, err := NewClient(srv.URL, "wrong-token")
	if err != nil {
		t.Fatal(err)
	}
	_, err = badClient.ListChallenges(context.Background())
	if err == nil || !strings.Contains(err.Error(), "badToken") {
		t.Fatalf("expected badToken error, got: %v", err)
	}

	// Good token
	goodClient, err := NewClient(srv.URL, "secret-token")
	if err != nil {
		t.Fatal(err)
	}
	challs, err := goodClient.ListChallenges(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(challs) != 0 {
		t.Errorf("expected 0 challenges, got %d", len(challs))
	}
}

// fakeRCTF follows the handlers of redpwn/rctf (server/api/admin).
type fakeRCTF struct {
	*httptest.Server
	challs  map[string]Challenge
	uploads map[string]string // name/sha256 -> url
	puts    int
}

func newFakeRCTF(t *testing.T) *fakeRCTF {
	t.Helper()
	f := &fakeRCTF{challs: map[string]Challenge{}, uploads: map[string]string{}}
	reply := func(w http.ResponseWriter, data any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "good", "message": "ok", "data": data})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/challs", func(w http.ResponseWriter, _ *http.Request) {
		out := []Challenge{}
		for _, c := range f.challs {
			out = append(out, c)
		}
		reply(w, out)
	})
	mux.HandleFunc("PUT /api/v1/admin/challs/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data *Challenge `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Data == nil {
			http.Error(w, `{"kind":"badBody"}`, http.StatusBadRequest)
			return
		}
		body.Data.ID = r.PathValue("id")
		f.challs[body.Data.ID] = *body.Data
		f.puts++
		reply(w, body.Data)
	})
	mux.HandleFunc("DELETE /api/v1/admin/challs/{id}", func(w http.ResponseWriter, r *http.Request) {
		delete(f.challs, r.PathValue("id"))
		reply(w, nil)
	})
	mux.HandleFunc("POST /api/v1/admin/upload/query", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Uploads []uploadQuery }
		_ = json.NewDecoder(r.Body).Decode(&body)
		out := []map[string]any{}
		for _, u := range body.Uploads {
			var link any // null when unknown
			if v, ok := f.uploads[u.Name+"/"+u.SHA256]; ok {
				link = v
			}
			out = append(out, map[string]any{"name": u.Name, "sha256": u.SHA256, "url": link})
		}
		reply(w, out)
	})
	mux.HandleFunc("POST /api/v1/admin/upload", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Files []uploadItem }
		_ = json.NewDecoder(r.Body).Decode(&body)
		out := []ChallengeFile{}
		for _, u := range body.Files {
			_, b64, _ := strings.Cut(u.Data, ";base64,")
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				http.Error(w, `{"kind":"badDataUri"}`, http.StatusBadRequest)
				return
			}
			sum := fmt.Sprintf("%x", sha256.Sum256(raw))
			f.uploads[u.Name+"/"+sum] = "/uploads/" + sum + "/" + u.Name
			out = append(out, ChallengeFile{Name: u.Name, URL: f.uploads[u.Name+"/"+sum]})
		}
		reply(w, out)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func syncTo(t *testing.T, f *fakeRCTF, req platform.SyncRequest) string {
	t.Helper()
	p, err := NewPlatform(f.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	req.Out = &out
	if req.Config == nil {
		req.Config = &config.Config{Event: config.Event{Slug: "e"}}
	}
	if err := p.Sync(context.Background(), req); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	return out.String()
}

func sampleChall(category, slug, name, desc string, points int, flags ...string) *challenge.Challenge {
	var flagList []challenge.Flag
	for _, f := range flags {
		flagList = append(flagList, challenge.Flag{Flag: f})
	}
	p := points
	return &challenge.Challenge{
		CategoryDir: category,
		Slug:        slug,
		Manifest: challenge.Manifest{
			Challenge: challenge.ChallengeBlock{
				Name:        name,
				Category:    category,
				Description: desc,
				Author:      "Author",
				Scoring: &challenge.Scoring{
					Type:   "static",
					Points: p,
				},
				Flags: flagList,
			},
		},
	}
}

func TestSync_CreateThenUpdateOnlyOnRequest(t *testing.T) {
	f := newFakeRCTF(t)
	c := sampleChall("web", "pasteur", "Pasteur", "v1", 100, "flag{1}")
	c.AssetsDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(c.AssetsDir, "a.zip"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := platform.SyncRequest{Challenges: []*challenge.Challenge{c}}

	req.DryRun = true
	syncTo(t, f, req)
	if f.puts != 0 || len(f.uploads) != 0 {
		t.Fatalf("dry-run wrote to rCTF: %d puts, %d uploads", f.puts, len(f.uploads))
	}
	req.DryRun = false

	syncTo(t, f, req)
	got := f.challs["web-pasteur"]
	if got.Flag != "flag{1}" || got.Points != (Points{Max: 100, Min: 100}) || len(got.Files) != 1 || got.Files[0].URL == "" {
		t.Fatalf("created = %+v", got)
	}

	if out := syncTo(t, f, req); f.puts != 1 || !strings.Contains(out, "up to date") {
		t.Errorf("unchanged challenge written again (%d puts):\n%s", f.puts, out)
	}

	c.Manifest.Challenge.Description = "v2"
	if out := syncTo(t, f, req); f.puts != 1 || !strings.Contains(out, "--update") {
		t.Errorf("changed without --update (%d puts):\n%s", f.puts, out)
	}
	req.AllowUpdate = true
	syncTo(t, f, req)
	if !strings.HasPrefix(f.challs["web-pasteur"].Description, "v2") {
		t.Error("--update did not apply the change")
	}
}

func TestSync_NeverPublishesHiddenOrFlaglessChallenges(t *testing.T) {
	f := newFakeRCTF(t)
	hidden := sampleChall("web", "hidden", "Hidden", "d", 100, "flag{1}")
	hidden.Manifest.Challenge.ForceHidden = true
	later := sampleChall("web", "later", "Later", "d", 100, "flag{2}")
	later.Manifest.Challenge.Wave = 2
	dynamic := sampleChall("web", "dyn", "Dyn", "d", 100)
	one := 1
	out := syncTo(t, f, platform.SyncRequest{
		Config:     &config.Config{Event: config.Event{Slug: "e", CurrentWave: &one}},
		Challenges: []*challenge.Challenge{hidden, later, dynamic},
	})
	if len(f.challs) != 0 {
		t.Errorf("published %v:\n%s", f.challs, out)
	}
}

func TestPlatform_Sync_JSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Response[[]Challenge]{
			Kind: "goodChallenges",
			Data: []Challenge{},
		})
	}))
	defer srv.Close()

	plat, err := NewPlatform(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}

	challs := []*challenge.Challenge{
		sampleChall("web", "pasteur", "Pasteur", "desc", 100, "flag{1}"),
	}

	var buf bytes.Buffer
	req := platform.SyncRequest{
		Config:     &config.Config{Event: config.Event{Slug: "test-event"}},
		Challenges: challs,
		DryRun:     true,
		JSON:       true,
		Out:        &buf,
	}

	if err := plat.Sync(context.Background(), req); err != nil {
		t.Fatalf("Sync JSON failed: %v", err)
	}

	var items []PlanItemJSON
	if err := json.Unmarshal(buf.Bytes(), &items); err != nil {
		t.Fatalf("failed to decode JSON output: %v\nOutput: %s", err, buf.String())
	}
	if len(items) != 1 || items[0].Action != "create" || items[0].Slug != "web/pasteur" {
		t.Errorf("unexpected items: %+v", items)
	}
}

func TestUnsync(t *testing.T) {
	f := newFakeRCTF(t)
	f.challs["web-pasteur"] = Challenge{ID: "web-pasteur", Name: "Pasteur", Category: "web"}
	p, err := NewPlatform(f.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	target, err := p.ResolveUnsync(ctx, "web", "pasteur", "Pasteur")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Unsync(ctx, target); err != nil {
		t.Fatal(err)
	}
	if len(f.challs) != 0 {
		t.Error("challenge not deleted")
	}
	if _, err := p.ResolveUnsync(ctx, "pwn", "missing", "Missing"); err == nil {
		t.Error("expected not found")
	}
}

func TestConfigure_IsUnsupported(t *testing.T) {
	p, err := NewPlatform("https://rctf.example", "tok")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Configure(context.Background(), platform.EventConfig{Name: "x"}); err == nil {
		t.Error("rCTF has no config API, Configure must not report success")
	}
}
