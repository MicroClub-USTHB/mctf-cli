# Running per-team instances

Instanced challenges (`deploy.dynamic_instances: true`) are not started by
`mctf deploy`. For a real event they run on
[mctf-instancer](https://github.com/MicroClub-USTHB/mctf-instancer), which gives
players a page to start, extend and stop their instance.

## Setup

1. In `mctf.config.yml`, set `instancer.url` to the public URL of the instancer.
2. Copy the challenges into its challenges directory:

   ```
   mctf instance export ../mctf-instancer/challenges
   ```

   This writes `<id>/instance.toml` and `<id>/challenge/`, never the solution.
   Re-run it after changing a challenge, then restart the instancer.
3. In the instancer's `.env`:

   | Variable | Value |
   | --- | --- |
   | `AUTH_MODE` | `ctfd` |
   | `CTFD_URL`, `CTFD_API_KEY` | the platform and an admin token |
   | `ADMIN_KEY` | a random key, exported as `MCTF_INSTANCER_ADMIN_KEY` for mctf |
   | `FLAG_PREFIX` | same as `event.flag_prefix` |
   | `DYNAMIC_FLAGS_ENABLED` | `true` if any flag is `dynamic: true` |
   | `PORT_RANGE_START`, `PORT_RANGE_END` | `30000`, `40000` |

   The port range matters on a shared host: the compose default starts at
   10000 and overlaps the ports of `service` challenges (10000-17999).
4. Publish the challenges, then tell the instancer which CTFd challenge each
   per-team flag belongs to:

   ```
   mctf platform sync
   mctf instance link
   ```

   Repeat both when a challenge is added or recreated on CTFd.
5. Check one challenge end to end. `--team` takes a CTFd **user** id:

   ```
   mctf instance spawn web/cub3 --team 2
   mctf instance list
   mctf solve --against-instance <instance-id>
   mctf instance destroy <instance-id>
   ```

## Per-team flags

With `flags: [{ dynamic: true, case_sensitive: true }]` the instancer makes a
flag per team, writes it over the `<prefix>{...}` placeholder found in the
challenge files, and registers it on CTFd. The challenge must therefore ship a
placeholder such as `mctf{placeholder}`. A team that spawns again keeps its flag.

With a static flag, `instance.toml` sets `disable_dynamic_flags = true` and the
flag of the manifest is the one CTFd expects.

## Limits

- The admin API cannot extend an instance: players do it from the page.
- The instancer's Traefik mode expects its own Traefik. Do not run it on a host
  where `deploy.docker.ingress: traefik` already holds ports 80 and 443.
