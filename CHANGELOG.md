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

## [0.3.0-alpha.6] — 2026-12-26

Sixth pre-release for **headscale 0.30**: backup and restore. Built and tested against headscale
v0.30.0-beta.1; published as `ghcr.io/panagiotis1226/head-control:0.3.0-alpha.6` and under
`hs-v0.30`.

### Upgrade notes
- Nothing to do.

### Added
- **A backup script for the whole installation**, `deploy/backup/head-control-backup.sh`, run on
  the server. It finds headscale and Head-Control (in Docker, as a systemd service, or stopped and
  started by commands you give), copies headscale's database, private keys and config,
  Head-Control's data, the compose file and `.env` into one archive, and restores them. The
  archive is encrypted with a passphrase unless you say otherwise. After a restore the machines of
  the tailnet are still registered and its keys still valid — tested with a real client against
  headscale 0.30: it was connected again with its old key after everything on the server had been
  deleted and restored, and an OAuth client's old secret still got a token. What a restore
  replaces is moved aside, not deleted. See [docs/backup.md](docs/backup.md).
- **Settings → Backup.**
  - *Download backup*: Head-Control's own data in one file — audit log, policy and DNS record
    history, key labels, rule names. No passwords, keys or login sessions are in it.
  - *Restore from a backup*: Head-Control says what the file holds and, once confirmed, replaces
    its history with it, entirely or not at all. You stay logged in; headscale is not touched.
  - *Download export*: a ZIP of readable files — users, machines, the policy with its comments,
    auth keys, API keys and OAuth clients without secrets, tags, DNS records, the configuration
    headscale runs with (its secrets redacted by headscale), and Head-Control's history. A record
    to read, not to restore.
- CI backs up real headscale and Head-Control containers, deletes them with their volumes, restores
  them and checks that the API key, the user and the history are back.

### Fixed
- The tab bar of Settings was wider than a phone's screen; it scrolls sideways there now.

## [0.3.0-alpha.5] — 2026-12-22

Fifth pre-release for **headscale 0.30**: a new licence, no change to the program. Built and
tested against headscale v0.30.0-beta.1; published as
`ghcr.io/panagiotis1226/head-control:0.3.0-alpha.5` and under `hs-v0.30`.

### Upgrade notes
- Nothing to do.

### Licence
- **Head-Control is now open source under the GNU AGPL version 3**, instead of MIT with the
  Commons Clause. It stays free to use, change and self-host, personally or in a company. New:
  whoever offers a changed version to others, including as a hosted service, has to give them its
  source under the same licence; and selling is no longer forbidden. Releases up to 0.3.0-alpha.4
  keep the licence they were published under.

### Docs
- The README asks for testers and says what to try, points out the similarly named HeadControl
  project, and states the AI authorship together with what stands behind a release.

## [0.3.0-alpha.4] — 2026-12-22

Fourth pre-release for **headscale 0.30**: the results of a security review of this branch. It
found nothing serious — two low-severity bugs that came with the move to headscale's new API, and
hardening. Built and tested against headscale v0.30.0-beta.1; published as
`ghcr.io/panagiotis1226/head-control:0.3.0-alpha.4` and under `hs-v0.30`.

### Upgrade notes
- **The database files become readable by their owner only** (mode 600, set at start). With a
  bind mount for `/data`, a backup script that reads `headcontrol.db` as another host user now
  needs `sudo` or uid 65532.
- **`HEADSCALE_URL` has to be the final address.** A redirect is no longer followed: if a proxy
  redirects `http://` to `https://`, set the `https://` address. Settings and the start-up log
  name the target when this happens.
- If the audit log or the registration history may hold errors from a time headscale was
  unreachable (0.3.0-alpha.1 to -alpha.3), they can contain a registration code in full. A code is
  only useful while the device still waits; to be sure, clear the audit log under Settings.

### Security
- **A registration code could be stored in full.** When headscale did not answer, the error text
  named the whole request address, code included, and it went into the audit log, the
  registration history and the export. An unanswered call now names headscale's host and the
  reason only, and every error about a code shows its shortened form.
- **The shortened code is quoted in the "CLI equivalent"** of the audit log, like every other
  value. What is pasted as a code is not checked before it is sent, and its first characters were
  written into the command line as they were.
- **Profile pictures load only when asked for.** A picture comes from the address a user's
  identity provider gives; loading it tells that address your IP and when you opened the Users
  page. Initials are shown until "Show profile pictures" is ticked (remembered per browser).
- **Redirects from headscale are not followed**, so a server answering for headscale cannot send
  Head-Control's next request somewhere else.
