# Security model

## Where the secrets live

| Secret | Where | Notes |
|---|---|---|
| Headscale API key | Head-Control container env (server-side only) | Never sent to the browser — the browser talks only to Head-Control, same-origin. This is the key design difference from localStorage-based headscale UIs. A startup warning is logged when `HEADSCALE_URL` is plain http to a host that looks public. |
| Admin password | Env var; bcrypt hash recommended (`hash-password` subcommand) | Plaintext comparison is constant-time; hash keeps the password out of `docker inspect`. `_FILE` variants support compose secrets. No minimum length is enforced unless you set `ADMIN_PASSWORD_MIN_LENGTH`. |
| Session tokens | Browser cookie + SHA-256 in SQLite | `__Host-` prefixed, `Secure`, `HttpOnly`, `SameSite=Lax` (plain name and no `Secure` with `COOKIE_SECURE=false`); revocable server-side; end after 12h without use and at most 7 days after login. |
| Auth key / API key secrets | Shown once at creation, never stored | Headscale keeps only a hash of them; Head-Control's audit log records metadata only. Registration auth IDs are stored shortened, in error texts too: a failed call names headscale's host and the reason, never the request path. |

## Login hardening

Rate limiting: 5 login attempts per minute per client address (per /64 for IPv6; 20 for a
loopback/private address, which is usually many people behind one NAT or proxy). An attempt is
counted before the password is checked, so parallel requests cannot outrun the limit, and a
successful login does not use up the allowance. There is no limit shared by all clients — it
would let anyone lock the administrator out; instead, a burst of failures from anywhere makes
each further failure slower (up to 3s), and at most four password checks run at a time.
Uniform 401 responses, bcrypt verification. CSRF: per-session token required in `X-CSRF-Token` on
every mutation, on top of `SameSite=Lax`.

## Sessions

A session ends when you log out, after `SESSION_LIFETIME` (12h) without use, and
`SESSION_MAX_LIFETIME` (7 days) after login no matter how active it is. **Settings → Log out
everywhere** ends every session on every device at once. Changing `ADMIN_PASSWORD` or
`ADMIN_PASSWORD_HASH` does the same at the next start, so rotating the password locks out anyone
holding an old session. Sessions are stored in the database and therefore survive a restart;
restarting alone does not log anyone out.

The client address is the TCP peer. `X-Forwarded-For` is honoured only from the addresses listed
in `TRUSTED_PROXIES` (your reverse proxy); from anyone else it is ignored, because any client can
send that header.

## Browser hardening

Strict CSP (`default-src 'self'`; no external scripts, fonts or connections), `nosniff`,
`frame-ancestors 'none'`, no referrer leakage. All assets are served from the binary itself.
Every answer of the API is `Cache-Control: no-store`. The one thing a browser can load from
elsewhere is a user's profile picture, from the address the identity provider gives; it is off
until you tick "Show profile pictures" on the Users page, because loading one tells that address
your IP and when you looked.
With `COOKIE_SECURE=true` (the default) responses carry `Strict-Transport-Security`; with
`COOKIE_SECURE=false` (plain HTTP, e.g. reachable only over a tailnet) it is not sent.

## Container hardening

Built with a supported Go release; CI fails when the toolchain, a Go module or a shipped frontend
package has a known vulnerability (`govulncheck`, `pnpm audit`); the same scan runs weekly, for `main` and for this branch.
Distroless static image (no shell, no package manager), runs as `nonroot` (uid 65532), works with
`read_only: true` (all writes go to `/data` or explicitly mounted files, using same-directory temp
files + atomic rename). No capabilities needed.

## Data on disk

`/data/headcontrol.db` (and its `-wal`/`-shm` files) is created readable by its owner only, and an
existing database is set to that at start. It holds the audit log, the policy and DNS-record
history and session records (tokens as hashes). With a bind mount, read it on the host as root or
as uid 65532.

## Talking to headscale

Head-Control sends its API key only to `HEADSCALE_URL` and does not follow redirects: an answer
that redirects is reported as an error naming the target, so `HEADSCALE_URL` has to be the final
address (`https://…` if a proxy redirects http). IDs taken from a request are sent as one path
segment and cannot name another endpoint.

## No Docker socket

Head-Control 0.2 could signal the headscale container through the Docker socket to reload a policy
file. With headscale 0.30 the reload goes through headscale's API, so that integration is gone:
Head-Control needs no access to the Docker socket, and a socket (or docker-socket-proxy) mounted
for 0.2 should be removed.

## What to put in front

Give Head-Control its own hostname where you can. Served under a path of headscale's domain (the
full-stack example), it shares a browser origin with headscale's own pages; see
[install.md](install.md#2-behind-a-reverse-proxy-production) for why that matters and the two
Caddy sites that avoid it.

Head-Control has one admin role and one password. For internet-facing deployments put your reverse
proxy's TLS in front, and consider proxy-level access control (client certificates, IP allowlists,
or an authenticating proxy) as an additional layer. A headscale API key has no scopes — the
key Head-Control holds can do everything — so treat the Head-Control host with the same care as the
headscale host.

## Reporting

Please report suspected vulnerabilities via GitHub security advisories rather than public issues.
