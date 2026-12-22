// OAuth client scopes of headscale 0.30, as the create form shows them. The
// names are Tailscale's: "x" may read and write, "x:read" only read. The list
// itself comes from the backend, so a scope a later headscale adds shows up
// under its own name.

export type ScopeLevel = "none" | "read" | "full";

/** One line of the form: a scope and whether it has a read-only form. */
export interface ScopeRow {
  base: string;
  hasRead: boolean;
  hasFull: boolean;
}

const READ = ":read";

/** What a known scope is about, in words. */
export const SCOPE_LABELS: Record<string, { label: string; hint?: string }> = {
  all: { label: "Everything", hint: "every scope below, and any a later headscale adds" },
  auth_keys: { label: "Auth keys", hint: "make, list and revoke auth keys — what joining nodes with the secret needs" },
  oauth_keys: { label: "OAuth clients", hint: "make, list and revoke OAuth clients" },
  "devices:core": { label: "Devices", hint: "list devices; approve, tag, expire and delete them" },
  "devices:routes": { label: "Device routes", hint: "see and set the routes of a device" },
  "devices:posture_attributes": { label: "Device posture attributes" },
  policy_file: { label: "Policy", hint: "read, check and replace the policy" },
  feature_settings: { label: "Tailnet settings" },
  users: { label: "Users" },
};

export function scopeLabel(base: string): string {
  return SCOPE_LABELS[base]?.label ?? base;
}

/** The form's lines for the scopes headscale knows, in headscale's order. */
export function scopeRows(scopes: string[]): ScopeRow[] {
  const known = new Set(scopes);
  const rows: ScopeRow[] = [];
  const seen = new Set<string>();
  for (const s of scopes) {
    const base = s.endsWith(READ) ? s.slice(0, -READ.length) : s;
    if (seen.has(base)) continue;
    seen.add(base);
    rows.push({ base, hasRead: known.has(base + READ), hasFull: known.has(base) });
  }
  return rows;
}

/**
 * The scopes to send for the chosen levels, without the ones another choice
 * already covers: "all" covers everything, "all:read" every read scope.
 */
export function chosenScopes(rows: ScopeRow[], levels: Record<string, ScopeLevel>): string[] {
  const all = levels.all ?? "none";
  if (all === "full") return ["all"];
  const out: string[] = [];
  for (const row of rows) {
    const level = levels[row.base] ?? "none";
    if (level === "full" && row.hasFull) out.push(row.base);
    else if (level === "read" && row.hasRead && (row.base === "all" || all !== "read")) out.push(row.base + READ);
  }
  return out;
}

/** The levels that show a client's scopes in the form's terms. */
export function levelsOf(scopes: string[]): Record<string, ScopeLevel> {
  const levels: Record<string, ScopeLevel> = {};
  for (const s of scopes) {
    if (s.endsWith(READ)) {
      const base = s.slice(0, -READ.length);
      if (levels[base] !== "full") levels[base] = "read";
    } else {
      levels[s] = "full";
    }
  }
  return levels;
}

/** Scopes that make tagged keys and nodes: headscale refuses them without tags. */
const NEED_TAGS = ["devices:core", "auth_keys"];

export function scopesNeedingTags(scopes: string[]): string[] {
  return scopes.filter((s) => NEED_TAGS.includes(s));
}

/**
 * Whether the client's secret can join nodes in place of an auth key: the
 * Tailscale client trades it for a token and makes an auth key with that.
 */
export function canJoinNodes(scopes: string[]): boolean {
  return scopes.includes("auth_keys") || scopes.includes("all");
}

const HEADSCALE_PREFIX = "hskey-client-";
const TAILSCALE_PREFIX = "tskey-client-";

export interface JoinOptions {
  /** Keep the node when it goes offline. The Tailscale client's default is to remove it. */
  keep: boolean;
  /** Skip device approval. */
  preapproved: boolean;
}

/**
 * The secret in the form the Tailscale client takes as an auth key: its own
 * prefix, and the headscale URL as baseURL — without it the client would send
 * the secret to Tailscale's servers. "" when the secret is not a client secret.
 */
export function joinKey(secret: string, serverUrl: string, opts: JoinOptions): string {
  const base = serverUrl.replace(/\/+$/, "");
  if (!secret.startsWith(HEADSCALE_PREFIX) || !base) return "";
  let key = `${TAILSCALE_PREFIX}${secret.slice(HEADSCALE_PREFIX.length)}?baseURL=${base}`;
  if (opts.keep) key += "&ephemeral=false";
  if (opts.preapproved) key += "&preauthorized=true";
  return key;
}

/** The command that joins a node with the secret. */
export function joinCommand(secret: string, serverUrl: string, tags: string[], opts: JoinOptions): string {
  const key = joinKey(secret, serverUrl, opts);
  if (!key) return "";
  const base = serverUrl.replace(/\/+$/, "");
  return `tailscale up --login-server ${base} --advertise-tags ${tags.join(",") || "<tags>"} --auth-key '${key}'`;
}

/** Splits a comma-separated tag field. */
export function splitTags(text: string): string[] {
  return text
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);
}

/** The first entry that is not a tag, if any. */
export function badTagIn(tags: string[]): string | undefined {
  return tags.find((t) => !/^tag:[a-z0-9][a-z0-9-]*$/.test(t));
}