- Every answer of the API is `Cache-Control: no-store`.
- `.` and `..` are refused as IDs, and the browser encodes every ID it puts into a request path.
- `go.mod` requires Go 1.27.5, which fixes vulnerabilities in Go's `net/http`, `encoding/json`
  and `mime` packages, so a build cannot fall back to an older toolchain. The 0.3.0-alpha.2 and
  -alpha.3 images were already built with 1.27.5.
- The release workflow accepts only `x.y.z-suffix` as a version, and the CI workflow runs with a
  read-only token.

### Docs
- A separate hostname for Head-Control is the safer setup than a path on headscale's domain;
  `docs/install.md` says why and shows the two Caddy sites. The full-stack example is unchanged.

## [0.3.0-alpha.3] — 2026-12-22

Third pre-release for **headscale 0.30**: three places where Head-Control did not yet follow
headscale 0.30, and the tests with real clients that alpha.2 left open. Built and tested against
headscale v0.30.0-beta.1; published as `ghcr.io/panagiotis1226/head-control:0.3.0-alpha.3` and
under `hs-v0.30`.

### Upgrade notes
- Nothing to do.

### Changed
- **User names may start with a digit**, as headscale 0.30 allows. The "New user" form applies
  headscale's own rule (letters and digits of any script, hyphens, dots, underscores, at most one
  `@`) and says which part of a name is wrong.
- **ACLs Beta knows `user:*@domain`** — every user with an email address at a domain. It is
  offered per domain of the known users and taken where headscale takes it (sources and
  destinations of rules, grants and SSH rules, auto-approvers, node attributes). It is held back
  where headscale refuses it: group members, tag owners and the source of a test.
- The start-up warning for `BASE_PATH=/admin` and the docs now say when headscale uses `/admin`:
  with device approval on (since headscale v0.30.0-beta.1 it answers 404 there otherwise).

### Tested
With real Tailscale clients (1.106) against headscale v0.30.0-alpha.1; nothing had to be fixed:
- **SSH check**: an SSH rule with `"action": "check"`, an SSH login from one client to another,
  the code from the URL the login prints pasted under Registrations. Head-Control showed who
  wants to reach which machine; after "Approve" the waiting login went through.
- **OIDC**: a headscale that logs users in through an identity provider (dex). The user appears
  as OIDC, named by its login, with no Edit (headscale's refusal, `user_managed_by_oidc`, is
  passed on); delete previews what goes; the machine shows "registered via OIDC" and the filter
  finds it; ACLs Beta offers the user by email and by `user:*@domain`, and a policy with it does
  what it says.
- **Client update**: with updates from the server allowed on the client, headscale passed the
  request on and the client's own refusal came back in full. A self-built client cannot replace
  itself, so an update that completes is still **not tested** — the one item left.
- CI checks the user-name rule and the `user:*@domain` rules against headscale v0.30.0-beta.1.

## [0.3.0-alpha.2] — 2026-12-22

Second pre-release for **headscale 0.30**: what headscale 0.30 added and alpha.1 did not have yet.
Built and tested against headscale v0.30.0-beta.1; published as
`ghcr.io/panagiotis1226/head-control:0.3.0-alpha.2` and under `hs-v0.30`.

### Upgrade notes
- **If Head-Control shares headscale's domain under `/admin`, move it.** Headscale 0.30 serves a
  page of its own at `/admin`: it sends a device that waits for approval there. Set
  `BASE_PATH=/head-control` and change the path in the reverse proxy to match (the full-stack
  example now does). Head-Control logs a warning at start while `BASE_PATH` is `/admin`. On a
  domain or port of its own nothing changes.
- Head-Control now also reads from headscale's `/api/v2` (see below). If something between
  Head-Control and headscale lets only some paths through, let `/api/v2/` through as well;
  without it everything works except the extra machine and user details.
- Nothing else to do: no new settings, no database migration.

### Added
- **OAuth clients** (Keys → OAuth clients): create with scopes chosen per area (no / read / read
  and write) and tags, list, revoke. The secret is shown once, with the command that gets a token
  and the `tskey-client-…?baseURL=…` command that joins a node with it. What headscale would
  refuse (write scopes without tags) is held back in the form.
- **Update client** on a machine headscale reports an update for. A refusal is shown with
  headscale's reason (not connected, updates from the server not allowed, the client refused, no
  answer). While an update runs the machine shows "updating…".
- **Clients too old for headscale 0.30** (older than Tailscale 1.86) get a badge and a filter.
- **Bulk actions** on selected machines: approve, update client, expire. One request per machine,
  paced below headscale's rate limit, with a result per machine. Delete stays a single action.
- **Machine details from headscale's `/api/v2`**: Tailscale SSH on or off (badge and filter),
  "shields up", the distribution, the endpoints peers can reach the machine at, its delay to the
  relay regions, what its network supports, and a warning for a NAT that makes direct connections
  unlikely.
