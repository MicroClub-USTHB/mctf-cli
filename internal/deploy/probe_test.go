package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

func TestWaitForProbe(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow-start" && hits.Add(1) < 2 {
			w.WriteHeader(http.StatusBadGateway)
		}
		if r.URL.Path == "/broken" {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if err := waitForProbe(ctx, srv.URL+"/slow-start", time.Second, 10*time.Second); err != nil {
		t.Errorf("slow start: %v", err)
	}
	if err := waitForProbe(ctx, "tcp://"+strings.TrimPrefix(srv.URL, "http://"), time.Second, time.Second); err != nil {
		t.Errorf("tcp: %v", err)
	}
	err := waitForProbe(ctx, srv.URL+"/broken", time.Second, 1500*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("broken: err = %v, want the last HTTP status", err)
	}
}

func TestProbeTarget(t *testing.T) {
	for _, tc := range []struct {
		h    *challenge.Healthcheck
		want string
	}{
		{nil, ""},
		{&challenge.Healthcheck{Type: "cmd", Cmd: []string{"true"}}, ""},
		{&challenge.Healthcheck{Type: "tcp"}, "tcp://127.0.0.1:11000"},
		{&challenge.Healthcheck{Type: "http", Path: "health"}, "http://127.0.0.1:11000/health"},
	} {
		if got := probeTarget(Unit{Port: 11000, Healthcheck: tc.h}); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.h, got, tc.want)
		}
	}
}

func TestProbeScript_IsValidShell(t *testing.T) {
	for _, h := range []*challenge.Healthcheck{{Type: "tcp"}, {Type: "http", Path: "/it's"}} {
		s := probeScript(Unit{Port: 11000, Healthcheck: h})
		if out, err := exec.Command("sh", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", s, err, out)
		}
	}
}

func TestTranslateCompose_MultiBuildAndCmdHealthcheck(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "docker-compose.yml")
	body := "services:\n  app:\n    build: .\n  nginx:\n    build: ./nginx\n"
	if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	u := Unit{ComposeFile: src, Cwd: dir, EventSlug: "evt", Category: "web", Slug: "shop", ImageTag: "abc",
		Healthcheck: &challenge.Healthcheck{Type: "cmd", Cmd: []string{"sh", "-c", "echo $X"}, Interval: "5s", Retries: 2}}
	if err := TranslateCompose(u, "reg.example/ctf"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "docker-compose.mctf.yml"))
	got := string(raw)
	for _, want := range []string{
		"image: reg.example/ctf/evt-web-shop:abc\n",
		"image: reg.example/ctf/evt-web-shop-nginx:abc\n",
		"echo $$X", "interval: 5s", "retries: 2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "healthcheck:"); n != 1 {
		t.Errorf("%d healthchecks, want only the main service's", n)
	}
}
