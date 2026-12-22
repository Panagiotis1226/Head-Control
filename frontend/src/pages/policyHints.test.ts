import { describe, expect, it } from "vitest";
import { contentHints } from "./policyHints";

// The hints are warn-only reminders of headscale 0.30's policy rules. Each
// rule here was checked against a real headscale 0.30 with a dry run.
const texts = (doc: string) => contentHints(doc).map((h) => h.text);
const has = (doc: string, part: string) => texts(doc).some((t) => t.includes(part));

describe("contentHints", () => {
  it("says an empty policy is refused", () => {
    expect(has("", "refuses an empty policy")).toBe(true);
    expect(has("   \n", "refuses an empty policy")).toBe(true);
    expect(has("{}", "refuses an empty policy")).toBe(false);
  });

  it("flags several ports in one grant ip entry, but not a range or an ACL port list", () => {
    expect(has(`{"grants":[{"src":["*"],"dst":["*"],"ip":["tcp:80,443"]}]}`, "one port or range")).toBe(true);
    expect(has(`{"grants":[{"src":["*"],"dst":["*"],"ip":["80,443"]}]}`, "one port or range")).toBe(true);
    expect(has(`{"grants":[{"src":["*"],"dst":["*"],"ip":["tcp:80", "tcp:443", "80-90"]}]}`, "one port or range")).toBe(false);
    expect(has(`{"acls":[{"action":"accept","src":["a@"],"dst":["tag:web:80,443"]}]}`, "one port or range")).toBe(false);
  });

  it("flags autogroup:member as an SSH destination only", () => {
    const bad = `{
  "ssh": [{"action": "accept", "src": ["autogroup:member"], "dst": ["autogroup:member"], "users": ["root"]}],
}`;
    const good = `{
  "acls": [{"action": "accept", "src": ["autogroup:member"], "dst": ["autogroup:member:*"]}],
  "ssh": [{"action": "accept", "src": ["autogroup:member"], "dst": ["autogroup:self"], "users": ["root"]}],
}`;
    expect(has(bad, '"autogroup:member" as destination')).toBe(true);
    expect(has(good, '"autogroup:member" as destination')).toBe(false);
  });

  it("flags tags as the source of an SSH check rule", () => {
    const rule = (action: string, src: string) =>
      `{\n  "ssh": [{"action": "${action}", "src": ["${src}"], "dst": ["tag:server"], "users": ["root"]}],\n}`;
    expect(has(rule("check", "tag:ci"), 'SSH "check" rule rejects tags')).toBe(true);
    expect(has(rule("check", "autogroup:tagged"), 'SSH "check" rule rejects tags')).toBe(true);
    expect(has(rule("accept", "tag:ci"), 'SSH "check" rule rejects tags')).toBe(false);
    expect(has(rule("check", "group:admins"), 'SSH "check" rule rejects tags')).toBe(false);
  });

  it("flags autogroup:member in sshTests and user:*@domain in groups", () => {
    expect(has(`{\n  "sshTests": [{"src": "a@", "dst": ["autogroup:member"], "accept": ["root"]}],\n}`, '"sshTests" reject')).toBe(true);
    expect(has(`{\n  "groups": {"group:all": ["user:*@example.com"]},\n  "acls": [],\n}`, 'reject "user:*@domain"')).toBe(true);
    expect(has(`{\n  "groups": {"group:all": ["alice@example.com"]},\n  "acls": [],\n}`, 'reject "user:*@domain"')).toBe(false);
  });

  it("keeps quiet about a plain policy", () => {
    const doc = `{
  "tagOwners": {"tag:web": ["autogroup:member"]},
  "grants": [{"src": ["group:eng"], "dst": ["tag:web"], "ip": ["tcp:443"]}],
}`;
    expect(texts(doc)).toEqual([]);
  });
});
