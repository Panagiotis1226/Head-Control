// Warn-only reminders of headscale 0.30's policy rules, shown under the raw
// policy editor. They never block a save: headscale's own check decides.
// Each rule was verified against a real headscale 0.30 with a dry run.

export interface Hint {
  level: "warn" | "info";
  text: string;
}

/** The text of the first "key": [...] list after a section starts. */
function listsOf(doc: string, key: string): string[] {
  return [...doc.matchAll(new RegExp(`"${key}"\\s*:\\s*\\[([^\\]]*)\\]`, "g"))].map((m) => m[1]);
}

/** The text of a top-level section, roughly: from its key to the next top-level key. */
function sectionText(doc: string, key: string): string {
  const m = new RegExp(`"${key}"\\s*:`).exec(doc);
  if (!m) return "";
  const rest = doc.slice(m.index + m[0].length);
  const next = /\n\s{0,2}"(acls|grants|groups|tagOwners|hosts|autoApprovers|ssh|tests|sshTests|nodeAttrs|derpMap|randomizeClientPort)"\s*:/.exec(rest);
  return next ? rest.slice(0, next.index) : rest;
}

export function contentHints(doc: string): Hint[] {
  const hints: Hint[] = [];
  if (doc.trim() === "") {
    hints.push({
      level: "warn",
      text: 'Headscale 0.30 refuses an empty policy. Write {} to allow everything, or add "acls" / "grants".',
    });
    return hints;
  }
  if (listsOf(doc, "src").some((l) => /"\*"/.test(l))) {
    hints.push({
      level: "warn",
      text: '"*" matches only tailnet addresses (CGNAT + ULA) and approved routes. Use "autogroup:danger-all" (source-only) to match ALL IPs.',
    });
  }
  if (/"proto"\s*:\s*"icmp"/.test(doc)) {
    hints.push({
      level: "warn",
      text: '"proto": "icmp" matches ICMPv4 only — add a second rule with "proto": "ipv6-icmp" for IPv6.',
    });
  }
  // Grants: one port or range per "ip" entry since 0.30.
  if (listsOf(doc, "ip").some((l) => /"[a-z0-9-]*:?\d+(-\d+)?\s*,\s*\d/i.test(l))) {
    hints.push({
      level: "warn",
      text: 'Since headscale 0.30 each grant "ip" entry takes one port or range: write "tcp:80", "tcp:443" instead of "tcp:80,443".',
    });
  }
  const ssh = sectionText(doc, "ssh");
  if (ssh) {
    const dsts = listsOf(ssh, "dst");
    if (dsts.some((l) => /"\*"/.test(l) || /"autogroup:member"/.test(l))) {
      hints.push({
        level: "warn",
        text: 'SSH rules reject "*" and, since headscale 0.30, "autogroup:member" as destination — use "autogroup:self", tags, or the source\'s own user. A policy file that still uses it stops headscale 0.30 at startup.',
      });
    }
    if (/"action"\s*:\s*"check"/.test(ssh) && listsOf(ssh, "src").some((l) => /"tag:|"autogroup:tagged"/.test(l))) {
      hints.push({
        level: "warn",
        text: 'Since headscale 0.30 an SSH "check" rule rejects tags and "autogroup:tagged" as source — use user-owned sources, or "accept".',
      });
    }
  }
  if (/"autogroup:member"/.test(sectionText(doc, "sshTests"))) {
    hints.push({
      level: "warn",
      text: 'Since headscale 0.30 "sshTests" reject "autogroup:member" as destination — name tags or users.',
    });
  }
  if (/"user:\*@/.test(sectionText(doc, "tagOwners") + sectionText(doc, "groups"))) {
    hints.push({
      level: "warn",
      text: 'Since headscale 0.30 "tagOwners" and "groups" reject "user:*@domain" — list the users.',
    });
  }
  for (const section of ["postures", "srcPosture", "ipsets"]) {
    if (new RegExp(`"${section}"\\s*:`).test(doc)) {
      hints.push({ level: "warn", text: `"${section}" is a Tailscale-only feature — headscale does not support it.` });
    }
  }
  if (/"acls"\s*:/.test(doc) && !/"grants"\s*:/.test(doc)) {
    hints.push({
      level: "info",
      text: 'headscale marks "acls" as legacy — "grants" (with ip/app/via) is recommended for new policies.',
    });
  }
  if (!/"acls"\s*:/.test(doc) && !/"grants"\s*:/.test(doc)) {
    hints.push({
      level: "info",
      text: 'A policy without "acls" or "grants" allows only tailnet addresses and approved routes.',
    });
  }
  return hints;
}
