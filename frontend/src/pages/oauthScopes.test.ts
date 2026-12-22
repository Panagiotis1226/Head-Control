import { describe, expect, it } from "vitest";
import {
  badTagIn,
  canJoinNodes,
  chosenScopes,
  joinCommand,
  joinKey,
  levelsOf,
  scopeRows,
  scopesNeedingTags,
  splitTags,
} from "./oauthScopes";

// The scopes of headscale 0.30, in the order of its API document.
const SCOPES = [
  "all", "all:read",
  "auth_keys", "auth_keys:read",
  "oauth_keys", "oauth_keys:read",
  "devices:core", "devices:core:read",
  "devices:routes", "devices:routes:read",
  "devices:posture_attributes", "devices:posture_attributes:read",
  "policy_file", "policy_file:read",
  "feature_settings", "feature_settings:read",
  "users", "users:read",
];

describe("scopeRows", () => {
  it("makes one line per scope, with its read-only form", () => {
    const rows = scopeRows(SCOPES);
    expect(rows.map((r) => r.base)).toEqual([
      "all", "auth_keys", "oauth_keys", "devices:core", "devices:routes",
      "devices:posture_attributes", "policy_file", "feature_settings", "users",
    ]);
    expect(rows.every((r) => r.hasRead && r.hasFull)).toBe(true);
  });

  it("keeps a scope a later headscale adds, whatever forms it has", () => {
    expect(scopeRows(["logs:read", "dns"])).toEqual([
      { base: "logs", hasRead: true, hasFull: false },
      { base: "dns", hasRead: false, hasFull: true },
    ]);
  });
});

describe("chosenScopes", () => {
  const rows = scopeRows(SCOPES);

  it("sends what was chosen, in headscale's order", () => {
    expect(chosenScopes(rows, { users: "read", auth_keys: "full", "devices:core": "read" })).toEqual([
      "auth_keys", "devices:core:read", "users:read",
    ]);
    expect(chosenScopes(rows, {})).toEqual([]);
  });

  it("leaves out what 'all' already covers", () => {
    expect(chosenScopes(rows, { all: "full", users: "read", auth_keys: "full" })).toEqual(["all"]);
    expect(chosenScopes(rows, { all: "read", users: "read", auth_keys: "full" })).toEqual(["all:read", "auth_keys"]);
  });

  it("never sends a form headscale does not have", () => {
    const odd = scopeRows(["logs:read", "dns"]);
    expect(chosenScopes(odd, { logs: "full", dns: "read" })).toEqual([]);
    expect(chosenScopes(odd, { logs: "read", dns: "full" })).toEqual(["logs:read", "dns"]);
  });

  it("round-trips through levelsOf", () => {
    const scopes = ["auth_keys", "devices:core:read", "users:read"];
    expect(chosenScopes(rows, levelsOf(scopes))).toEqual(scopes);
    expect(levelsOf(["users:read", "users"])).toEqual({ users: "full" });
  });
});

describe("tags and joining", () => {
  it("knows which scopes headscale refuses without tags", () => {
    expect(scopesNeedingTags(["devices:core", "auth_keys", "users"])).toEqual(["devices:core", "auth_keys"]);
    expect(scopesNeedingTags(["devices:core:read", "auth_keys:read", "all"])).toEqual([]);
  });

  it("joins nodes only with a scope that may make auth keys", () => {
    expect(canJoinNodes(["auth_keys"])).toBe(true);
    expect(canJoinNodes(["all"])).toBe(true);
    expect(canJoinNodes(["auth_keys:read", "devices:core", "all:read"])).toBe(false);
  });

  it("builds the key the Tailscale client takes", () => {
    const secret = "hskey-client-0123456789ab-s3cret";
    const none = { keep: false, preapproved: false };
    expect(joinKey(secret, "https://hs.example.com/", none)).toBe(
      "tskey-client-0123456789ab-s3cret?baseURL=https://hs.example.com",
    );
    expect(joinKey(secret, "https://hs.example.com", { keep: true, preapproved: true })).toBe(
      "tskey-client-0123456789ab-s3cret?baseURL=https://hs.example.com&ephemeral=false&preauthorized=true",
    );
    expect(joinCommand(secret, "https://hs.example.com", ["tag:ci", "tag:build"], none)).toBe(
      "tailscale up --login-server https://hs.example.com --advertise-tags tag:ci,tag:build " +
        "--auth-key 'tskey-client-0123456789ab-s3cret?baseURL=https://hs.example.com'",
    );
  });

  it("builds nothing it cannot build right", () => {
    const none = { keep: false, preapproved: false };
    // Without a base URL the client would send the secret to Tailscale.
    expect(joinKey("hskey-client-0123456789ab-s3cret", "", none)).toBe("");
    expect(joinKey("hskey-api-abc-def", "https://hs.example.com", none)).toBe("");
    expect(joinCommand("something-else", "https://hs.example.com", ["tag:ci"], none)).toBe("");
  });

  it("splits and checks tags", () => {
    expect(splitTags(" tag:a, tag:b ,,")).toEqual(["tag:a", "tag:b"]);
    expect(badTagIn(["tag:a", "server", "tag:B"])).toBe("server");
    expect(badTagIn(["tag:a-1"])).toBeUndefined();
  });
});
