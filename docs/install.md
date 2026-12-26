# Installing Head-Control

> This is the install guide of the **headscale 0.30 pre-release line**. It needs headscale 0.30.
> For headscale 0.29 follow the guide on the `main` branch and use the `latest` image.

Head-Control is a single container. The only supported install is the prebuilt image — you never
need to clone this repository.

## 1. UI-only (recommended start)

You already run headscale somewhere. On the headscale host:

```bash
headscale api keys create --expiry 90d
```

Then, anywhere that can reach headscale:

```bash
curl -LO https://raw.githubusercontent.com/panagiotis1226/head-control/headscale-0.30/deploy/docker-compose.yaml
# hash your admin password:
docker run --rm -i ghcr.io/panagiotis1226/head-control:hs-v0.30 hash-password
# create a .env next to the compose file — SINGLE-QUOTE the hash (see note below):
cat > .env <<'EOF'
HEADSCALE_API_KEY=<the key from api keys create>
ADMIN_PASSWORD_HASH='<the bcrypt hash, kept inside single quotes>'
EOF
# edit HEADSCALE_URL in docker-compose.yaml, then:
docker compose up -d
```

Open `http://host:8000` and log in.

> **Note on `$` in bcrypt hashes:** Docker Compose v2 interpolates `$` **even inside `.env`
> files**, which silently truncates a hash like `$2b$10$…` (you'll see a
> `WARN The "…" variable is not set` at startup). Always single-quote the value in `.env`
> (`ADMIN_PASSWORD_HASH='$2b$10$…'`); if you inline it in `docker-compose.yaml` instead, double
> every `$` (`$$2b$$10$$…`). Head-Control refuses to start on a truncated hash and tells you
> exactly this, so a mistake here fails loudly instead of breaking logins.

## 2. Behind a reverse proxy (production)

Terminate TLS in front of Head-Control. Two common shapes:

- **Own subdomain (the safer of the two)** — proxy `admin.example.com` → `head-control:8000`. No
  extra config.
- **Same domain as headscale** — serve the UI under a path on the headscale domain:
  set `BASE_PATH=/head-control` and route `/head-control*` → `head-control:8000`, everything else
  → headscale. See `deploy/examples/full-stack/` for a complete compose with Caddy.

  Do not use `/admin` for this. Headscale 0.30 uses `/admin` itself: with device approval on
  (`node.device_approval`), it is where a device that waits for approval is sent, and the page
  tells the person what happens next. With the UI at `/admin` they would get the Head-Control
  login instead. Head-Control logs a warning at start when `BASE_PATH` is `/admin`.

**Why its own subdomain is safer.** On a shared domain the browser treats Head-Control and
headscale's own pages (`/admin`, `/register/…`, the OIDC pages) as one site: with
`COOKIE_SECURE=true` it sends the admin's session cookie to headscale as well, and a script on any
page of that domain could use the admin's session. No such flaw is known in headscale's pages, and
the shared domain is fine for a home setup; for anything exposed to people you do not know, give
the UI its own name. In Caddy that is a second site instead of a path, with no `BASE_PATH`:

```
admin.example.com {
	reverse_proxy head-control:8000
}
headscale.example.com {
	reverse_proxy headscale:8080
}
```

Head-Control only ever talks to headscale server-side, so there is **no CORS to configure** —
ever — regardless of which shape you pick.

Set `TRUSTED_PROXIES` to the proxy's address or Docker network (e.g. `172.30.0.0/24`). Every
request reaches Head-Control from the proxy, so without it all visitors share one login rate
limit; with it the limit applies to each visitor's own address. Head-Control only believes
`X-Forwarded-For` from the addresses you list. The full-stack example sets this up.

