# Headscale compatibility

| Head-Control | Headscale | Status |
|---|---|---|
| 0.3 pre-releases (`hs-v0.30` image tag, `headscale-0.30` branch) | 0.30 | ✅ tested against v0.30.0-beta.1; follows headscale's pre-releases |
| 0.2.x (`hs-v0.29` and `latest` image tags, `main` branch) | v0.29.0 – v0.29.x | ✅ the released line |
| — | ≤ v0.28 | ❌ unsupported |

Head-Control 0.3 speaks **`/api/headscale/v0`**, the API headscale 0.30 introduced. Headscale 0.29
does not have it, and headscale plans to remove the older `/api/v1` in 0.33, so the two lines of
Head-Control are not interchangeable: 0.3 for headscale 0.30, 0.2.x for headscale 0.29.

Which of headscale's three APIs Head-Control uses, and for what:

| API | Used for |
|---|---|
| `/api/headscale/v0` | Everything it can do: every list, and every write. Its writes are guarded by revisions and its refusals say what is wrong. |
| `/api/v2` (the part of Tailscale's API headscale serves) | Reads of what v0 does not report: what a machine says about itself and its network (Tailscale SSH, distribution, endpoints, relay latency, NAT), the progress of a client update, and when a user was last seen. If headscale does not answer for these, the pages work without them. |
| `/api/v1` (legacy, removed in headscale 0.33) | One call: `POST /api/v1/node/backfillips` (Settings → Advanced). Headscale has it nowhere else — not in v0, not in v2, not in its CLI. |

Head-Control asks the server for its version at runtime. Against a headscale older than 0.30 the
UI names the version it found and says to use Head-Control 0.2.x; against a headscale newer than
the one it was tested with it shows a warning and keeps working as far as the API still matches.

## Why pinning matters

Headscale states that its API v0 "may change in any minor release". Head-Control pins the API
document of the headscale pre-release it targets in `testdata/headscale-v0.30.0-*.yaml`, and tests
against it in three ways:

- **Contract tests**: every request the client sends (path, query parameters, body members,
  `If-Match`) and every type it reads must exist in the document, and every operation of the
  document must be either used or listed as deliberately unused. A change in headscale's API fails
  the build until someone decides what Head-Control does about it.
- **One scenario, two servers**: a walk through everything Head-Control does with headscale runs
  against an in-memory fake in the unit tests and against a real headscale container in CI, so the
  fake cannot drift from the real server unnoticed.
- **A smoke test** of the built image against that same container.

## What Head-Control relies on in 0.30

- **Lists are paged.** Head-Control asks for the largest page (1000 rows) and follows the token.
- **Errors are problem documents** with a stable code (`name_taken`, `policy_invalid`, …). The UI
  shows headscale's own text; an invalid policy comes with each problem's line and column.
- **Revisions.** A node carries a `revision` that changes with its owner, tags, routes, name,
  expiry and approval. Head-Control sends it back with every write, so a machine that changed
  since it was opened is not written over. The policy has an ETag used the same way.
- **Keys are revoked, not deleted.** A revoked auth key or API key stops working at once and stays
  listed, marked revoked, until headscale removes its record.
- **The rate limit.** Headscale limits each client address (by default 100 requests per 10
  seconds, `api.rate_limit`). Head-Control is one address for all its users. Normal use stays far
  below the limit; when it is hit, a request is retried once if headscale names a short wait, and
  otherwise the UI says that the limit refused it and for how long.
- **One call on the legacy API.** Assigning missing addresses (after `prefixes` changed, or after
  0.30's new defaults added an address family) exists only as `POST /api/v1/node/backfillips`:
  headscale has no form of it in API v0 or `/api/v2`, and removed the CLI command. Head-Control
  uses `/api/v1` for nothing else.

## Policy modes

Headscale reports its policy mode. In file mode, `GET /policy` answers with the policy **in
force** — the last valid file headscale read — not with the file on disk. Head-Control compares
the mounted file with it: when they differ, headscale has not read the file yet or refused it,
and the UI shows that and offers to reload. Headscale also watches the file and reloads it by
itself when it changes.

Headscale ignores `#`-prefixed keys anywhere in a policy (policy editors keep notes in them).
ACLs Beta loads such policies and leaves those keys untouched when it saves.

## Verified-against-live-server notes (0.30 pre-releases)

Facts confirmed against a running v0.30.0-alpha.1 and the v0.30.0-beta.1 container:

- API keys have the shape `hskey-api-{prefix}-{secret}`; `GET /me` reports the ID and prefix of
  the key a request was made with.
- Auth IDs of waiting requests are `hskey-authreq-` and 24 hex digits. A registration is answered
  with `register`; `approve` is for SSH checks and refuses a registration.
- A node registered by an admin is approved, also with `node.device_approval` on. Devices that
  join with an auth key wait for approval unless the key is "preapproved".
- Approving either exit-node prefix (`0.0.0.0/0` or `::/0`) approves both.
- `autogroup:member`, `autogroup:tagged` and tags are valid tag owners; `autogroup:admin` is not.
- A grant `ip` entry takes one port or range (`"tcp:80,443"` is refused); ACL `dst` port lists are
  unchanged.
- SSH rules refuse `autogroup:member` as a destination, and tags as the source of a `check` rule.
- An empty policy is refused; `{}` allows everything.
- Without a known extension (`.json`, `.hujson`, `.yaml`, `.yml`) an extra-records file is refused.