- **Tags overview** (Machines → Tags): every tag a machine has or the policy defines, the machines
  per tag, and tags on machines that the policy no longer defines.
- **Users**: last seen or connected now; a click on a user opens its machines, auth keys and API
  keys; the machine count opens the Machines page filtered to that user.
- **API keys can record an owner.** The form says what that means: no limit on the key, and
  headscale deletes the key with the user.
- **"Use before 0.32" mark on keys.** Keys made by a headscale before 0.30 stop working in 0.32
  unless used once in between, and headscale does not say which keys are old. Head-Control
  remembers when it first reached headscale 0.30 and marks every working key made before that and
  not used since. A key made on 0.30 can carry the mark without needing it.
- **Settings → Headscale**: the configuration headscale runs with, read-only — a summary (policy
  mode, device approval, MagicDNS, OIDC, rate limit, TLS, trusted proxies), every key with
  headscale's own documentation, and a search. Headscale replaces secrets before it answers.
- **ACLs Beta — DERP map**: regions the policy adds (with their DERP servers), configured regions
  it removes, and "use only these". Saving changes one region at a time, so comments on the others
  survive.
- **ACLs Beta — grant capabilities**: buttons that fill in Taildrive, peer relay, setec secrets
  and TailSQL; TailSQL says what it still needs. A hint under Tag owners when headscale runs
  TailSQL without `tag:tailsql`.

### Changed
- **ACLs Beta holds back what headscale 0.30 refuses** in tests and SSH tests (a test from `*`, an
  autogroup or an address range; port ranges and lists; SSH tests to `autogroup:member`), in grant
  capabilities (unknown names under `tailscale.com/`, values that are no list, an empty `app`
  without ports) and in DERP regions, and warns about a test destination tag no machine has.
- Which API is used for what is now written down (docs/compatibility.md): `/api/headscale/v0` for
  everything it can do, `/api/v2` only for reads of what v0 does not report, `/api/v1` for the one
  call headscale has nowhere else (assigning missing addresses).
- The full-stack example serves the UI at `/head-control` instead of `/admin`.
- New screenshots in the README.

### Fixed
- In two dialogs a click on a label's text could press the first button inside the label.

### Tested
- CI runs every client call, and every policy rule the forms rely on, against a real headscale
  v0.30.0-beta.1 (dry runs for the rules, so nothing is stored).
- With a real Tailscale client (1.106) against headscale v0.30.0-alpha.1: joining with an auth
  key, joining with an OAuth client secret in the form the UI shows, device approval (wait,
  approve in the UI, client connects), and the refusal of a client update.
- Not tested with a real client: a client update that goes through, SSH check requests, OIDC
  users.

## [0.3.0-alpha.1] — 2026-12-22

First pre-release for **headscale 0.30**, built and tested against headscale v0.30.0-beta.1. It is
published from the `headscale-0.30` branch as `ghcr.io/panagiotis1226/head-control:0.3.0-alpha.1`
and under the moving tag `hs-v0.30`; `latest` stays on 0.2.x for headscale 0.29. Headscale 0.30 is
itself a pre-release and says its new API may still change, so expect further pre-releases here.

### Upgrade notes
- **This version needs headscale 0.30.** It uses the API that release introduced
  (`/api/headscale/v0`) and does not work with headscale 0.29; against an older server the UI names
  the version it found and says so. Upgrade headscale first — run `headscale check all <config>`
  with the new binary, it refuses settings 0.29 still accepted — then switch the image tag to
  `hs-v0.30`. To go back, switch the tag back to `latest` together with headscale.
- **Remove what is no longer used:** `POLICY_MODE`, `HEADSCALE_CONFIG_PATH`, `DOCKER_SOCK`,
  `DOCKER_CONTAINER_LABEL`, `DOCKER_CONTAINER_NAME`, the `config.yaml` mount, the Docker socket
  mount and the docker-socket-proxy service. Head-Control still starts with them set and logs a
  warning for each. Headscale now reports its policy mode and configuration, and reloads its
  policy, through its API.
- **File mode (`policy.mode: file`):** mount the directory that holds the policy file, not the
  single file, and keep `POLICY_FILE_PATH`. A save replaces the file, which a single-file bind
  mount does not follow; the UI tells you when headscale still serves another policy.
- **`EXTRA_RECORDS_PATH` must end in `.json`, `.hujson`, `.yaml` or `.yml`.** Headscale 0.30 takes
  the format from the extension and does not read other files; Head-Control will not write one.
- Head-Control's own data (`/data`: sessions, audit log, policy history, key notes) carries over
  unchanged. No database migration.
