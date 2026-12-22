# Security model

## Where the secrets live

| Secret | Where | Notes |
|---|---|---|
| Headscale API key | Head-Control container env (server-side only) | Never sent to the browser — the browser talks only to Head-Control, same-origin. This is the key design difference from localStorage-based headscale UIs. A startup warning is logged when `HEADSCALE_URL` is plain http to a host that looks public. |
| Admin password | Env var; bcrypt hash recommended (`hash-password` subcommand) | Plaintext comparison is constant-time; hash keeps the password out of `docker inspect`. `_FILE` variants support compose secrets. No minimum length is enforced unless you set `ADMIN_PASSWORD_MIN_LENGTH`. |
| Session tokens | Browser cookie + SHA-256 in SQLite | `__Host-` prefixed, `Secure`, `HttpOnly`, `SameSite=Lax` (plain name and no `Secure` with `COOKIE_SECURE=false`); revocable server-side; end after 12h without use and at most 7 days after login. |
| Pre-auth / API key secrets | Shown once at creation, never stored | Headscale bcrypt-hashes them at rest (0.28+); Head-Control's audit log records metadata only. Registration auth IDs are stored shortened. |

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
With `COOKIE_SECURE=true` (the default) responses carry `Strict-Transport-Security`; with
`COOKIE_SECURE=false` (plain HTTP, e.g. reachable only over a tailnet) it is not sent.

## Container hardening

Built with a supported Go release; CI fails when the toolchain, a Go module or a shipped frontend
package has a known vulnerability (`govulncheck`, `pnpm audit`); the same scan runs weekly, for `main` and for the `headscale-0.30` branch.
Distroless static image (no shell, no package manager), runs as `nonroot` (uid 65532), works with
`read_only: true` (all writes go to `/data` or explicitly mounted files, using same-directory temp
files + atomic rename). No capabilities needed.

## The Docker socket integration

File-mode ACL reloads need to signal the headscale container. Access to the Docker socket is
root-equivalent, so:

- the integration is **off by default** — file-mode saves still work, the UI just shows the one
  manual reload command;
- when enabled, scope it with [docker-socket-proxy](https://github.com/linuxserver/docker-socket-proxy)
  so Head-Control can only list containers and send signals (see `deploy/examples/file-mode/`);
- the target container is matched by an explicit label (`me.headcontrol.target=headscale`) or name.

## What to put in front

Head-Control has one admin role and one password. For internet-facing deployments put your reverse
proxy's TLS in front, and consider proxy-level access control (client certificates, IP allowlists,
or an authenticating proxy) as an additional layer. Headscale 0.29 API keys have no scopes — the
key Head-Control holds can do everything — so treat the Head-Control host with the same care as the
headscale host.

## Reporting

Please report suspected vulnerabilities via GitHub security advisories rather than public issues.
