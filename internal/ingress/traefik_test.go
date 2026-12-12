package ingress

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
)

func mkChallenge(cat, slug string, arch challenge.Archetype, sub string, port int, tcp, noSSL bool) *challenge.Challenge {
	d := &challenge.DeployBlock{Subdomain: sub, TCP: tcp, NoSSL: noSSL}
	if port > 0 {
		p := port
		d.Port = &p
	}
	internal := 8000
	d.InternalPort = &internal
	if arch == challenge.ArchetypeInstanced {
		d.DynamicInstances = true
	}
	return &challenge.Challenge{
		Slug: slug, CategoryDir: cat,
		Manifest: challenge.Manifest{
			Schema:    1,
			Challenge: challenge.ChallengeBlock{Name: slug, Category: cat, NeedDeploy: true},
			Deploy:    d,
		},
		Archetype: arch,
	}
}

func sampleCfg() *config.Config {
	return &config.Config{
		Version: 1,
		Event:   config.Event{Slug: "evt", Domain: "ctf.example.com"},
		Deploy:  &config.Deploy{Mode: "docker", Docker: &config.DockerDeploy{Ingress: "traefik"}},
	}
}

func TestPlanEntries_RoutesHTTPServicesToHostPort(t *testing.T) {
	challs := []*challenge.Challenge{
		mkChallenge("web", "login", challenge.ArchetypeService, "login", 10500, false, false),
		mkChallenge("pwn", "inst", challenge.ArchetypeInstanced, "inst", 0, false, false),
		mkChallenge("pwn", "bof", challenge.ArchetypeService, "bof", 13000, true, false),
	}
	got, err := PlanEntries(sampleCfg(), challs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want only the HTTP service routed (not instanced, not TCP), got %+v", got)
	}
	e := got[0]
	if e.Name != "mctf-evt-web-login" || e.Host != "login.ctf.example.com" || e.Backend != "http://127.0.0.1:10500" {
		t.Errorf("entry = %+v", e)
	}
}

func TestPlanEntries_Requirements(t *testing.T) {
	cases := map[string]*challenge.Challenge{
		"deploy.port":      mkChallenge("web", "a", challenge.ArchetypeService, "a", 0, false, false),
		"deploy.subdomain": mkChallenge("web", "b", challenge.ArchetypeService, "", 10500, false, false),
	}
	for want, c := range cases {
		if _, err := PlanEntries(sampleCfg(), []*challenge.Challenge{c}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error naming %s, got %v", want, err)
		}
	}
	cfg := sampleCfg()
	cfg.Event.Domain = ""
	ok := mkChallenge("web", "c", challenge.ArchetypeService, "c", 10500, false, false)
	if _, err := PlanEntries(cfg, []*challenge.Challenge{ok}); err == nil || !strings.Contains(err.Error(), "event.domain") {
		t.Errorf("want an event.domain error, got %v", err)
	}
}

func TestTraefikDynamic_SelfSignedByDefault(t *testing.T) {
	cfg := sampleCfg()
	entries, err := PlanEntries(cfg, []*challenge.Challenge{
		mkChallenge("web", "b", challenge.ArchetypeService, "b", 10501, false, false),
		mkChallenge("web", "a", challenge.ArchetypeService, "a", 10500, false, true),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(TraefikDynamic(cfg, entries))
	for _, want := range []string{
		"rule: Host(`a.ctf.example.com`)",
		"- url: http://127.0.0.1:10500",
		"tls: {}",
		"service: noop@internal",
		"service: ping@internal",
		"scheme: https",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("dynamic config missing %q\n%s", want, got)
		}
	}
	if strings.Index(got, "mctf-evt-web-a:") > strings.Index(got, "mctf-evt-web-b:") {
		t.Errorf("routers not sorted:\n%s", got)
	}
	// The no_ssl service is served on :80 without TLS.
	a := got[strings.Index(got, "    mctf-evt-web-a:"):strings.Index(got, "    mctf-evt-web-b:")]
	if !strings.Contains(a, "entryPoints: [web]") || strings.Contains(a, "tls") {
		t.Errorf("no_ssl router should be plain :80:\n%s", a)
	}
	if string(TraefikDynamic(cfg, entries)) != got {
		t.Error("output is not deterministic")
	}
}

func TestTraefikACME(t *testing.T) {
	cfg := sampleCfg()
	cfg.Deploy.Docker.ACMEEmail = "ops@example.com"
	entries, _ := PlanEntries(cfg, []*challenge.Challenge{
		mkChallenge("web", "a", challenge.ArchetypeService, "a", 10500, false, false),
	})
	if dyn := string(TraefikDynamic(cfg, entries)); !strings.Contains(dyn, "certResolver: letsencrypt") {
		t.Errorf("routers should use the ACME resolver:\n%s", dyn)
	}
	static := string(TraefikStatic(cfg))
	for _, want := range []string{`email: "ops@example.com"`, "httpChallenge:", "entryPoint: web", "storage: /letsencrypt/acme.json"} {
		if !strings.Contains(static, want) {
			t.Errorf("static config missing %q\n%s", want, static)
		}
	}
}

func TestTraefikStatic_NoDashboardNoTCP(t *testing.T) {
	got := string(TraefikStatic(sampleCfg()))
	if !strings.Contains(got, `address: ":80"`) || !strings.Contains(got, `address: ":443"`) {
		t.Errorf("missing web entry points:\n%s", got)
	}
	if strings.Contains(got, "31337") || strings.Contains(got, "dashboard: true") || strings.Contains(got, "certificatesResolvers") {
		t.Errorf("unexpected tcp entry point, dashboard or resolver:\n%s", got)
	}
}

func TestTraefikCompose_HostNetworkAndConfigDigest(t *testing.T) {
	cfg := sampleCfg()
	a := string(TraefikCompose(cfg, []byte("one")))
	b := string(TraefikCompose(cfg, []byte("two")))
	for _, want := range []string{"name: mctf-evt-ingress", "image: " + Image, "network_mode: host", "healthcheck:", "Host: " + pingHost, "./dynamic:/etc/traefik/dynamic:ro"} {
		if !strings.Contains(a, want) {
			t.Errorf("compose missing %q\n%s", want, a)
		}
	}
	if a == b {
		t.Error("a changed static config must change the compose file so the container is recreated")
	}
}

func TestFiles(t *testing.T) {
	challs := []*challenge.Challenge{mkChallenge("web", "a", challenge.ArchetypeService, "a", 10500, false, false)}
	files, err := Files(sampleCfg(), challs)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"traefik.yml", filepath.Join("dynamic", "dynamic.yml"), "docker-compose.yml"} {
		if _, ok := files[filepath.Join(Dir, rel)]; !ok {
			t.Errorf("missing %s", rel)
		}
	}

	ssh := sampleCfg()
	ssh.Deploy.Mode = "ssh"
	if files, _ := Files(ssh, challs); len(files) != 3 {
		t.Error("ssh mode must get the ingress too")
	}
	for name, cfg := range map[string]*config.Config{
		"ingress none": {Event: sampleCfg().Event, Deploy: &config.Deploy{Mode: "docker", Docker: &config.DockerDeploy{Ingress: "none"}}},
		"kubernetes":   {Event: sampleCfg().Event, Deploy: &config.Deploy{Mode: "kubernetes", Docker: &config.DockerDeploy{Ingress: "traefik"}}},
	} {
		if files, _ := Files(cfg, challs); files != nil {
			t.Errorf("%s: want no ingress files", name)
		}
	}
}
