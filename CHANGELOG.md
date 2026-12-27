# Changelog

All notable changes to Head-Control are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow
[SemVer](https://semver.org/).

## [Unreleased]

### Changed
- **The backup script finds its containers by their image, not by a fixed name.** A Head-Control
  started by compose is called `<project>-head-control-1`, which the script did not find on its
  own. If it finds none or several, `--headscale-container NAME` and `--head-control-container
  NAME` say which.
- **`--container NAME`** takes another container along, such as a reverse proxy: its volumes,
  mounted files and compose file. It is copied while it runs and restarted after a restore.
- **The backup script guides you.** Run without arguments it shows a menu — make a backup, show
  what one would take, look into a file, restore — and asks for what it needs, offering the other
  containers and the backup files it finds. `plan` shows what a backup would take and changes
  nothing. Help is one screen, with `help backup`, `help restore`, `help examples` and `help all`
  behind it. A guided backup ends with the command that repeats it without questions.

## [0.2.4] — 2026-12-26

Backup and restore. Nothing to do when upgrading from 0.2.3.

### Added
- **A backup script for the whole installation**, `deploy/backup/head-control-backup.sh`, run on
  the server. It finds headscale and Head-Control (in Docker, as a systemd service, or stopped and
  started by commands you give), copies headscale's database, private keys and config,
  Head-Control's data, the compose file and `.env` into one archive, and restores them. The
  archive is encrypted with a passphrase unless you say otherwise. After a restore the machines of
  the tailnet are still registered and its keys still valid — tested with a real client, which was
  online again within seconds after everything on the server had been deleted and restored. What a
  restore replaces is moved aside, not deleted. See [docs/backup.md](docs/backup.md).
- **Settings → Backup.**
  - *Download backup*: Head-Control's own data in one file — audit log, policy and DNS record
    history, key labels, rule names. No passwords, keys or login sessions are in it.
  - *Restore from a backup*: Head-Control says what the file holds and, once confirmed, replaces
    its history with it, entirely or not at all. You stay logged in; headscale is not touched.
  - *Download export*: a ZIP of readable files — users, machines, the policy with its comments, key
    lists without secrets, DNS records, Head-Control's history. A record to read, not to restore.
- CI backs up real headscale and Head-Control containers, deletes them with their volumes, restores
  them and checks that the API key, the user and the history are back.

## [0.2.3] — 2026-12-22

A new licence; the program itself is unchanged. Nothing to do when upgrading from 0.2.2.

### Licence
- **Head-Control is now open source under the GNU AGPL version 3**, instead of MIT with the
  Commons Clause. It stays free to use, change and self-host, personally or in a company. New:
  whoever offers a changed version to others, including as a hosted service, has to give them its
  source under the same licence; and selling is no longer forbidden. Releases up to 0.2.2 keep the
  licence they were published under.

### Changed
- Pointed at a headscale 0.30 server, the version warning now says where to go: the Head-Control
  0.3 pre-releases (image tag `hs-v0.30`). The About text and the docs say the same.
- The README asks for testers of the 0.3 pre-releases, points out the similarly named HeadControl
  project, and states the AI authorship together with what stands behind a release.

## [0.2.2] — 2026-12-22

### Security
- Built with Go 1.27.5, which fixes vulnerabilities in Go's `net/http`, `encoding/json` and
  `mime` packages. 0.2.1 was built with Go 1.27.4. `go.mod` now requires 1.27.5, so a build
  cannot fall back to the older toolchain.

### Changed
- Tested against headscale v0.29.9 (its API is unchanged from v0.29.8); the CI smoke test and
  the deployment examples use v0.29.9.

Nothing to do when upgrading from 0.2.1 beyond pulling the new image.

## [0.2.1] — 2026-12-07

### Fixed
- The rule list in ACLs Beta was pre-sized by adding two lengths together, which code scanning
  flags as a possible overflow in an allocation size. It is now sized from the policy's rules
  alone. No change in behaviour; nothing to do when upgrading from 0.2.0.

## [0.2.0] — 2026-12-07

### Upgrade notes
- **Behind a reverse proxy? Set `TRUSTED_PROXIES`** to the proxy's address or Docker network
  (for example `TRUSTED_PROXIES=172.18.0.0/16`). `X-Forwarded-For` is no longer believed from
  just any private address. Without the setting everything still works, but all visitors share
  one login rate limit; Settings shows a notice with the exact value to use. Direct access
  (no proxy) needs no change.
- Sessions now end 7 days after login however active they are (`SESSION_MAX_LIFETIME`), and
  changing the admin password logs everyone out at the next start.
- Plain-HTTP installs (`COOKIE_SECURE=false`) keep working unchanged.
- The oldest policy versions beyond the newest 200 are removed on first start.
- No database migration; rolling back to 0.1.3 is safe.

### Security
- The login rate limit could be bypassed by sending many requests at once (the limit was checked
  before a failure was recorded). Attempts are now counted before the password is verified, the
  request body is read first, and at most four password checks run at a time.
- 20 failed logins per minute from anywhere no longer block every login, which let anyone lock
  the administrator out. The limit is per client address (5/min; per /64 for IPv6; 20/min for
  loopback/private addresses); a burst of failures only slows further failures down.
- `X-Forwarded-For` is trusted only from the addresses in the new `TRUSTED_PROXIES` setting.
  Before, any client connecting from a private or loopback address could choose its own address.
  **If you run behind a reverse proxy, set `TRUSTED_PROXIES`** to its address or Docker network;
  otherwise all visitors share one login limit (a log line points this out).
- HTTP server read, write and idle timeouts; login request bodies are capped at 4 KiB.
- `Strict-Transport-Security` is sent when `COOKIE_SECURE=true`. Plain-HTTP installs
  (`COOKIE_SECURE=false`) are unchanged.
- Built with Go 1.27 (1.25 is end-of-life and has unpatched standard-library vulnerabilities,
  two of them reachable without logging in). All Go modules and frontend packages are on their
  current releases: React 19.3, React Router 7.18.7, Vite 8, Tailwind 4, TypeScript 7; the YAML
  parser moved from the archived `gopkg.in/yaml.v3` to the maintained `go.yaml.in/yaml/v4`.
  Images build on Node 26 and distroless Debian 13.
- CI runs `govulncheck` and `pnpm audit` and fails on known vulnerabilities.
- Sessions can now be ended: **Settings → Log out everywhere** ends every session on every
  device, and changing the admin password (or hash) ends them at the next start. Before, a
  stolen session kept working after a password change and the documentation wrongly said a
  restart ended sessions.
- A session ends at most 7 days after login however active it is (`SESSION_MAX_LIFETIME`); it
  used to renew forever while in use.
- The vulnerability scan also runs once a week on `main`, so advisories published between
  changes are noticed.
- The "CLI equivalent" commands in the audit log shell-quote names, tags and ids, so a value
  containing shell syntax cannot run as a second command when the line is pasted into a
  terminal. Registration auth IDs are stored shortened in the audit log and registration history.
- A startup warning is logged when `HEADSCALE_URL` is plain http to a host that looks public
  (the API key would travel unencrypted). Docker service names, private, loopback and tailnet
  addresses do not trigger it.
- New optional `ADMIN_PASSWORD_MIN_LENGTH`: refuse to start with a shorter plaintext
  `ADMIN_PASSWORD`. Off by default.
- Logins are recorded in the audit log with their source address: successful logins, wrong
  passwords, and sources that ran into the rate limit (one entry per source per minute). Before,
  a guessing attempt was only visible in the container log.
- GitHub Actions in the workflows are pinned to exact commits instead of movable version tags,
  so a re-pointed tag cannot run in the workflow that publishes images.

### Fixed
- An active session no longer drops exactly 12 hours after login: the cookie is renewed together
  with the session.
- Access Controls (raw editor): saving no longer silently overwrites a policy that changed since
  you opened it (another tab, ACLs Beta, the CLI). You are told, your text stays in the editor,
  and you choose whether to overwrite.
- The warning before expiring the API key Head-Control itself uses could be skipped by addressing
  the key by id instead of prefix (API only; the UI uses the prefix).
- Names containing characters such as spaces, `/` or `%` were escaped twice on the way to
  headscale and arrived mangled.
- `/assets/` returned a listing of the bundled frontend files; it now returns the app.
- Policy history, DNS record history and registration history no longer grow without bound: the
  newest 200 policy versions and 100 DNS snapshots are kept, registration history for 90 days.
- File mode (`policy.mode: file`): "reload pending" disappeared after a page refresh and a reload
  was reported as verified although headscale cannot confirm it. The pending state is now kept
  until the reload signal was delivered or you confirm a manual reload, and ACLs Beta shows it too.

### Changed
- Tested against headscale v0.29.8 (REST API and policy handling unchanged since v0.29.7); the CI
  smoke test runs a real v0.29.8.
- The deployment examples use headscale v0.29.8, and the Caddy example sets `TRUSTED_PROXIES`.
- Commits no longer carry `Co-Authored-By` trailers (see `AGENTS.md`); the README's AI disclosure
  no longer says they do.
- Settings shows a notice when logins arrive through a reverse proxy that is not listed in
  `TRUSTED_PROXIES`, with the value to set.
- The `:dev` image takes its version from the changelog like a release does: `0.2.0-dev` while
  `dev` holds unreleased work, and `0.2.0` once it has the same content as the release (a release
  then also publishes itself as `:dev`). Before, it trailed behind as `<last release>-dev`.
- Dependabot opens a monthly pull request per ecosystem (Go modules, frontend packages, GitHub
  Actions, Docker base images) against `dev`.
- Releases publish themselves: merging a new `CHANGELOG.md` version to `main` builds the image,
  tags the commit and creates the GitHub Release. Pushing a `v*` tag by hand still works.

## [0.1.3] — 2026-11-01

### Added
- ACLs Beta edits the whole policy: collapsible sections under the rules for grants (including
  app capabilities and `via`), SSH rules, node attributes, auto-approved routes and exit nodes,
  policy tests, SSH tests and `randomizeClientPort`. Entries are patched one by one, so untouched
  ones keep their comments, and unknown fields are carried over. Renaming a group or host also
  updates these sections.

### Changed
- Tested against headscale v0.29.7 (REST API unchanged since v0.29.3); the CI smoke test now runs
  a real v0.29.7.

### Fixed
- ACLs Beta refused policies containing `#`-prefixed metadata keys outside `acls` rules (allowed
  since headscale v0.29.4); they are now ignored by the editor and preserved on save.

## [0.1.2] — 2026-09-04

### Added
- **ACLs Beta** tab: a structured, NetBird-style editor for `acls` rules, `groups`, `tagOwners`
  and `hosts` next to the raw HuJSON editor. Rules get UI-local names, descriptions and an
  enable/disable switch (stored in Head-Control's database; disabled rules leave the live policy).
  Saves are applied as a minimal patch on the HuJSON document, so comments and formatting in
  hand-written policies survive. New endpoints `GET/PUT /api/policy/model` with optimistic
  concurrency (`baseHash`, 409 on drift). Other sections (`grants`, `ssh`, `autoApprovers`, …)
  are preserved untouched. Top-level keys are matched case-insensitively (`"ACLs"`, `"Groups"`, …)
  and patched under their original spelling, as headscale itself decodes them.
- Step-by-step VPS quick-start walkthrough in the README.
- Ko-fi funding link (`FUNDING.yml` + README Support section).
- Community files: security policy, issue templates, this changelog, README badges.
- UI screenshots (dashboard, ACL editor) in the README.
- `:dev` container image published from every push to the `dev` branch (`dev-image` workflow),
  stamped `<latest release>-dev`, for trying changes before a release.

### Changed
- Pre-release tags (`v0.1.2-dev`, `v0.2.0-rc1`, …) no longer move `:latest`, the `major.minor`
  tag or the `hs-v0.29` alias; only real release tags do.
- Repository renamed from `claude-head` to **`head-control`**; documentation URLs updated.
  Old links redirect.
- Go module path renamed to `github.com/panagiotis1226/head-control` to match (no public API —
  nothing imports this module).

### Fixed
- The "⋯" action menus on the Machines, Users and Keys tables were clipped by the table's scroll
  container on the last rows; they now render fully.

## [0.1.1] — 2026-08-13

### Fixed
- First-deploy failures: `/data` volume ownership now works with the `nonroot` user out of the
  box, and a Docker-Compose-mangled `ADMIN_PASSWORD_HASH` (unquoted `$` interpolation) is now
  detected at startup with a clear error instead of breaking logins silently.
- Startup race: headscale is probed synchronously on the first `/api/meta` call, so the UI no
  longer shows a transient "unreachable" state right after boot.
- Fresh `database`-mode headscale servers with a never-set policy no longer error on the ACL
  page.

## [0.1.0] — 2026-08-13

Initial release.

### Added
- Full admin UI for headscale **v0.29.x**: machines, users, subnet routes & exit nodes,
  pre-auth keys, API keys, device registration approval, DNS, health — all 29 REST operations.
- ACL editing in both policy modes: `database` (validate + apply via API) and `file`
  (atomic write to the mounted policy file, optional SIGHUP reload via scoped Docker
  integration).
- UI-local policy version history with diff and rollback.
- Session auth with bcrypt admin password, rate limiting, CSRF protection, audit log.
- Single distroless container (multi-arch, `nonroot`, `read_only`-compatible), one-file
  Docker Compose install, full-stack and file-mode deployment examples.
- Contract test pinned to headscale v0.29.3's OpenAPI spec; CI smoke test against a real
  headscale.

[Unreleased]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.4...HEAD
[0.2.4]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.3...v0.2.4
[0.2.3]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.3...v0.2.0
[0.1.3]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/Panagiotis1226/Head-Control/releases/tag/v0.1.0
