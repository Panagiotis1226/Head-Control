# Head-Control

[![CI](https://github.com/Panagiotis1226/Head-Control/actions/workflows/ci.yaml/badge.svg)](https://github.com/Panagiotis1226/Head-Control/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/Panagiotis1226/Head-Control)](https://github.com/Panagiotis1226/Head-Control/releases)
[![Container](https://img.shields.io/badge/ghcr.io-head--control-blue?logo=docker)](https://github.com/Panagiotis1226/Head-Control/pkgs/container/head-control)
[![License](https://img.shields.io/badge/license-AGPL--3.0-green)](LICENSE)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-support-ff5e5b?logo=kofi&logoColor=white)](https://ko-fi.com/panagiotis1226)

> **This is the `headscale-0.30` branch: pre-releases of Head-Control for headscale 0.30**, which
> is itself still in pre-release. It follows headscale's pre-releases and may change with each one.
> Images: `ghcr.io/panagiotis1226/head-control:hs-v0.30` (newest pre-release) and
> `:hs-v0.30-dev` (every push). For headscale 0.29, use the released Head-Control 0.2.x
> (`:latest`, [`main` branch](https://github.com/Panagiotis1226/Head-Control/tree/main)).
> Upgrading from 0.2.x: read the upgrade notes in [CHANGELOG.md](CHANGELOG.md) first.
>
> **Testers wanted.** If you run a headscale 0.30 pre-release, try the `:hs-v0.30` image against
> it: join a machine with an auth key and with an OAuth client, approve a device, edit the policy
> in ACLs Beta, open Settings → Headscale. Whatever breaks or reads wrong, please
> [open an issue](https://github.com/Panagiotis1226/Head-Control/issues/new/choose) with your
> headscale and Head-Control versions.

**A self-hosted admin console for [headscale](https://github.com/juanfont/headscale) 0.30** — the
Tailscale control-plane experience, for your own coordination server.

Not to be confused with [HeadControl](https://github.com/ahmadzip/HeadControl), a different project
(a minimal dashboard built with Go and HTMX).

- **One `docker-compose.yaml` to deploy.** Prebuilt multi-arch image on ghcr.io — no cloning, no building.
- **The headscale API key never touches your browser.** Head-Control's Go backend holds it
  server-side and proxies everything same-origin — no CORS setup, no key in localStorage
  (the two problems that plague most headscale UIs).
- **Built on headscale's own API.** Head-Control speaks `/api/headscale/v0`, the API headscale 0.30
  introduced: machines, users, routes, auth keys, API keys, policy, registrations, device approval,
  health. A contract test checks every call against headscale's published API document.
- **ACL editing in both policy modes.** `database` mode saves through the API; `file` mode writes
  the mounted policy file atomically and has headscale reload it — through its API, no Docker
  socket. Problems headscale finds in a policy are shown on the line they are on.
- **ACLs Beta: a visual policy editor.** Rules, groups, tag owners, hosts, grants, SSH, node
  attributes, auto-approvers and policy tests as forms and chips instead of JSON, with
  named/disable-able rules. Saves are applied as a minimal patch on the HuJSON document, so
  hand-written comments survive.
- **Honest about limits.** Where headscale has no server-side support (webhooks, user roles,
  tailnet lock, …), the UI says so instead of pretending.

![Head-Control dashboard — fleet overview](docs/screenshots/dashboard.png)

![Machines — badges for client updates and clients too old, and bulk actions on the selection](docs/screenshots/machines.png)

> **Compatibility:** Head-Control 0.3 pre-releases need **headscale 0.30** (tested against
> v0.30.0-beta.1). Headscale 0.29 and older do not have the API this version uses: the UI detects
> that at runtime and says so. See [docs/compatibility.md](docs/compatibility.md).

## Quick start

```bash
# 1. On your headscale host, mint an API key:
headscale api keys create

# 2. Hash your admin password (recommended over plain ADMIN_PASSWORD):
docker run --rm -i ghcr.io/panagiotis1226/head-control:hs-v0.30 hash-password

# 3. Grab the compose file, fill in the environment, and start:
curl -LO https://raw.githubusercontent.com/panagiotis1226/head-control/headscale-0.30/deploy/docker-compose.yaml
docker compose up -d
```

Open `http://your-host:8000`, log in with your admin password, done. Put a TLS reverse proxy in
front for production (`BASE_PATH=/head-control` lets it share your headscale domain — see
`deploy/examples/full-stack/` for a complete headscale + Head-Control + Caddy stack).

### Step-by-step: fresh VPS, ~5 minutes

New to Docker or self-hosting? Here is every command, spelled out. You need a VPS that can reach
your headscale server (0.30). *No headscale yet either?* Skip this and use
[`deploy/examples/full-stack/`](deploy/examples/full-stack/) instead — one compose file that runs
headscale + Head-Control + automatic HTTPS together.

**1. Install Docker** (skip if you have it):

```bash
curl -fsSL https://get.docker.com | sh
```

**2. Create a headscale API key.** Run this where headscale runs:

```bash
headscale api keys create --expiry 90d
# if headscale runs in Docker:
#   docker exec <headscale-container> headscale api keys create --expiry 90d
```

Copy the key it prints — it is shown only once.

**3. Download the compose file** into a fresh directory on your VPS:

```bash
mkdir head-control && cd head-control
curl -LO https://raw.githubusercontent.com/panagiotis1226/head-control/headscale-0.30/deploy/docker-compose.yaml
```

**4. Hash the password** you'll use to log in to the UI (type it when prompted):

```bash
docker run --rm -i ghcr.io/panagiotis1226/head-control:hs-v0.30 hash-password
```

**5. Create a `.env` file** next to the compose file with the key from step 2 and the hash from
step 4 — **keep the single quotes around the hash**, they are load-bearing:

```bash
cat > .env <<'EOF'
HEADSCALE_API_KEY=paste-your-api-key-here
ADMIN_PASSWORD_HASH='$2b$10$paste-your-hash-here'
EOF
```

**6. Point it at your headscale.** Open `docker-compose.yaml` and set `HEADSCALE_URL` to wherever
your headscale lives (e.g. `https://headscale.example.com`). If you'll open the UI over plain
HTTP for now (no TLS yet), also un-comment `COOKIE_SECURE: "false"` — otherwise the login cookie
is HTTPS-only and sign-in won't stick.

**7. Start it:**

```bash
docker compose up -d
```

**8. Log in.** Open `http://<your-vps-ip>:8000`, enter the password from step 4. Done.

For anything internet-facing, put TLS in front (Caddy makes this a 3-line config), remove the
`COOKIE_SECURE` override, and set `TRUSTED_PROXIES` to the proxy's address so the login rate limit
applies per visitor instead of to the proxy as a whole. If something misbehaves, `docker compose logs head-control` says why —
misconfiguration fails loudly with an explanation, not silently.

## Backup and restore

```bash
curl -fsSLO https://raw.githubusercontent.com/Panagiotis1226/Head-Control/main/deploy/backup/head-control-backup.sh
chmod +x head-control-backup.sh
sudo ./head-control-backup.sh                                # asks what to do, step by step
sudo ./head-control-backup.sh backup --out /root/backups     # or directly: one encrypted archive
sudo ./head-control-backup.sh restore /root/backups/<archive>
```

The script finds headscale and Head-Control on the server (in Docker or as a service) and copies
what they keep on disk: headscale's database, private keys and config, Head-Control's data, the
compose file and `.env`. After a restore the machines of the tailnet are still registered and the
keys still valid, which only a copy of headscale's own files can do. In the UI, **Settings →
Backup** downloads and restores Head-Control's own history and offers a readable export.
Details, scheduling and a restore on a new server: [docs/backup.md](docs/backup.md).

## Configuration (environment variables)

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `HEADSCALE_URL` | ✔ | — | How this container reaches headscale (e.g. `http://headscale:8080`) |
| `HEADSCALE_API_KEY` (or `_FILE`) | ✔ | — | From `headscale api keys create` |
| `ADMIN_PASSWORD_HASH` or `ADMIN_PASSWORD` (or `ADMIN_PASSWORD_FILE`) | ✔ | — | UI login; bcrypt hash preferred (`hash-password` subcommand). **Single-quote the hash in `.env`** (`'$2b$10$…'`) — compose interpolates `$` |
| `ADMIN_PASSWORD_MIN_LENGTH` | | `0` (off) | Refuse to start when a plaintext `ADMIN_PASSWORD` is shorter than this many characters. Cannot check `ADMIN_PASSWORD_HASH` |
| `PUBLIC_SERVER_URL` | | `HEADSCALE_URL` | Client-facing URL used in copyable `tailscale up` commands |
| `LISTEN_ADDR` | | `:8000` | Bind address |
| `BASE_PATH` | | `/` | Serve under a sub-path (e.g. `/head-control`) — runtime, no rebuild. Not `/admin` on headscale's own domain: headscale 0.30 uses it for device approval |
| `DATA_DIR` | | `/data` | SQLite (sessions, audit log, policy history) |
| `COOKIE_SECURE` | | `true` | Set `false` only for plain-HTTP LAN use |
| `SESSION_LIFETIME` | | `12h` | A session ends after this long without use (each use extends it) |
| `SESSION_MAX_LIFETIME` | | `168h` | A session ends this long after login, however active it is |
| `TRUSTED_PROXIES` | | — | IPs/CIDRs of your reverse proxy (e.g. `127.0.0.1,172.18.0.0/16`). Only connections from these may set the client address via `X-Forwarded-For`; leave empty when there is no proxy |
| `POLICY_FILE_PATH` | | — | Only for `policy.mode: file`: headscale's policy file, mounted here, to edit it. Mount the directory that holds it, not the single file |
| `EXTRA_RECORDS_PATH` | | — | Mount headscale's `dns.extra_records_path` file to edit DNS records (hot-reloaded). Must end in `.json`, `.hujson`, `.yaml` or `.yml` |
| `HEADSCALE_CA_FILE` | | — | Custom CA bundle for headscale's TLS |
| `HEALTH_INTERVAL` | | `30s` | Headscale health/version probe cadence |
| `LOG_LEVEL` / `LOG_FORMAT` | | `info` / `text` | Logging |

No longer used (0.2.x settings that headscale 0.30 made unnecessary; a warning is logged when one
is still set): `POLICY_MODE` (headscale reports its mode), `HEADSCALE_CONFIG_PATH` (the
configuration is read through the API), `DOCKER_SOCK`, `DOCKER_CONTAINER_LABEL`,
`DOCKER_CONTAINER_NAME` (the policy is reloaded through the API).

## ACL editing — the two policy modes

| headscale setting | What Head-Control does |
|---|---|
| `policy.mode: database` (recommended) | Full editor. Headscale checks a policy against its live users and nodes and runs its `tests`/`sshTests` as part of the save; nothing to mount. |
| `policy.mode: file` | Mount the directory with the policy file into Head-Control (`POLICY_FILE_PATH`, shared with headscale). A save is checked by headscale first (a dry run), written atomically (`.tmp` → fsync → rename, keeping a `.bak`), and then headscale is asked to reload it and answers with the policy in force. If the file on disk and the policy in force differ — a file changed by hand that headscale refused, or a mount that is not the file headscale reads — the UI says so and offers the reload again. |

Headscale reports which mode it runs in; nothing has to be configured. A policy headscale refuses
is shown with each problem on its line, and failed tests with what was expected.

Every save — and any change made outside the UI — is snapshotted into a local version history with
diff and rollback (the newest 200 versions are kept). Rollback loads a version into the editor;
nothing applies without validation. If the policy changed since you opened the editor, saving
asks before overwriting instead of silently replacing the other change.

![ACL editor in database mode with version history](docs/screenshots/acl-editor.png)

### ACLs Beta (structured editor)

**ACLs Beta** is a second tab next to Access Controls for the common day-to-day edits: a list of
rules (sources → destinations, protocol, ports) with an enable switch, plus tables for groups, tag
owners and hosts. Below the rules, collapsible sections cover the rest of the policy: grants
(including app capabilities such as Taildrive and `via` routing), SSH rules, node attributes,
auto-approved routes and exit nodes, policy tests and SSH tests, the DERP map and
`randomizeClientPort`. Pickers suggest users, groups, tags (flagging tags assigned to devices but
not declared), hosts and autogroups. Changes accumulate in a draft and are applied in one reviewed
save.

![ACLs Beta — rules, grants, tests and the DERP map as forms](docs/screenshots/acls-beta.png)

- Rule **names, descriptions and the disabled state are UI-local** — headscale's format has none —
  and live in Head-Control's database. A disabled rule is removed from the live policy and restored
  when re-enabled.
- Saves go through `PUT /api/policy/model`, which patches the HuJSON document rather than rewriting
  it: untouched entries, unknown fields, `#` notes and **comments are preserved**.
  Validation by headscale, mode handling and version history are the same as the raw editor.
- Concurrent edits are detected (`baseHash`); on a conflict you can reload or re-apply your draft on
  the newer version.

## Feature parity vs. the Tailscale admin console

| | |
|---|---|
| ![Creating an OAuth client with scopes and tags](docs/screenshots/oauth-client.png) | ![Headscale's configuration with its documentation](docs/screenshots/headscale-config.png) |
| OAuth clients: scopes per area, tags, the secret shown once | Settings → Headscale: the running configuration, searchable |

| Tailscale console | Head-Control | Notes |
|---|---|---|
| Machines list, search, filters | ✅ | with client OS and version, and "update available" |
| Machine details: Tailscale SSH, distribution, endpoints, relay latency, NAT | ✅ | what the client reports about itself and its network, from headscale's Tailscale-compatible API (`/api/v2`); the progress of a client update too |
| Rename, tags, delete, expire key | ✅ | plus expire-at-time and never-expire; every write is refused if the machine changed since it was opened |
| Subnet route & exit-node approval | ✅ | concurrency-guarded (detects mid-air route changes) |
| Auto-approvers | ✅ | via policy; cross-referenced on the Routes page |
| Device approval | ✅ | when headscale runs with `node.device_approval`: who waits, approve, take back; auth keys can be "preapproved" |
| Interactive registrations, SSH checks | ⚠️ by code | headscale has **no list of waiting requests** — the code the device shows is pasted in and looked up, then registered, approved or rejected |
| Users: create, edit, delete | ✅ | delete previews what goes; last seen / connected now; a click on a user shows its machines, auth keys and API keys; roles/invites/suspend/SCIM don't exist in headscale |
| Tags overview | ✅ | every tag a machine has or the policy defines, as headscale reports them; tags on machines that the policy no longer defines are pointed out |
| ACL editor + syntax check + tests | ✅ | server-side validation incl. `tests`/`sshTests` |
| Visual ACL editor (rules, groups, tags, hosts, grants, SSH, node attributes, auto-approvers, tests, DERP map) | ✅ beta | comment-preserving HuJSON patching; the forms hold back what headscale 0.30 refuses (checked against a real server in CI); capability buttons for Taildrive, peer relay, setec and TailSQL; rule names/disable are UI-local |
| Policy version history + rollback | ✅ (UI-local) | headscale keeps no history; Head-Control snapshots every observed change |
| Backup and restore | ✅ | a script on the server takes headscale's database and keys, Head-Control's data, the compose file and `.env` into one encrypted archive and puts them back — machines stay registered; Settings → Backup downloads and restores Head-Control's own data and a readable export ([docs/backup.md](docs/backup.md)) |
| Auth keys / API keys | ✅ | for users or tags; show-once secrets; revoked keys stay listed; an API key can record an owner; self-lockout guard when rotating the UI's own key; keys that headscale 0.32 may refuse are marked |
| OAuth clients | ✅ | scopes and tags; show-once secret with the ready-made token command and the `tskey-client-…?baseURL=` form that joins nodes |
| Remote client update | ✅ | "Update client" on a machine with an update; a refusal is shown with headscale's reason. Clients older than Tailscale 1.86 (which headscale 0.30 no longer lets connect) are marked |
| Bulk actions | ✅ | approve, update client, expire on selected machines — one paced request each, with a result per machine; delete stays single |
| Server configuration | 👁 display-only | Settings → Headscale: what headscale runs with, every key with headscale's own documentation, searchable; secrets are never sent by headscale |
| DNS: nameservers, MagicDNS, split DNS | 👁 display-only | set in headscale's config file; shown as headscale reports them, nothing to mount |
| DNS: custom records | ✅ | via `dns.extra_records_path` (hot-reloaded, no restart) |
| Webhooks, config-audit logs w/ diffs, flow logs | ❌ | no server-side support; Head-Control keeps its own audit log of UI actions |
| HTTPS certificates (`tailscale cert`) | 👁 display-only | headscale 0.30 supports them; switched on in its config file (`dns.certificates.enabled` with a DNS challenge provider) and shown under Settings → Headscale |
| Tailnet lock, node sharing, Services | ❌ | not available in headscale |

## Development

```bash
# backend (Go ≥1.27): all tests incl. the contract tests against headscale's API document
go test ./...

# the same client scenario against a real, throwaway headscale 0.30 (it replaces the policy)
HEADSCALE_LIVE_URL=http://127.0.0.1:8080 HEADSCALE_LIVE_API_KEY=hskey-api-… \
  go test -run '^TestLive$' ./internal/hsclient

# frontend (Node 26 + pnpm 12)
cd frontend && pnpm install && pnpm build

# full image
docker build -t head-control:dev .
```

The repository pins headscale's API document for the pre-release it targets at
`testdata/headscale-v0.30.0-*.yaml`. Contract tests check every request Head-Control sends and every
type it reads against it, and fail on any operation headscale adds or removes until someone decides
what to do about it. One scenario of everything Head-Control does with headscale runs against an
in-memory fake in the unit tests and against a real headscale container in CI. A separate
workflow fails on known vulnerabilities in the Go toolchain, Go modules or shipped frontend
packages (`govulncheck`, `pnpm audit --prod`) on every pull request and once a week.

### Releases

This branch (`headscale-0.30`) is not merged into `main` or `dev`. Every push publishes
`ghcr.io/panagiotis1226/head-control:hs-v0.30-dev`. Adding a pre-release section to `CHANGELOG.md`
(e.g. `## [0.3.0-alpha.2] — 2027-01-15`) publishes that pre-release: the image `0.3.0-alpha.2`, the
moving tag `hs-v0.30`, a git tag and a GitHub pre-release. A heading without a pre-release suffix
is refused here, so this branch never moves `latest`, `0.2`, `dev` or `hs-v0.29`.

When headscale publishes a newer pre-release: replace the API document under `testdata/`, set the
image tag in `.github/workflows/ci.yaml`, fix what the contract tests and the CI scenario report,
and cut the next pre-release.

Dependencies: Dependabot opens one grouped pull request a month per ecosystem (Go modules,
frontend packages, GitHub Actions, Docker base images) against `dev`; nothing merges on its own.
GitHub Actions are pinned to exact commits, and Dependabot keeps those pins current.

## AI disclosure

Most of Head-Control's code was written by **Claude** (Anthropic's AI) under the maintainer's
direction. The maintainer decides what is built and is responsible for what ships. Weigh that in
your own trust assessment, as with any dependency. What stands behind a release:

- every call to headscale is checked against headscale's published API document;
- CI runs the built image against a real headscale on every push;
- a vulnerability scan of the Go toolchain, modules and frontend packages runs on every push and
  weekly;
- the code has had security reviews; findings and fixes are in the changelog;
- joins, device approval, SSH checks and OIDC login were tested with real Tailscale clients.

Bug reports are very welcome.

## Support

If Head-Control is useful to you, you can support its development on
[Ko-fi](https://ko-fi.com/panagiotis1226) ☕ — appreciated, never required.

## License

[GNU AGPL v3](LICENSE) — open source. Free to use, change and self-host, personally or inside a
company. If you offer a changed version to others, including as a hosted service, you must give
them its source under the same licence.

Copyright © 2026 Panagiotis. Versions up to 0.2.2 and 0.3.0-alpha.4 were released under MIT with
the Commons Clause.
