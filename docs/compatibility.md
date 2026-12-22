# Headscale compatibility

| Head-Control | Headscale | Status |
|---|---|---|
| 0.x (`hs-v0.29` image tag) | v0.29.0 – v0.29.9 | ✅ supported; tested against v0.29.9 |
| — | ≤ v0.28 | ❌ unsupported — different node/tag/pre-auth-key APIs (0.26 removed the routes API; 0.28 removed move-node and reshaped tags/keys) |
| 0.3 pre-releases (`hs-v0.30` image tag, [`headscale-0.30` branch](https://github.com/Panagiotis1226/Head-Control/tree/headscale-0.30)) | v0.30 pre-releases | 🧪 in testing — 0.30 removes gRPC and replaces the API, so 0.2.x does not work with it |

Head-Control checks the server's `/version` at runtime and shows a warning banner on any mismatch;
operations may still work partially, but no guarantees.

## Why pinning matters

Headscale's API has changed incompatibly in most minor releases, which is why most third-party UIs
broke at 0.26 and again at 0.28. Head-Control pins the exact v0.29.3 OpenAPI contract in
`testdata/headscale-v0.29.3.swagger.json` (the spec is byte-identical through v0.29.9); a contract
test fails the build if the client and spec drift, and CI exercises the image against a real
headscale v0.29.9 container.

In file mode (`policy.mode: file`) headscale's API returns the policy file as it is on disk, not
the policy it has loaded, so no client can tell whether a changed file has been reloaded.
Head-Control therefore keeps its own "reload pending" state after it writes the file: it clears
when the reload signal was delivered (Docker integration) or when you confirm a manual reload.

Since v0.29.4 headscale ignores `#`-prefixed keys anywhere in a policy (policy editors keep notes
in them). ACLs Beta loads such policies and leaves those keys untouched when it saves.

## Verified-against-live-server notes (v0.29.3)

Facts confirmed against a running v0.29.3 that differ from (or refine) the documentation:

- API keys have the shape `hskey-api-{prefix}-{secret}` where the **secret itself contains hyphens**.
- Interactive registration auth IDs use the prefix **`hskey-authreq-`** and are exactly 38
  characters; the deprecated docs-era `hskey-reg-` prefix does not appear.
- In file mode, `GET /api/v1/policy` reads the policy file **fresh from disk**, so file edits are
  visible via the API before a SIGHUP reload applies them to the running filter state.
- Approving either exit-node prefix (`0.0.0.0/0` or `::/0`) approves both, server-side.
- `/version` returns JSON (`{"version":"v0.29.3", ...}`).
