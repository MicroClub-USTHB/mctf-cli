# MCTF Spec Changelog

## v0.1.0 — develop (unreleased)

All features below are merged into `develop` and pass CI. Not yet released to `main`.

### Features

- **`feat(ingress)`: working Traefik HTTPS ingress** — with `deploy.docker.ingress: traefik` (docker and ssh mode), `mctf deploy` now runs Traefik as the compose project `mctf-<event>-ingress` after the challenges, and a full `mctf down` stops it. Traefik uses host networking and routes `https://<subdomain>.<domain>` to each HTTP service's published port on `127.0.0.1`, so challenges keep separate networks and cannot reach each other. `:80` redirects to https; `no_ssl` services stay on `:80`. New `deploy.docker.acme_email` enables Let's Encrypt (HTTP-01); otherwise the certificate is self-signed. Routes hot-reload on redeploy; a changed static config recreates the container. Before this, the generated config was never run and could not reach the challenges (502). `mctf deploy` fails if Traefik cannot bind its ports, turning `ingress` off stops it on the next deploy, and `down --volumes` keeps the Let's Encrypt volume. TCP routing via `HostSNI` is removed (plain `nc` sends no SNI); TCP challenges use their published port. `deploy.docker.network` is now ignored, and the schema default for `ingress` is `none`, matching the code. See `docs/spec/derived-files.md` §5.

- **`feat(infra)`: `mctf infra plan|apply|destroy`** — wraps Terraform to provision the event server: a single VPS on Hetzner Cloud or DigitalOcean, configured by a new `infra:` block in `mctf.config.yml` (`provider`, `region`, `size`, `image`, `ssh_public_key`, `open_ports`). Configuration is rendered from embedded templates into `.mctf/infra/` (also the local state dir) with a firewall opening ssh, http/https, and every active category's port range, plus cloud-init that installs docker for `deploy.mode: ssh`. `--dry-run` renders without running Terraform; tokens come from `HCLOUD_TOKEN` / `DIGITALOCEAN_TOKEN`; `MCTF_TERRAFORM_BIN` selects an alternative binary (e.g. `tofu`). Clusters and DNS are follow-ups. See `docs/spec/infra.md`.

