# Head-Control

[![CI](https://github.com/Panagiotis1226/Head-Control/actions/workflows/ci.yaml/badge.svg)](https://github.com/Panagiotis1226/Head-Control/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/Panagiotis1226/Head-Control)](https://github.com/Panagiotis1226/Head-Control/releases)
[![Container](https://img.shields.io/badge/ghcr.io-head--control-blue?logo=docker)](https://github.com/Panagiotis1226/Head-Control/pkgs/container/head-control)
[![License](https://img.shields.io/badge/license-AGPL--3.0-green)](LICENSE)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-support-ff5e5b?logo=kofi&logoColor=white)](https://ko-fi.com/panagiotis1226)

**A self-hosted admin console for [headscale](https://github.com/juanfont/headscale) v0.29.x** — the
Tailscale control-plane experience, for your own coordination server.

> **Headscale 0.30? Testers wanted.** Pre-releases of Head-Control 0.3 for headscale 0.30 are
> ready to test: image `ghcr.io/panagiotis1226/head-control:hs-v0.30`, documentation on the
> [`headscale-0.30` branch](https://github.com/Panagiotis1226/Head-Control/tree/headscale-0.30).
> Whatever breaks or reads wrong, please
> [open an issue](https://github.com/Panagiotis1226/Head-Control/issues/new/choose).

Not to be confused with [HeadControl](https://github.com/ahmadzip/HeadControl), a different project
(a minimal dashboard built with Go and HTMX).

- **One `docker-compose.yaml` to deploy.** Prebuilt multi-arch image on ghcr.io — no cloning, no building.
- **The headscale API key never touches your browser.** Head-Control's Go backend holds it
  server-side and proxies everything same-origin — no CORS setup, no key in localStorage
  (the two problems that plague most headscale UIs).
- **Complete API coverage.** Every one of headscale v0.29.x's 29 REST operations is wired into the
  UI — machines, users, routes, pre-auth keys, API keys, policy, registration approval, health.
- **ACL editing in both policy modes.** `database` mode saves through the API; `file` mode writes
  the mounted policy file atomically and reloads headscale via an opt-in Docker integration.
- **ACLs Beta: a visual policy editor.** Rules, groups, tag owners, hosts, grants, SSH, node
  attributes, auto-approvers and policy tests as forms and chips instead of JSON, with
  named/disable-able rules. Saves are applied as a minimal patch on the HuJSON document, so
  hand-written comments survive.
- **Honest about limits.** Where headscale has no server-side support (webhooks, user roles,
  tailnet lock, …), the UI says so instead of pretending.

![Head-Control dashboard — fleet overview with health warnings for offline subnet routers](docs/screenshots/dashboard.png)

> **Compatibility:** Head-Control 0.x targets **headscale v0.29.0 – v0.29.9** (tested against
> v0.29.9). Headscale 0.26–0.28 are unsupported (different node/key APIs). Headscale 0.30 changes
> the API fundamentally (gRPC removal, new error format); it is supported by the Head-Control 0.3
> pre-releases (see above), not by 0.2.
> The UI detects your server version at runtime and warns on mismatch.

## Quick start

```bash
# 1. On your headscale host, mint an API key:
headscale apikeys create

# 2. Hash your admin password (recommended over plain ADMIN_PASSWORD):
docker run --rm -i ghcr.io/panagiotis1226/head-control:latest hash-password

# 3. Grab the compose file, fill in the environment, and start:
curl -LO https://raw.githubusercontent.com/panagiotis1226/head-control/main/deploy/docker-compose.yaml
docker compose up -d
```

Open `http://your-host:8000`, log in with your admin password, done. Put a TLS reverse proxy in
front for production (`BASE_PATH=/admin` lets it share your headscale domain — see
`deploy/examples/full-stack/` for a complete headscale + Head-Control + Caddy stack).

### Step-by-step: fresh VPS, ~5 minutes

New to Docker or self-hosting? Here is every command, spelled out. You need a VPS that can reach
your headscale server (v0.29.x). *No headscale yet either?* Skip this and use
[`deploy/examples/full-stack/`](deploy/examples/full-stack/) instead — one compose file that runs
headscale + Head-Control + automatic HTTPS together.

**1. Install Docker** (skip if you have it):

```bash
curl -fsSL https://get.docker.com | sh
```

**2. Create a headscale API key.** Run this where headscale runs:

```bash
headscale apikeys create --expiration 90d
# if headscale runs in Docker:
#   docker exec <headscale-container> headscale apikeys create --expiration 90d
```

Copy the key it prints — it is shown only once.

**3. Download the compose file** into a fresh directory on your VPS:

```bash
mkdir head-control && cd head-control
curl -LO https://raw.githubusercontent.com/panagiotis1226/head-control/main/deploy/docker-compose.yaml
```

**4. Hash the password** you'll use to log in to the UI (type it when prompted):

```bash
docker run --rm -i ghcr.io/panagiotis1226/head-control:latest hash-password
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
| `HEADSCALE_API_KEY` (or `_FILE`) | ✔ | — | From `headscale apikeys create` |
| `ADMIN_PASSWORD_HASH` or `ADMIN_PASSWORD` (or `ADMIN_PASSWORD_FILE`) | ✔ | — | UI login; bcrypt hash preferred (`hash-password` subcommand). **Single-quote the hash in `.env`** (`'$2b$10$…'`) — compose interpolates `$` |
| `ADMIN_PASSWORD_MIN_LENGTH` | | `0` (off) | Refuse to start when a plaintext `ADMIN_PASSWORD` is shorter than this many characters. Cannot check `ADMIN_PASSWORD_HASH` |
| `PUBLIC_SERVER_URL` | | `HEADSCALE_URL` | Client-facing URL used in copyable `tailscale up` commands |
| `LISTEN_ADDR` | | `:8000` | Bind address |
| `BASE_PATH` | | `/` | Serve under a sub-path (e.g. `/admin`) — runtime, no rebuild |
| `DATA_DIR` | | `/data` | SQLite (sessions, audit log, policy history) |
| `COOKIE_SECURE` | | `true` | Set `false` only for plain-HTTP LAN use |
| `SESSION_LIFETIME` | | `12h` | A session ends after this long without use (each use extends it) |
| `SESSION_MAX_LIFETIME` | | `168h` | A session ends this long after login, however active it is |
| `TRUSTED_PROXIES` | | — | IPs/CIDRs of your reverse proxy (e.g. `127.0.0.1,172.18.0.0/16`). Only connections from these may set the client address via `X-Forwarded-For`; leave empty when there is no proxy |
| `POLICY_MODE` | | `auto` | `auto` \| `database` \| `file` |
| `POLICY_FILE_PATH` | | — | Mount headscale's policy file to enable file-mode ACL editing |
| `EXTRA_RECORDS_PATH` | | — | Mount headscale's `dns.extra_records_path` JSON to edit DNS records (hot-reloaded) |
| `HEADSCALE_CONFIG_PATH` | | — | Mount `config.yaml` read-only to display DNS/server settings |
| `DOCKER_SOCK` | | — | e.g. `unix:///var/run/docker.sock` — enables SIGHUP reload after file-mode saves (use [docker-socket-proxy](deploy/examples/file-mode/)) |
| `DOCKER_CONTAINER_LABEL` | | `me.headcontrol.target=headscale` | How the headscale container is found |
| `DOCKER_CONTAINER_NAME` | | — | Alternative to the label |
| `HEADSCALE_CA_FILE` | | — | Custom CA bundle for headscale's TLS |
| `HEALTH_INTERVAL` | | `30s` | Headscale health/version probe cadence |
| `LOG_LEVEL` / `LOG_FORMAT` | | `info` / `text` | Logging |

## ACL editing — the two policy modes

| headscale setting | What Head-Control does |
|---|---|
| `policy.mode: database` (recommended) | Full editor. Saves validate via `POST /policy/check` (against live users/nodes, including `tests`/`sshTests`), then apply instantly via `PUT /policy`. Nothing to mount. |
| `policy.mode: file` | Mount the policy file into Head-Control (`POLICY_FILE_PATH`, shared volume with headscale). Saves validate, write atomically (`.tmp` → fsync → rename, keeping a `.bak`), then reload headscale — automatically via SIGHUP when the Docker integration is configured, otherwise the UI shows the one manual command and keeps a "reload pending" notice until you confirm you ran it (headscale cannot report which policy it has loaded). |

Every save — and any change made outside the UI — is snapshotted into a local version history with
diff and rollback (the newest 200 versions are kept). Rollback loads a version into the editor;
nothing applies without validation. If the policy changed since you opened the editor, saving
asks before overwriting instead of silently replacing the other change.

![ACL editor in database mode with version history and headscale 0.29 policy hints](docs/screenshots/acl-editor.png)

### ACLs Beta (structured editor)

**ACLs Beta** is a second tab next to Access Controls for the common day-to-day edits: a list of
rules (sources → destinations, protocol, ports) with an enable switch, plus tables for groups, tag
owners and hosts. Below the rules, collapsible sections cover the rest of the policy: grants
(including app capabilities such as Taildrive and `via` routing), SSH rules, node attributes,
auto-approved routes and exit nodes, policy tests and SSH tests, and `randomizeClientPort`.
Pickers suggest users, groups, tags (flagging tags assigned to devices but not declared), hosts and
autogroups. Changes accumulate in a draft and are applied in one reviewed save.

- Rule **names, descriptions and the disabled state are UI-local** — headscale's format has none —
  and live in Head-Control's database. A disabled rule is removed from the live policy and restored
  when re-enabled.
- Saves go through `PUT /api/policy/model`, which patches the HuJSON document rather than rewriting
  it: untouched entries, unknown fields, `#` notes and **comments are preserved**.
  Validation by headscale, mode handling and version history are the same as the raw editor.
- Concurrent edits are detected (`baseHash`); on a conflict you can reload or re-apply your draft on
  the newer version.

## Feature parity vs. the Tailscale admin console

| Tailscale console | Head-Control | Notes |
|---|---|---|
| Machines list, search, filters | ✅ | minus OS/client-version/posture columns — headscale has no client telemetry |
| Rename, tags, delete, expire key | ✅ | plus expire-at-time and never-expire (0.29 API) |
| Subnet route & exit-node approval | ✅ | concurrency-guarded (detects mid-air route changes) |
| Auto-approvers | ✅ | via policy; cross-referenced on the Routes page |
| Device approval queue | ⚠️ partial | headscale 0.29 has approve/reject/register APIs but **no pending-list endpoint** — codes are pasted in; pre-auth-key joins bypass approval |
| Users CRUD | ✅ | roles/invites/suspend/SCIM don't exist in headscale |
| ACL editor + syntax check + tests | ✅ | server-side validation incl. `tests`/`sshTests` |
| Visual ACL editor (rules, groups, tags, hosts, grants, SSH, node attributes, auto-approvers, tests) | ✅ beta | comment-preserving HuJSON patching; rule names/disable are UI-local |
| Policy version history + rollback | ✅ (UI-local) | headscale keeps no history; Head-Control snapshots every observed change |
| Backup and restore | ✅ | a script on the server takes headscale's database and keys, Head-Control's data, the compose file and `.env` into one encrypted archive and puts them back — machines stay registered; Settings → Backup downloads and restores Head-Control's own data and a readable export ([docs/backup.md](docs/backup.md)) |
| Auth keys / API keys | ✅ | show-once secrets; self-lockout guard when rotating the UI's own key |
| DNS: nameservers, MagicDNS, split DNS | 👁 display-only | no DNS API in headscale — config.yaml only (mount it for display) |
| DNS: custom records | ✅ | via `dns.extra_records_path` (hot-reloaded, no restart) |
| Webhooks, config-audit logs w/ diffs, flow logs | ❌ | no server-side support; Head-Control keeps its own audit log of UI actions |
| Tailnet lock, node sharing, HTTPS certs, Services | ❌ | Tailscale-proprietary control-plane features |

## Development

```bash
# backend (Go ≥1.27): all tests incl. the pinned v0.29.3 API contract test
go test ./...

# frontend (Node 26 + pnpm 12)
cd frontend && pnpm install && pnpm build

# full image
docker build -t head-control:dev .
```

The repository pins headscale's v0.29.3 OpenAPI spec at `testdata/headscale-v0.29.3.swagger.json`
(unchanged through v0.29.9); a contract test fails if the client and spec ever drift. A separate
workflow fails on known vulnerabilities in the Go toolchain, Go modules or shipped frontend
packages (`govulncheck`, `pnpm audit --prod`) on every pull request and once a week.

### Releases

Every push to `dev` publishes `ghcr.io/panagiotis1226/head-control:dev`. Its version follows the
newest heading in `CHANGELOG.md`, like a release: `0.2.0-dev` while `dev` holds unreleased work,
and plain `0.2.0` once `dev` and the release have the same content. To release, add a version
section to `CHANGELOG.md` (e.g. `## [0.2.1] — 2027-01-15`) and merge to `main`: the Release
workflow notices the new version, runs the tests, publishes the image (`0.2.1`, `0.2`, `latest`,
`hs-v0.29`), and creates the `v0.2.1` tag and GitHub Release from that changelog section. Merges
that don't add a version publish nothing. Versions with a suffix (`0.3.0-rc1`) are published as
pre-releases and never move `latest`.

Dependencies: Dependabot opens one grouped pull request a month per ecosystem (Go modules,
frontend packages, GitHub Actions, Docker base images) against `dev`; nothing merges on its own.
GitHub Actions are pinned to exact commits, and Dependabot keeps those pins current.

## AI disclosure

Most of Head-Control's code was written by **Claude** (Anthropic's AI) under the maintainer's
direction. The maintainer decides what is built and is responsible for what ships. Weigh that in
your own trust assessment, as with any dependency. What stands behind a release:

- every call to headscale is checked against headscale's published API document;
- CI runs the built image against a real headscale for every pull request, before anything reaches
  `main`;
- a vulnerability scan of the Go toolchain, modules and frontend packages runs on every push and
  weekly;
- the code has had security reviews; findings and fixes are in the changelog;
- releases are tested on a real deployment before they are published.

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
