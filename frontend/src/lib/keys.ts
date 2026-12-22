// Keys made by a headscale before 0.30 keep working on 0.30 and 0.31, but
// headscale 0.32 refuses the ones that were not used once in between (it
// re-hashes a key the first time it is used). Headscale does not say which
// keys those are, so this is worked out from times: `since` is when this
// Head-Control first reached headscale 0.30, which is at or after the upgrade.
// A key made or used after it is fine. A key made before it and not used
// since might not be — the hint can name a key that is fine, never miss one.

export interface KeyTimes {
  state: string;
  /** null for a key that does not record when it was made. */
  created: string | null;
  /** The latest use headscale knows of: lastSeen of an API key, firstUsed of an auth key. */
  lastUsed: string | null;
}

export function mayStopIn032(key: KeyTimes, since: string | null | undefined): boolean {
  if (!since || key.state !== "valid") return false;
  const t = Date.parse(since);
  if (Number.isNaN(t)) return false;
  if (key.created && Date.parse(key.created) >= t) return false;
  return !key.lastUsed || Date.parse(key.lastUsed) < t;
}