- **`feat(platform)`: platform interface + webhook and rCTF targets** — `mctf platform sync|unsync|configure` now dispatch on `platform.type` through a `Platform` interface (`internal/platform`); CTFd behavior is unchanged. New `type: webhook` POSTs versioned JSON payloads signed with HMAC-SHA256 (`X-MCTF-Signature`). New `type: rctf` syncs challenges, scoring, and flags to rCTF instances via `/api/v1/challs` using `MCTF_RCTF_TOKEN`. Schema `platform.type` enum gains `webhook` and `rctf`. See `docs/spec/platforms.md` (closes #45).

- **`feat(plugin)`: plugin system + full lifecycle hooks** — external, language-agnostic plugins run as subprocesses speaking JSON-RPC 2.0 over newline-delimited JSON on stdio (`internal/plugin`). Plugins receive lifecycle hooks: `before_deploy` / `after_deploy`, `before_down` / `after_down`, `before_build` / `after_build`, `on_instance_spawn`, and `on_health_failure`. Standard plugins are best-effort and crash-isolated; plugins configured with `required: true` can veto operations on startup or blocking `before_*` hook failures. See `docs/spec/plugins.md` and `examples/sample-event/plugins/logger.sh`.

- **`feat(build)`: opt-in Trivy vulnerability scanning** — `mctf build --scan-vulns` scans built challenge images with Trivy, reporting CVEs and failing on CRITICAL/HIGH severity vulnerabilities. Integrated with `SEC006`.

- **`feat(release)`: `mctf release` command** — `mctf release <version>` automates tag preparation, validates semver syntax, drafts release notes by parsing conventional commits since the previous git tag, and supports `--dry-run` to preview the generated release notes.

- **`feat(instancer)`: per-team dynamic flags** — the instancer now mints a unique flag per spawn when `flags[].dynamic: true` is set on a challenge. `SpawnOptions.FlagOverride` lets callers pass a pre-generated value; `Instance.Flag` persists it in the store. Schema extended with `flags[].dynamic` and `flags[].generator` (reserved). Validation rules added: `A010` (dynamic flag on non-instanced challenge) and `A011` (static flag + `dynamic: true` conflict).

- **`feat(generate)`: Prometheus scrape config generator** — `mctf generate` now emits `monitoring/prometheus.yml` with one scrape job per instanced challenge (sorted, deterministic). Only emitted when the event has at least one instanced challenge or `monitoring:` is explicitly set in `mctf.config.yml`. Previously the field was reserved and unconditionally written; it is now fully conditional via `shouldEmitPrometheus()`.

- **`feat(instance)`: remote instancer control plane** — when `instancer.url` is set in `mctf.config.yml`, `mctf instance list` and `mctf instance destroy` drive the dedicated [MCTF Instancer](https://github.com/MicroClub-USTHB/mctf-instancer) over its admin API (`X-Admin-Key` from `MCTF_INSTANCER_ADMIN_KEY`) instead of the local on-disk store. New `internal/instancer.APIClient` (`List` / `Destroy`). The built-in `mctf instancer` daemon is now documented as deprecated — kept for offline local dev, removed later. Fully backward compatible: with no `instancer.url`, the local store/daemon path is unchanged.

- **`feat(monitoring)`: `mctf monitoring up` / `down`** — brings up the observability stack (Prometheus + Grafana + cAdvisor) via docker compose. `up` renders `monitoring/stack/` from the current config and challenge set — a full Prometheus config (self + cAdvisor + one job per instanced challenge, targeting `host.docker.internal` so targets are reachable from inside the container), a docker-compose with pinned images, and Grafana auto-provisioned with the Prometheus datasource and a container-overview dashboard. `--dry-run` prints the plan and compose command without touching disk; `down --volumes` also drops the data volumes. Ports, Grafana password, and retention are tunable under the `monitoring:` block in `mctf.config.yml`. See `docs/spec/monitoring.md`.

- **`feat(doctor)`: `D043` committed-secret scan** — `mctf doctor` warns when a tracked file assigns an `MCTF_*_{TOKEN,KEY,SECRET,WEBHOOK}` to a real-looking value (placeholders, env-refs, and `.example`/`.md`/`docs/`/`*_test.go` fixtures are ignored). Reports the location only, never the value. Scope is the working tree; a deep history scan is left to a dedicated tool.

- **`feat(doctor)`: advanced host checks D040–D042** — `mctf doctor` gained three new checks: DNS resolution (`D040`), free disk space (`D041`, warns < 15 GB / fails < 5 GB), and Docker storage driver (`D042`, warns on `vfs`).

- **`feat(validate)`: SEC004 capability allowlist** — `mctf validate` now enforces `SEC004`: `cap_add` lists containing privileged capabilities (`SYS_ADMIN`, `NET_ADMIN`, `SYS_PTRACE`, `SYS_MODULE`) are hard-failed unless `deploy.security_opts.allow_caps` explicitly allowlists them.

- **`feat(solve)`: `--against-instance` flag** — `mctf solve` can now be pointed at a live per-team instance. The solver script receives the instance's host-port mapping and the per-team flag is accepted in addition to the manifest's static flag.

- **`feat(platform)`: CTFd asset content-hash re-upload** — `mctf platform sync` now re-uploads CTFd assets when their content hash changes, not just when the filename changes. Prevents stale handout files on CTFd.

- **`feat(platform)`: `mctf platform configure` event metadata** — `mctf.config.yml` gained `event.description`, `event.start_at`, and `event.end_at` (RFC3339). `mctf platform configure` pushes them to CTFd as `ctf_description`, `start`, and `end` configurations alongside `ctf_name`, with date-time validation and dry-run preview.

- **`feat(deploy)`: immutable image-tag pinning** — `mctf deploy` now writes the resolved image tag **literally** into `docker-compose.mctf.yml` (e.g. `image: registry/evt-web-chall:a1b2c3d`) instead of a `${IMAGE_TAG}` variable. The generated compose is a self-contained, reproducible record of exactly what is deployed — no ambient env var required — which is what makes deterministic deploys and `--rollback` work. The tag is no longer threaded through the environment (`envForUnit` dropped `IMAGE_TAG`). Empty tag falls back to `:latest`. Closes #5.

- **`feat(deploy)`: GitOps state sync + rollback** — `mctf deploy` gained a rollback system. On failure, the previous compose state is restored from git history. Registry push is now gated on `registry.url` presence to avoid crashes in registry-less setups.

- **`feat(generate)`: `--json` output** — `mctf generate` and `mctf generate --check` support `--json` to emit a machine-parseable drift/apply report. Used by CI tooling.

- **`fix(kubernetes)`: deterministic NodePort mapping** — TCP challenges now expose `nodePort = node_port_base + (deploy.port − category range min)` (new `deploy.kubernetes.node_port_base`, default `30000`) instead of reusing `deploy.port`, which fell outside the stock `30000–32767` NodePort range. New rules `K001`/`K002`/`K003` (NodePort mapping, DNS-1123 name ≤ 63 chars, NodePort collisions).
- **`fix(deploy)`: kubernetes mode shares the deploy lock** — `mctf deploy --mode kubernetes` takes `.mctf/deploy.lock` (now created atomically with `O_EXCL`), rejects `--rollback`, validates `--mode` (`docker|ssh|kubernetes`, no silent ignore of docker/ssh overrides) and no longer mutates the loaded config.
- **`feat(kubernetes)`: pod security hardening** — Deployments now enforce `automountServiceAccountToken: false`, `allowPrivilegeEscalation: false`, opt-in capabilities via `deploy.security_opts.allow_caps`, and `seccompProfile: RuntimeDefault`.
- **`feat(kubernetes)`: TCP probes & startupProbe** — Added support for `type: tcp` socket probes, separate probe objects, and automatic `startupProbe` generation to eliminate CrashLoopBackOffs during slow startup.
- **`feat(kubernetes)`: auto-namespace & rollout status wait** — `KubeRunner` now automatically creates missing namespaces idempotently and waits for deployment rollouts (`kubectl rollout status`) before reporting deployment success.

### Distribution

- **`feat`: man pages** — a hidden `mctf gen-man <dir>` (cobra `GenManTree`) generates one man page per command. `make man` writes them to `manpages/`; releases generate them at build time and bundle them in the archives (under `man/`) and install them to `/usr/share/man/man1` in the `.deb`/`.rpm` packages. Not committed (they carry a build date), so no drift.

- **`feat`: goreleaser-based releases** — tagging `vX.Y.Z` builds cross-platform binaries (linux/macOS/windows × amd64/arm64), archives + checksums, Linux packages (`.deb`/`.rpm`), a Homebrew cask pushed to `MicroClub-USTHB/homebrew-tap`, a Scoop manifest pushed to `MicroClub-USTHB/scoop-bucket`, and a Docker image at `ghcr.io/microclub-usthb/mctf:<version>` (and `:latest`) for CI pipelines. Version/commit/date are injected into `cmd.*` via ldflags. See `docs/RELEASING.md`. The cask and Scoop manifest pushes are skipped automatically until `HOMEBREW_TAP_TOKEN` and `SCOOP_BUCKET_TOKEN` are configured, so releases work before the tap/bucket exist.

### Security

- `fix(infra)`: servers provisioned by `mctf infra` install `mctf-host-isolation.service`, which rejects new connections from docker bridge networks to the host (`INPUT`), so a compromised challenge container can no longer reach sshd, CTFd or databases through its gateway IP. Published ports, egress and DNS are unaffected. See `docs/spec/infra.md` (#78).
- `fix(deploy)`: `deploy.resources` (`cpu`, `memory`, `pids`) is now enforced in docker/ssh deploys and per-team instances as compose `cpus` / `mem_limit` / `pids_limit`; it was previously only honored on Kubernetes (#80).

### Fixes & Refactors

- `feat(instance)`: `mctf instance export` and `mctf instance link` connect an event to mctf-instancer; `spawn`, `flag` and `solve --against-instance` now match its real admin API, and `extend` says it is unsupported there. New guide: `docs/spec/instancer.md`.
- `fix(generate)`: instancer ids only use `a-z`, `0-9` and `-` (at most 45 characters), since they end up in hostnames and compose project names. `instance.toml` sets `disable_dynamic_flags` for static flags.
- `feat(platform)`: `event.current_wave` is honored: later waves are synced hidden. `challenge.links` appear in the description.
- `fix(platform)`: CTFd challenges are created hidden and revealed once complete; case-insensitive flags work; per-team flags registered by the instancer survive a sync; file names CTFd rewrites no longer cause a re-upload every time; a change of scoring type no longer breaks the challenge with a 500.
- `fix(rctf)`: use the admin API (`/api/v1/admin/challs`). The previous routes do not exist. Assets are uploaded, `--update` is required to overwrite, hidden and flagless challenges are not published, and `configure` reports that rCTF has no such API.
- `fix(deploy)`: `mctf deploy` validates the selected challenges first (`--skip-validation` to override), rebuilds changed sources without a registry, waits for `deploy.healthcheck` to answer, gives up on a challenge that keeps restarting after 180 s, deploys the others when one fails, and still starts the ingress. `down` also carries on past a failure.
- `fix(deploy)`: the deploy lock is an OS lock, released when the process dies, and names its holder (#81).
- `fix(build)`: every service with a `build` section gets its own image (`<event>-<category>-<slug>-<service>`); only one was built before.
- `fix(kubernetes)`: `_` in slugs becomes `-` (#82); compose files with several services are refused (`K004`) instead of deploying one of them; a built service runs the registry image.
- `fix(discover)`: a broken manifest stops `deploy`, `build` and `platform sync`; read-only commands warn. It used to be dropped silently.
- `fix(status)`: `status` and `logs` follow `deploy.mode` (docker, ssh, kubernetes), and a crashed or unhealthy container is no longer hidden by a running one.
- `fix(infra)`: Ctrl-C lets Terraform stop cleanly and save its state. Prompts react to Ctrl-C.
- `fix(instancer)`: a client disconnecting no longer aborts a spawn; expired instances are not handed out again; orphan containers are removed; `reap` keeps the record of an instance it could not stop; limits written as `deploy.resources.limits` no longer conflict.
- `fix(monitoring)`: drop the scrape jobs of instanced challenges, which could never be up.
- `fix(scaffold)`: the template's healthcheck uses `127.0.0.1` (`localhost` made every new service unhealthy), and each new service gets a free port.
- `feat(validate)`: new rules `U005`, `D010`, `K004` and `W013`; `SEC001` ignores static challenges.
- `fix(connection)`: one function (`internal/connection`) now builds the player-facing address for CTFd/webhook/rCTF sync, the generated CTFd manifest, `info`, `status` and the solver's `URL`. They disagreed, and sync sent `https://<sub>.<domain>:<port>`, which cannot work because published ports serve plain HTTP. HTTP services are now `https://<sub>.<domain>` behind the ingress or in kubernetes mode, and `http://<sub>.<domain>:<port>` otherwise. TCP services are `nc <sub>.<domain> <port>`; the generated manifest used to give `<domain>:<port>`, without the subdomain.
- `fix(platform)`: `platform configure` sends CTFd `start` / `end` as Unix seconds. RFC 3339 strings made every CTFd API request answer 500 until the configs were reset.
- `fix(platform)`: CTFd requests always declare `Content-Type: application/json`; without it CTFd redirected token-authenticated GETs to its HTML login page, so `platform sync` and `unsync` failed on a real instance.
- `fix(platform)`: CTFd asset sync reads `/api/v1/challenges/{id}/files`. The global file listing has no `challenge_id`, so remote files were never seen: a changed asset was uploaded next to the stale copy and a removed one was never deleted. Duplicate copies left by earlier syncs are now removed.
- `fix(kubernetes)`: registry images are pinned to the HEAD commit tag `mctf build --push` pushed, as in docker mode; with `:latest` the Deployment never changed and a rebuilt image was never rolled out.
- `fix(monitoring)`: Prometheus, Grafana and cAdvisor publish on `127.0.0.1` only (reach them through an SSH tunnel); they were reachable from anywhere with Grafana's default `admin` / `admin`.
- `fix(scaffold)`: `init challenge --archetype service` writes `deploy.port` into the compose port mapping, so a fresh scaffold passes `validate` (D001).
- `fix(status)`: the state has its own column; long compose project names used to cut it off.
- `fix(cli)`: `mctf init` suggests `mctf init challenge`, and doctor D021 names `platform sync` as the command that needs `MCTF_CTFD_TOKEN`.
- `fix(instancer)`: the instance store is locked across processes (`flock`) and reloaded before each write, so concurrent spawns no longer lose instances or resurrect deleted ones (#79).
- `fix(infra)`: the firewall opens the instancer host-port range (`30000-32999`) when the event has instanced challenges (#77).
- `fix(instance)`: `mctf instance spawn` works with a relative event directory, and `--host-port-range` accepts a single port (`31337-31337`) and rejects ports outside 1-65535.
- `fix(cmd)`: commands receive a context cancelled on SIGINT/SIGTERM.
- `fix(build)`: OCI image references are lowercased; uppercase slugs are rejected.
- `fix(validate)`: `SEC003` exempts jail runtime images (`redpwn/jail`), which start as root and drop privileges per connection.
- `fix(examples)`: `pwn/baby-overflow` builds and runs again (`ghcr.io/redpwn/jail`, `libc6-dev`, pinned `linux/amd64`, `privileged` allowlisted, a root filesystem in `/srv`, flag read at its in-jail path). Jailed challenges need `kernel.apparmor_restrict_unprivileged_userns=0` on Ubuntu 23.10+ hosts; see `docs/spec/infra.md`.
- `feat`: `go install github.com/MicroClub-USTHB/mctf-cli/cmd/mctf@latest` installs a binary named `mctf`, and `mctf version` reports the module version for such builds.

- `fix(k8s)`: Challenge IDs separator normalized with forward slashes (`category/slug`) on every OS, preventing Windows backslash regressions in manifest generators and labels.
- `fix(infra)`: Propagate cobra context to Terraform executions, normalize SSH key paths (`~` expansion), and fix macOS `/var` vs `/private/var` symlink comparison in tests.
- `fix(generate)`: `PrometheusConfig` no longer mutates the caller's challenge slice (defensive copy before sort).
- `fix(generate)`: Asset paths normalised with `filepath.ToSlash` — fixes Windows path separator in generated YAML.
- `refactor(generate)`: `Apply()` signature cleaned — removed the always-empty `removed []string` return value; stale-file cleanup is the explicit responsibility of `CleanStale()`.
- `fix(deploy)`: Registry/translate path gated on `registry.url` presence.
- `fix(generate)`: `shouldEmitPrometheus()` guard added — `monitoring/prometheus.yml` is no longer emitted for static-only events.

### Tests & CI

- `test(e2e)`: `TestE2E_InstancedJail` spawns `pwn/baby-overflow` through the local instancer on linux/amd64, checks its memory limit and talks to the jail over TCP.
- `ci`: golangci-lint v2.15.0 built with the runner's Go (Go 1.27 support); new `govulncheck` and goreleaser `check` + `--snapshot` jobs on every PR; the release workflow re-runs vet, tests and govulncheck before publishing. goreleaser config migrated off deprecated properties (`dockers` → `dockers_v2` built with buildx, cask `hooks.post.install` → `install_steps`).

- `test(e2e)`: Added dedicated end-to-end integration test suite (`e2e/`) exercising the full lifecycle: validate → generate → build → scan → deploy → solve → down against a live Docker daemon.
- `ci`: Atomic coverage profiling with step summaries, artifact uploads, Codecov integration, and a dedicated `e2e` pipeline job.
- `test(generate)`: First unit tests for `internal/generate` — `TestPrometheusConfig` (6 table-driven cases, golden YAML) and `TestShouldEmitPrometheus` (5 cases). Package went from `[no test files]` to covered.
- `test(instancer)`: Tests for per-team dynamic flag minting in `lifecycle_test.go`.
- `test(init)`: Prompt injection tests for `promptString` and `promptChoice`.
- `test(deploy)`: `Plan` defaults verified for docker-compose path resolution.

### Docs

- README, `docs/commands.md`, `architecture.md` and `BACKLOG.md` brought in line with the shipped commands: every command and its flags, the MCTF Instancer setup, and `mctf instance extend` being local only.
- `docs/spec/infra.md`: Documented `mctf infra plan|apply|destroy` with Terraform templates, firewall configurations, and provider specs.
- `docs/spec/platforms.md`: Documented the `Platform` interface with `ctfd`, `rctf`, and generic `webhook` contracts.
- `docs/spec/derived-files.md`: Added §6 documenting `monitoring/prometheus.yml` shape and generation rules.
- `docs/spec/repository-layout.md`: Added `monitoring/` to the event repo tree.
- `docs/spec/validation.md`: Added `D040`–`D042` (doctor), `SEC004` capability allowlist, `A010`/`A011` (dynamic flag rules).

---

## v1 — Phase 0 (initial spec)

First locked version of the on-disk contract. Status: **implemented** (see v0.1 for what shipped on top of this baseline).

### Scope

- **Author manifest** (`challenge/challenge.yml`) shape inspired by [MCTF 5.0](https://github.com/MicroClub-USTHB/MCTF-5.0-Challenges); existing MCTF 5.0 challenges port over with zero changes.
- **Auto-generated derived files** at the challenge root (`challenge.yml` for CTFd, `instance.toml` for the MCTF instancer).
- **Event config** (`mctf.config.yml`) — new in MCTF.
- **Profiles** — `simple`, `instanced`, `pro` (curated presets).
- **Plugin lifecycle hooks** declared but not yet wired (delivered in v0.2 of the CLI).

### Categories

- 10 core categories locked: `web`, `pwn`, `crypto`, `reverse`, `forensics`, `osint`, `misc`, `ai`, `hardware`, `jailbreak`.
- 12 extended categories opt-in: `stego`, `mobile`, `blockchain`, `network`, `ppc`, `realistic`, `cloud`, `iot`, `sysadmin`, `defensive`, `welcome`, `quiz`.
- Custom categories declarable per-event in `mctf.config.yml`.

### Improvements over MCTF 5.0 conventions baked into v1

- `difficulty` is a locked enum (`easy|medium|hard|extreme`) instead of a free string.
- Per-category port-range validation **enforced** (was designed but disabled in MCTF 5.0).
- Static-flag image-leak guard: scans `challenge/src/**` for the literal flag string.
- Event-wide subdomain and flag uniqueness checks.
- `schema:` version field on the manifest (v1).
- Description length cap (4000 chars, CTFd column limit).
- `hints[]` structured form on the manifest (in addition to `solution/hints.md`).
- `solution/solve.{sh,py}` optional smoke-test runner integration.

### Reserved (not yet enforced in v1)

- Multi-flag challenges (deferred to v0.2).
- Multi-author `author: [...]` (deferred to v0.2).
- Dynamic / per-team flag plugin (`flag.type: dynamic`) — schema slot reserved, runtime in v0.2.

### Sources

- Reference repo: `/Users/mac/MCTF-5.0-Challenges` (MCTF 5.0 by MicroClub USTHB).
- Validator inspiration: `MCTF-5.0-Challenges/.github/scripts/validation/src/`.
- Discrepancies and improvements catalogued in [validation.md](./validation.md).
