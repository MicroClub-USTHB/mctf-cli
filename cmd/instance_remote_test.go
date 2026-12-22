package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/instancer"
)

// useEvent points the --dir flag at an event with one instanced challenge
// web/<slug> named name.
func useEvent(t *testing.T, slug, name string) {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mctf.config.yml", "version: 1\nevent: { name: E, slug: e, domain: ctf.example.com }\n")
	write("challenges/web/"+slug+"/challenge/challenge.yml", `schema: 1
challenge:
  name: "`+name+`"
  author: a
  category: web
  difficulty: easy
  description: d
  wave: 1
  flags: [{ flag: "mctf{x}", case_sensitive: true }]
  need_deploy: true
deploy: { subdomain: s, port: null, internal_port: 80, dynamic_instances: true }
`)
	prev := flagDir
	flagDir = dir
	t.Cleanup(func() { flagDir = prev })
}

func TestRemoteInstanceSpawn_RejectsWhatTheAPICannotDo(t *testing.T) {
	useEvent(t, "sqli", "SQLi")
	if err := spawnRemoteInstance(context.Background(), "http://unused", "web", "sqli", "42", "mctf{x}"); err == nil {
		t.Error("--flag must be rejected, the instancer ignores it")
	}
	if err := spawnRemoteInstance(context.Background(), "http://unused", "web", "sqli", "team-a", ""); err == nil {
		t.Error("a non-numeric CTFd user id must be rejected")
	}
}

func TestResolveRemoteTarget(t *testing.T) {
	useEvent(t, "sqli", "SQL Injection")
	cfg, ch, err := loadInstanced("web", "sqli")
	if err != nil || cfg == nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/api/flags" {
			_, _ = w.Write([]byte(`{"flag_mappings":[{"instance_id":"i2","flag_content":"mctf{t}"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"instances":[
			{"instance_id":"i1","challenge_id":"sql-injection","public_url":"https://abc.ctf.example.com","ports":{"80":31000}},
			{"instance_id":"i2","challenge_id":"sql-injection","public_url":"abc.ctf.example.com:5443","ports":{"80":31001}}]}`))
	}))
	defer srv.Close()
	client := instancer.NewAPIClient(srv.URL, "k")
	challs := []*challenge.Challenge{ch}

	_, web, err := resolveRemoteTarget(context.Background(), client, challs, "i1")
	if err != nil || web.URL != "https://abc.ctf.example.com" || web.Host != "abc.ctf.example.com" || web.Flag != "" {
		t.Errorf("http target = %+v, %v", web, err)
	}
	_, tcp, err := resolveRemoteTarget(context.Background(), client, challs, "i2")
	if err != nil || tcp.URL != "" || tcp.Host != "abc.ctf.example.com" || tcp.Ports[80] != 5443 || tcp.Flag != "mctf{t}" {
		t.Errorf("tcp target = %+v, %v", tcp, err)
	}
	if _, _, err := resolveRemoteTarget(context.Background(), client, challs, "nope"); err == nil {
		t.Error("expected unknown instance error")
	}
}

func TestRemoteInstanceSpawn(t *testing.T) {
	useEvent(t, "sqli", "SQL Injection")
	var gotKey, gotPath, gotMethod string
	var gotReq instancer.AdminSpawnRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Admin-Key")
		gotPath, gotMethod = r.URL.Path, r.Method
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"instance_id": "inst-remote-123",
			"challenge_id": "web/sqli",
			"team_id": "team-42",
			"status": "running",
			"ports": {"80": 32768},
			"public_url": "http://sqli.ctf.example.com:32768",
			"expires_at": "2026-10-13T16:00:00Z"
		}`))
	}))
	defer srv.Close()

	t.Setenv("MCTF_INSTANCER_ADMIN_KEY", "super-secret-admin-key")

	err := spawnRemoteInstance(context.Background(), srv.URL, "web", "sqli", "42", "")
	if err != nil {
		t.Fatalf("spawnRemoteInstance returned unexpected error: %v", err)
	}

	if gotKey != "super-secret-admin-key" {
		t.Errorf("got X-Admin-Key %q, want super-secret-admin-key", gotKey)
	}
	if gotMethod != http.MethodPost || gotPath != "/admin/api/instances/spawn" {
		t.Errorf("got %s %s, want POST /admin/api/instances/spawn", gotMethod, gotPath)
	}
	if gotReq.ChallengeID != "sql-injection" || gotReq.UserID != 42 {
		t.Errorf("unexpected spawn request payload: %+v", gotReq)
	}
}

func TestRemoteInstanceFlag(t *testing.T) {
	var gotKey, gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Admin-Key")
		gotPath, gotMethod = r.URL.Path, r.Method
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"flag_mappings": [{"instance_id": "inst-remote-123", "flag_content": "mctf{team_42_remote_flag}"}]
		}`))
	}))
	defer srv.Close()

	t.Setenv("MCTF_INSTANCER_ADMIN_KEY", "admin-key-flag")

	err := flagRemoteInstance(context.Background(), srv.URL, "inst-remote-123")
	if err != nil {
		t.Fatalf("flagRemoteInstance returned unexpected error: %v", err)
	}

	if gotKey != "admin-key-flag" {
		t.Errorf("got X-Admin-Key %q, want admin-key-flag", gotKey)
	}
	if gotMethod != http.MethodGet || gotPath != "/admin/api/flags" {
		t.Errorf("got %s %s, want GET /admin/api/flags", gotMethod, gotPath)
	}
}

