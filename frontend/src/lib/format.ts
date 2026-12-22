// Formatting helpers shared across pages.

export function relativeTime(iso: string | null | undefined): string {
  if (!iso) return "never";
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return iso;
  const diff = Date.now() - then;
  const abs = Math.abs(diff);
  const suffix = diff >= 0 ? "ago" : "from now";
  const mins = Math.round(abs / 60_000);
  if (mins < 1) return diff >= 0 ? "just now" : "in <1 min";
  if (mins < 60) return `${mins} min ${suffix}`;
  const hours = Math.round(mins / 60);
  if (hours < 48) return `${hours} h ${suffix}`;
  const days = Math.round(hours / 24);
  if (days < 60) return `${days} d ${suffix}`;
  return new Date(iso).toLocaleDateString();
}

export function absoluteTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
}

export function isExpired(iso: string | null | undefined): boolean {
  return !!iso && new Date(iso).getTime() < Date.now();
}

export function expiresWithin(iso: string | null | undefined, ms: number): boolean {
  if (!iso) return false;
  const t = new Date(iso).getTime();
  return t > Date.now() && t < Date.now() + ms;
}

export const DAY = 24 * 60 * 60 * 1000;

/** Display name for a user, handling blank names from OIDC providers. */
export function userLabel(
  u:
    | { name?: string; loginName?: string; displayName?: string; email?: string; providerId?: string }
    | null
    | undefined,
): string {
  if (!u) return "—";
  return u.name || u.loginName || u.displayName || u.email || u.providerId || "unnamed";
}

/** Who owns a node or key, in words: the user's name, or its tags. */
export function ownerLabel(
  o: { user: { name?: string; loginName?: string; displayName?: string; email?: string } | null; tags: string[] } | null | undefined,
): string {
  if (!o) return "—";
  if (o.user) return userLabel(o.user);
  return o.tags.length > 0 ? o.tags.join(", ") : "—";
}

/** A node's name for display; the hostname stands in for a missing name. */
export function nodeLabel(n: { name?: string; hostname?: string; id: string }): string {
  return n.name || n.hostname || n.id;
}

export const EXIT_ROUTES = ["0.0.0.0/0", "::/0"];

export function isExitRoute(r: string): boolean {
  return EXIT_ROUTES.includes(r);
}

type Routes = { advertisedRoutes?: string[]; enabledRoutes?: string[] };

/** The node has an exit route enabled (approved). */
export function nodeIsExitNode(n: Routes): boolean {
  return (n.enabledRoutes ?? []).some(isExitRoute);
}

export function nodeAdvertisesExit(n: Routes): boolean {
  return (n.advertisedRoutes ?? []).some(isExitRoute);
}

/**
 * Subnet routes of a node (exit routes left out): what it advertises, what is
 * approved (headscale: enabled), what waits for approval, and approvals the
 * node no longer advertises.
 */
export function subnetRoutesOf(n: Routes): {
  advertised: string[];
  approved: string[];
  pending: string[];
  stale: string[];
} {
  const advertised = (n.advertisedRoutes ?? []).filter((r) => !isExitRoute(r));
  const approved = (n.enabledRoutes ?? []).filter((r) => !isExitRoute(r));
  const advertisedSet = new Set(advertised);
  const approvedSet = new Set(approved);
  return {
    advertised,
    approved,
    pending: advertised.filter((r) => !approvedSet.has(r)),
    stale: approved.filter((r) => !advertisedSet.has(r)),
  };
}

/** How long ago a client version string like "1.94.1-t..." is; just its number. */
export function shortClientVersion(v: string | undefined): string {
  return (v ?? "").split("-")[0];
}

/**
 * Whether a Tailscale client is older than the oldest one headscale lets
 * connect ("1.86"). Unknown versions are not called old.
 */
export function clientTooOld(version: string | undefined, min: string | undefined): boolean {
  const parse = (v: string | undefined) => {
    const m = /^v?(\d+)\.(\d+)/.exec(v ?? "");
    return m ? [Number(m[1]), Number(m[2])] : undefined;
  };
  const have = parse(version);
  const need = parse(min);
  if (!have || !need) return false;
  return have[0] < need[0] || (have[0] === need[0] && have[1] < need[1]);
}

/** "12 hours", "7 days", "90 minutes" — a configured duration in plain words. */
export function durationWords(seconds: number): string {
  const unit = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;
  if (seconds % 86400 === 0 && seconds >= 2 * 86400) return unit(seconds / 86400, "day");
  if (seconds % 3600 === 0 && seconds >= 3600) return unit(seconds / 3600, "hour");
  if (seconds >= 60) return unit(Math.round(seconds / 60), "minute");
  return unit(seconds, "second");
}