- Create API keys with `headscale api keys create` (was `headscale apikeys create`).

### Changed
- The headscale client is rewritten for API v0: paged lists, headscale's error codes and texts,
  and its conflict detection. One call (backfilling node addresses) has no v0 form and still uses
  the legacy `/api/v1`, which headscale plans to remove in 0.33.
- **Machines** show name and hostname as headscale 0.30 means them, the owner as a user or tags,
  and — new — the client's OS and version, an "update available" badge, and problems headscale
  reports for a node. Every write (rename, tags, routes, expiry, delete) carries the revision of
  the machine as it was shown: if it changed in the meantime, nothing is written and the page says
  so. This replaces Head-Control's own check, which only covered routes.
- **Tags:** a tagged machine needs at least one tag, and headscale only accepts tags the policy
  defines in `tagOwners`; the UI names the tags it refused. Key expiry now applies to tagged
  machines too.
- **Users** can be edited (name, display name, email), not just renamed. Deleting a user first
  asks headscale what would be removed — auth keys, API keys and, if you choose so, machines — and
  then removes exactly that, or nothing if something changed in between.
- **Auth keys** (0.29: pre-auth keys) need an expiry, can belong to tags instead of a user, and
  carry a description stored in headscale. Keys are revoked instead of expired or deleted: a
  revoked key stops working at once and stays listed with its state until headscale removes it.
  The notes Head-Control keeps per key are still there.
- **API keys** are revoked by ID. The key Head-Control itself uses is recognised by the ID
  headscale reports for it, so the lock-out guard no longer depends on the key's prefix.
- **Registrations:** the code is looked up before it is answered. The page shows which machine
  waits and offers what fits: a registration is registered to a user, an SSH check is approved.
  Headscale 0.30 refuses the wrong one, and the "legacy endpoint" switch is gone.
- **Policy, both editors:** the mode comes from headscale. In file mode a save is checked by
  headscale first, written, and reloaded through headscale, which answers whether the policy is in
  force; "reload pending" now means the file on disk differs from the policy in force.
- **ACLs Beta and the editor hints** follow what headscale 0.30 accepts: tags, `autogroup:member`
  and `autogroup:tagged` as tag owners; one port or range per grant `ip` entry; no
  `autogroup:member` as an SSH destination; no tags as the source of an SSH `check` rule.
- **DNS:** the settings are read from headscale itself; nothing has to be mounted to see them.
  Extra records are read and written in the format of the file's extension (YAML, or JSON with
  comments), and an empty list is written as `[]`.
- The audit log's "CLI equivalent" lines use headscale 0.30's command names.
- Backfilling node addresses has no dry run in headscale 0.30; it is applied after a confirmation.

### Added
- **Device approval.** When headscale runs with `node.device_approval`, machines that wait are
  marked, can be filtered and approved, an approval can be taken back, the dashboard counts them,
  and auth keys can be created "preapproved".
- **Policy problems on their line.** A policy headscale refuses is shown with each problem's line
  and column, marked in the editor and clickable; failed `tests` and `sshTests` say what was
  expected and what happened.
- **Headscale's health warnings** (for example a policy file it refused) appear in the banner and
  in Settings, next to whether device approval is on and when Head-Control's API key expires.
- **Reload policy** button: asks headscale to read its policy again and reports the result.
- Headscale's rate limit is reported as such, with the time to wait, instead of a generic error.

### Removed
- The Docker socket integration. Reloading the policy no longer needs it.
- `POLICY_MODE`, `HEADSCALE_CONFIG_PATH` and the `DOCKER_*` settings (see the upgrade notes).

### Not in this pre-release yet
- OAuth clients, remote client update and the tags overview — new in headscale 0.30 and planned
  for the next pre-release. Until then: `headscale api oauth-clients`, `headscale nodes update-client`.

### How it was tested
- One scenario of every call Head-Control makes runs against an in-memory fake in the unit tests
  and against a real `headscale/headscale:v0.30.0-beta.1` container in CI, so the fake cannot drift
  from the real server.
- Contract tests check every request and every type against headscale's published API document.
- The UI was driven through its main flows in a browser against real headscale 0.30 servers in
  database mode and in file mode with device approval.
- Not covered: OIDC users, SSH check requests from a real client, and devices joining with a real
  Tailscale client (the test servers used made-up nodes). Reports from real tailnets are welcome.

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

[Unreleased]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.1...HEAD
[0.2.1]: https://github.com/Panagiotis1226/Head-Control/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.3...v0.2.0
[0.1.3]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/Panagiotis1226/Head-Control/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/Panagiotis1226/Head-Control/releases/tag/v0.1.0
