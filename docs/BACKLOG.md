# MCTF Backlog

Open work organized by size. Each line is intentionally GitHub-issue-shaped: title + 1–2 line scope. Pick from the **Suggested wave-1** list at the bottom for the highest-leverage starting set.

## Big rocks (multi-day each)

- **K8s deploy mode** — `mctf deploy --mode kubernetes`. Generate K8s Deployment / Service / Ingress manifests from per-challenge compose, `kubectl apply -f`. Honor `cfg.Deploy.Kubernetes.{Kubeconfig, Namespace, IngressClass}`. **Shipped:** deterministic NodePort allocation, pod-security hardening, TCP/startup probes, and cross-platform separator normalization (see `docs/commands.md`).
- **Plugin system** — subprocess + JSON-RPC over stdio (Terraform-style), language-agnostic, crash-isolated. **Shipped:** Foundation + `before_deploy`/`after_deploy` + `before_down`/`after_down` + `before_build`/`after_build` + `on_instance_spawn` + `on_health_failure` + dispatch on `down`/Kubernetes paths, and a blocking/`required` mode (a plugin that can veto). See `docs/spec/plugins.md`.
- ~~**Prometheus / Grafana wiring** — `mctf monitoring up` brings up prom + grafana + cAdvisor with prebuilt dashboards. Generate scrape config from challenge labels.~~ **Shipped:** `mctf monitoring up` / `down` render and run the stack under `monitoring/stack/` (see `docs/spec/monitoring.md`).
- **Terraform wrapper** — `mctf infra plan|apply|destroy` for VPS, clusters, networking, DNS. Templates for DigitalOcean, Hetzner, DOKS, EKS, GKE. **Single VPS shipped** (Hetzner + DigitalOcean, firewall, docker via cloud-init; see `docs/spec/infra.md`). *Remaining:* DOKS/EKS/GKE clusters, DNS records, remote state backend.

## Medium features (1–2 days each)

