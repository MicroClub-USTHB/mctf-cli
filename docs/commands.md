# MCTF CLI — Commands

Everything below is shipped on `develop`. One binary (`mctf`) takes a CTF event
repo from scaffolding → validation → build → deploy → platform sync.

## Deploy modes (all three shipped)

`mctf deploy` / `mctf down` support three modes via `deploy.mode` in
`mctf.config.yml` or `--mode`:

| Mode | What it does |
| --- | --- |
| `docker` (default) | `docker compose up -d` locally. Publishes host ports. With `deploy.docker.ingress: traefik` it also runs Traefik on :80/:443, serving each HTTP service at `https://<subdomain>.<domain>` (Let's Encrypt with `acme_email`). Best for local dev / single machine. |
| `ssh` | scp the compose tree to a remote host and run compose over SSH. Supports wait-for-healthy, `IdentitiesOnly`, key-perm checks, and `ProxyJump`. For a single VPS. The Traefik ingress runs on the remote host too. |
| `kubernetes` | Generate Deployment/Service/Ingress manifests and `kubectl apply`. Deterministic NodePorts, pod-security hardening. For a cluster. |

Deploys use **immutable pinned image tags** (built by `mctf build`), enabling
deterministic deploys and `deploy --rollback`.

## Core workflow

| Command | Purpose |
| --- | --- |
| `mctf init` | Scaffold a new event repo (`--slug`, `--domain`, `--profile simple\|instanced\|pro`, `--non-interactive`, `--force`) |
| `mctf init challenge <cat>/<slug>` | Scaffold a challenge (`--archetype service\|instanced`, default static; `--name`, `--author`, `--difficulty`, `--force`) |
| `mctf validate` | Validate the repo against the MCTF spec |
| `mctf generate` | (Re)generate derived files (CTFd manifest, instance.toml, CSV, index.json); `--check` for CI, `--clean` removes stale ones, `--json` for tooling |
| `mctf build` | Build container images for deployable challenges (`--category`, `--slug`, `--sha`, `--no-cache`, `--push`, `--scan-vulns` with `--vuln-severity`) |
| `mctf deploy` / `mctf down` | Bring challenges up / down (both: `--category`, `--slug`, `--mode`, `--dry-run`; deploy: `--rollback`, `--skip-validation`, `--push-tags`; down: `--volumes`). One failing challenge does not stop the others; the command still exits 1 |
| `mctf doctor` | Preflight: verify repo + host are deploy-ready (`--skip-env` skips the host checks) |
| `mctf release` | Prepare, validate, and draft release notes from conventional commits (`--dry-run`) |

## Monitoring

| Command | Purpose |
| --- | --- |
| `mctf monitoring up` | Render + start Prometheus + Grafana + cAdvisor (per-container metrics). `--dry-run` writes nothing |
| `mctf monitoring down` | Stop the stack (`--volumes` drops data) |

## Infrastructure

| Command | Purpose |
| --- | --- |
| `mctf infra plan` | Render the Terraform config for the event server (Hetzner or DigitalOcean VPS) from the `infra` block and run `terraform plan`. `--dry-run` renders without running Terraform |
| `mctf infra apply` | Render + `terraform apply` (`--auto-approve`) |
| `mctf infra destroy` | `terraform destroy` what was applied (`--auto-approve`) |

## Per-team instancer

Setup guide: [`spec/instancer.md`](spec/instancer.md).

| Command | Purpose |
| --- | --- |
| `mctf instancer serve` | Run the per-team instancer daemon (local dev; deprecated) (`--addr`, `--reap-interval`, `--quiet`) |
| `mctf instance spawn` | Spawn a per-team instance (remote when `instancer.url` is set, else local). `--team` is required: a CTFd user id when remote. `--flag` and `--host-port-range` are local only |
| `mctf instance list` / `mctf instance ps` / `mctf instance flag` | Inspect live instances (remote when `instancer.url` is set, else local) |
| `mctf instance extend` | Bump a local instance's expiry (`--by`, default 15m) |
| `mctf instance export <dir>` | Copy the instanced challenges into mctf-instancer's challenges directory |
| `mctf instance link` | Tell mctf-instancer which CTFd challenge each per-team flag belongs to |
| `mctf instance destroy` / `mctf instance reap` | Tear down one instance (remote or local; `--force` and `--volumes` apply to local ones) / all expired local instances |

## Platform (CTFd / rCTF / webhook)

Target picked by `platform.type` (`ctfd`, `rctf`, `webhook`); `--insecure-http` allows plain `http://` webhook URLs. See [`spec/platforms.md`](spec/platforms.md).

| Command | Purpose |
| --- | --- |
| `mctf platform sync` | Sync challenges to the configured platform (CTFd: re-uploads assets on content change; rCTF: syncs challenges/scoring/flags; webhook: POSTs a full snapshot). Existing challenges are skipped unless `--update` is set (`--category`, `--slug`, `--dry-run`) |
| `mctf platform unsync` | Remove a challenge from the platform (CTFd, rCTF, webhook) (`--yes`, `--dry-run`) |
| `mctf platform configure` | Sync event-level config (name, description, start, end; not on rCTF) |

## Inspect

| Command | Purpose |
| --- | --- |
| `mctf list` | List challenges with archetype, difficulty, wave, and filter on them (`--category`, `--archetype`, `--difficulty`, `--wave`) |
| `mctf status` | Runtime state for every challenge, on the local docker, the ssh host or the cluster (`deploy.mode`) (`--timeout`) |
| `mctf info` | Derived facts for one challenge (`--all` for all) |
| `mctf event` | Event-wide summary |
| `mctf categories` | Active category catalog |
| `mctf logs` | Stream a deployed challenge's logs, wherever `deploy.mode` runs it (`--follow`, `--tail`) |
| `mctf solve` | Run a challenge's solver and verify the flag (`--all`, `--category`, `--timeout`, `--against-instance`) |

## Utilities

| Command | Purpose |
| --- | --- |
| `mctf gen-man <dir>` | Generate Unix man pages for all commands into the target directory |
| `mctf completion [bash\|zsh\|fish\|powershell]` | Generate shell completion scripts |
| `mctf version` | Display binary version, git commit, and build date |

## Challenge archetypes

- **static** — `need_deploy: false`. No container.
- **service** — `need_deploy: true`, fixed shared instance. Handled by `deploy`.
- **instanced** — `need_deploy: true` + `dynamic_instances: true`. Spawned per-team by the instancer, skipped by `deploy`.