Headscale's own proxying has sharp edges (non-standard WebSocket upgrade on POST, no Cloudflare
proxying) — see the [headscale reverse-proxy docs](https://headscale.net/stable/ref/integration/reverse-proxy/).
They apply to the headscale side only; Head-Control is a plain HTTP app.

## 3. Enable optional integrations

| Feature | What to add |
|---|---|
| ACL editing with `policy.mode: file` | Mount the directory that holds headscale's policy file read-write and set `POLICY_FILE_PATH` to the file in it (see `deploy/examples/file-mode/`). Headscale reloads the file itself; nothing else is needed |
| Editable DNS records | Point headscale's `dns.extra_records_path` at a `.json` or `.yaml` file, mount it, set `EXTRA_RECORDS_PATH` — headscale hot-reloads it |

If headscale runs with `policy.mode: database` (recommended), ACL editing needs **no mounts at all**.
The DNS settings and device approval are read through headscale's API: there is no `config.yaml`
to mount and no Docker socket to share.

Mount the **directory**, not the single policy file: a save replaces the file, and a single-file
bind mount keeps pointing at the old one. If that happens the UI says that headscale still serves
another policy.

### Upgrading from Head-Control 0.2.x

1. Upgrade headscale to 0.30 first (`headscale check all <config>` with the new binary tells you
   what it no longer accepts), then switch the image to `hs-v0.30`.
2. Remove `POLICY_MODE`, `HEADSCALE_CONFIG_PATH`, `DOCKER_SOCK`, `DOCKER_CONTAINER_LABEL` and
   `DOCKER_CONTAINER_NAME` from the environment, and the `config.yaml` and Docker socket mounts
   (and the docker-socket-proxy service, if you ran one). Head-Control starts with them set, but
   logs a warning for each.
3. If Head-Control shares headscale's domain under `/admin` (the full-stack example before 0.3
   did), move it: set `BASE_PATH=/head-control` and change the path in the reverse proxy to match.
   Headscale 0.30 uses `/admin` itself, for the page of device approval. You may have to log in
   again at the new path.
4. Head-Control's own data (`/data`) carries over unchanged.

## 4. Upgrades

Before a larger upgrade, take a backup: [backup.md](backup.md) has a script that copies headscale's
files, Head-Control's data, the compose file and `.env` into one archive and can put them back.

```bash
docker compose pull && docker compose up -d
```

`hs-v0.30` always points at the newest pre-release for headscale 0.30, and `hs-v0.30-dev` at the
newest build of the branch. To stay on one pre-release, pin its tag
(`ghcr.io/panagiotis1226/head-control:0.3.0-alpha.1`). `latest` and `hs-v0.29` are the released
line for headscale 0.29.

## Troubleshooting

- **"headscale rejected this server's API key"** — the key expired or was revoked. Create a new one
  (`headscale api keys create`), update `HEADSCALE_API_KEY`, restart the container.
- **"This Head-Control (0.3.x) needs headscale 0.30 or newer"** — the server is headscale 0.29 or
  older. Use the `latest` image (Head-Control 0.2.x) with it, or upgrade headscale.
- **"headscale's rate limit refused the request"** — headscale allows each client address a number
  of API requests per window (`api.rate_limit` in its configuration, by default 100 per 10
  seconds), and Head-Control is one address for all its users. Raise the limit there if several
  admins work at once.
- **"ADMIN_PASSWORD_HASH looks like a truncated bcrypt hash"** (or login always fails) — compose
  `$`-interpolation ate part of the hash; single-quote it in `.env` or use `$$` inline (see above).
- **"the data directory /data is not writable"** — the volume was created root-owned by an image
  older than v0.1.1. Fix once: `docker run --rm -v <volume-name>:/data alpine chown 65532:65532 /data`
  (find the volume name with `docker volume ls`), then `docker compose up -d --force-recreate`.
- **UI unreachable behind proxy at a sub-path** — set `BASE_PATH` to the same path the proxy strips
  or forwards (Head-Control expects the prefix to still be present, e.g. `/head-control/api/...`).
- **Plain-HTTP LAN use** — set `COOKIE_SECURE=false` or the session cookie will be dropped.
- **"TRUSTED_PROXIES is not set" in the log, or logins rate-limited for everyone at once** — behind
  a reverse proxy every request reaches Head-Control from the proxy's address. Set
  `TRUSTED_PROXIES` to that address (or its Docker network, e.g. `172.18.0.0/16`) so the login
  limit applies per visitor. Without a proxy, leave it unset.