- ~~**Remote instancer control plane** — wire `mctf instance spawn/flag/ps` to remote API.~~ **Shipped:** they drive the remote instancer when `instancer.url` is set, else the local store. `extend` stays local: the remote admin API has no such call.
- ~~**rCTF + generic-webhook platforms** — second + third platform targets behind the platform interface.~~ **Shipped:** interface + generic webhook + rCTF adapter (see `docs/spec/platforms.md`).
- **Per-team auth on the instancer** — currently bearer tokens have full power; add team-scoped tokens (`POST /spawn` only allows the request when the token's team_id matches the body).
- **Native instancer: docker-network isolation** — currently spawns share the event network; isolate each per-team instance to its own bridge (Issue #54).
- ~~**`mctf platform configure` extensions** — sync `start` / `end` timestamps (needs schema addition `event.start_at` / `event.end_at`), `ctf_description`.~~ **Shipped** (schema v1 event metadata + CTFd sync; see `docs/spec/CHANGELOG.md`).
- ~~**`mctf release`** — tag git, build via goreleaser, draft a release notes file from conventional-commits since last tag.~~ **Shipped:** `mctf release` validates semver, drafts changelog from commit history, supports `--dry-run`.

## Small wins (~half-day each)

*(All wave 1 small wins have been shipped!)*

## Polish & docs

- ~~**Update `docs/spec/validation.md`**~~ to reflect every rule that shipped (`D001`–`D043`, `K001`–`K003`, `SEC001`–`SEC004`, `A001`–`A009`, `W001`–`W012`). **Shipped**.
- **Update `docs/spec/CHANGELOG.md`** with the v0 → v0.1 delta.
- ~~**Architecture doc** (`docs/spec/architecture.md`) — how the packages fit together.~~ **Shipped** — pipeline diagram, package map, archetypes, deploy modes, and the two instancer implementations.
- ~~**Per-command man pages** — `cobra` can generate them; ship under `docs/man/`.~~ **Shipped** via `mctf gen-man` / `make man`; generated at release time and bundled in the archives + `.deb`/`.rpm` (not committed, to avoid build-date drift).
- ~~**Update CONTRIBUTING.md**~~ — new packages (`instancer`, `ingress`, `notify`, `solve`, `status`, `info`, `platform/ctfd`, `kubernetes`, `monitoring`, `plugin`), make targets, and develop-not-main convention. **Shipped**.
- ~~**Refresh `examples/sample-event/`**~~ — add one challenge per core category (10 core categories covered), including service archetype in `jailbreak`. **Shipped**.

## Distribution

- ~~**goreleaser** — cross-platform binaries (darwin-arm64 / amd64, linux-amd64 / arm64, windows-amd64).~~ **Shipped** (`.goreleaser.yaml` + release workflow; see `docs/RELEASING.md`).
- ~~**Homebrew tap** — formula in `MicroClub-USTHB/homebrew-tap`.~~ **Shipped** (Homebrew cask; needs one-time tap repo + `HOMEBREW_TAP_TOKEN`).
- ~~**`.deb` / `.rpm`** — via goreleaser.~~ **Shipped** (nfpms).
- ~~**Scoop bucket** — for Windows (needs a bucket repo; config to follow).~~ **Shipped** (GoReleaser `scoops`; needs one-time bucket repo + `SCOOP_BUCKET_TOKEN`).
- ~~**Docker image of `mctf` itself** — `ghcr.io/microclub-usthb/mctf:<version>` for CI use.~~ **Shipped** (goreleaser `dockers` → GHCR; amd64, multi-arch to follow).

## CI / quality

- ~~**golangci-lint** in CI (`go vet` is currently the only static check).~~ **Shipped:** `golangci-lint` configured in `.github/workflows/ci.yml` and `make lint`.
- ~~**Coverage reporting** — `go test -coverprofile` upload to Codecov / similar.~~ **Shipped:** CI runs atomic coverprofile, reports step summary, uploads to Codecov + artifacts, with local `make test-coverage`.
- **Fuzz tests** for the manifest loader and the compose port parser.
- ~~**End-to-end integration test** — sample-event fixture: validate → generate → build → scan → deploy → solve → down. Real docker daemon, gated on an `e2e` build tag.~~ **Shipped:** `e2e/` + `make test-e2e`, run by a dedicated `e2e` CI job against `misc/welcome`.

## Security

- **SEC005: capability allowlist enforcement** — honor `deploy.security_opts.allow_caps` so SEC004 only fires on caps not in the allowlist.
- ~~**SEC006: image vulnerability scan** — opt-in `mctf build --scan-vulns` via trivy or similar.~~ **Shipped:** `mctf build --scan-vulns` scans images with Trivy and flags CRITICAL/HIGH vulnerabilities.
- **Secret hygiene** — ~~warn under `mctf doctor` on `MCTF_*_TOKEN` patterns.~~ **Shipped** as `doctor` check `D043` (scans the tracked working tree for `MCTF_*_{TOKEN,KEY,SECRET,WEBHOOK}` values, filtering placeholders/env-refs; never prints the value). *Follow-up:* deep git-**history** scan (left to a dedicated tool like gitleaks).

---

## Suggested wave-1 issues

*(All suggested wave-1 issues have shipped!)*

1. ~~**goreleaser + Homebrew tap** — unlock distribution.~~ **Shipped**.
2. ~~**K8s deploy mode** — biggest deployment-flexibility win.~~ **Shipped**.
3. ~~**`docs/spec/` refresh** — backfill what shipped this session.~~ **Shipped**.

## Conventions for new tasks

- One PR per concern (see `CONTRIBUTING.md`).
- Spec moves with code: any change to on-disk shape touches `schema/`, `docs/spec/`, `make schemas`, and tests in the same PR.
- Validation rules use the established ID prefix scheme: `S###` schema, `A###` archetype consistency, `U###` event-wide uniqueness, `D###` deployment, `SEC###` security, `SOL###` solution, `W###` warning, `I###` info.
- New commands ship with their semantics documented under `docs/spec/`.