func TestRemoteInstancePs(t *testing.T) {
	var gotKey, gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Admin-Key")
		gotPath, gotMethod = r.URL.Path, r.Method
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"instances": [
				{
					"instance_id": "inst-remote-123",
					"challenge_id": "web/sqli",
					"team_id": "team-42",
					"team_name": "CyberKnights",
					"status": "running",
					"ports": {"80": 32768},
					"public_url": "http://sqli.ctf.example.com:32768",
					"expires_at": "2026-10-13T16:00:00Z"
				}
			]
		}`))
	}))
	defer srv.Close()

	t.Setenv("MCTF_INSTANCER_ADMIN_KEY", "admin-key-ps")

	err := psRemoteInstance(context.Background(), srv.URL, "inst-remote-123")
	if err != nil {
		t.Fatalf("psRemoteInstance returned unexpected error: %v", err)
	}

	if gotKey != "admin-key-ps" {
		t.Errorf("got X-Admin-Key %q, want admin-key-ps", gotKey)
	}
	if gotMethod != http.MethodGet || gotPath != "/admin/api/instances" {
		t.Errorf("got %s %s, want GET /admin/api/instances", gotMethod, gotPath)
	}
}

func TestRemoteInstanceMissingAdminKeyFailsCleanly(t *testing.T) {
	useEvent(t, "sqli", "sqli")
	t.Setenv("MCTF_INSTANCER_ADMIN_KEY", "")

	err := spawnRemoteInstance(context.Background(), "http://localhost:8080", "web", "sqli", "42", "")
	if err == nil || !strings.Contains(err.Error(), "MCTF_INSTANCER_ADMIN_KEY is not set") {
		t.Errorf("expected error mentioning MCTF_INSTANCER_ADMIN_KEY is not set, got %v", err)
	}

	err = flagRemoteInstance(context.Background(), "http://localhost:8080", "inst-1")
	if err == nil || !strings.Contains(err.Error(), "MCTF_INSTANCER_ADMIN_KEY is not set") {
		t.Errorf("expected error mentioning MCTF_INSTANCER_ADMIN_KEY is not set, got %v", err)
	}
}

func TestRemoteInstancePsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"instances":[]}`))
	}))
	defer srv.Close()

	t.Setenv("MCTF_INSTANCER_ADMIN_KEY", "admin-key")

	err := psRemoteInstance(context.Background(), srv.URL, "nonexistent-id")
	if err == nil || !strings.Contains(err.Error(), "no instance with id \"nonexistent-id\" found") {
		t.Errorf("expected not found error, got %v", err)
	}
}

func TestRemoteInstanceSpawnJSON(t *testing.T) {
	useEvent(t, "bof", "bof")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"instance_id": "inst-json-456",
			"challenge_id": "pwn/bof",
			"team_id": "team-99",
			"status": "running"
		}`))
	}))
	defer srv.Close()

	t.Setenv("MCTF_INSTANCER_ADMIN_KEY", "admin-key-json")
	prevJSON := flagJSON
	flagJSON = true
	defer func() { flagJSON = prevJSON }()

	err := spawnRemoteInstance(context.Background(), srv.URL, "web", "bof", "99", "")
	if err != nil {
		t.Fatalf("unexpected error in JSON mode: %v", err)
	}
}
