// The derpMap section of a policy as the form edits it. A policy region is
// either added (an object, replacing a configured region with the same ID)
// or removed (null). Members the form does not know are carried over.
//
// The checks are the ones headscale 0.30 makes, as seen on a real server
// with a dry run of a policy that has only that fault:
//   - "invalid region ID 500; must be in range [900,999]"
//   - "must specify at least one node in DERP Region 900"
//   - "custom DERP Region 900 cannot use Tailscale hostname or subdomain …"
//   - "OmitDefaultRegions specified but no custom DERP regions specified"
// The form writes RegionID itself, so a region and its nodes always match
// the ID they are listed under.

import type { PolicyDerpMap, PolicyElement } from "../../api/types";
import { getField, getString, isIpOrCidr, setField, type Issue } from "./model";

export interface DerpNodeForm {
  name: string;
  hostName: string;
  ipv4: string;
  ipv6: string;
  stunPort: string;
  derpPort: string;
  stunOnly: boolean;
  /** The node as it was, for members this form does not show. */
  base: PolicyElement;
}

export interface DerpRegionForm {
  id: string;
  code: string;
  name: string;
  nodes: DerpNodeForm[];
  base: PolicyElement;
}

const text = (v: unknown): string => (typeof v === "string" ? v : typeof v === "number" ? String(v) : "");

export function emptyNode(): DerpNodeForm {
  return { name: "", hostName: "", ipv4: "", ipv6: "", stunPort: "", derpPort: "", stunOnly: false, base: {} };
}

export function regionToForm(id: string, region?: PolicyElement | null): DerpRegionForm {
  const base = region ?? {};
  const rawNodes = getField(base, "Nodes");
  const nodes = (Array.isArray(rawNodes) ? rawNodes : [])
    .filter((n): n is PolicyElement => !!n && typeof n === "object" && !Array.isArray(n))
    .map((n) => ({
      name: getString(n, "Name"),
      hostName: getString(n, "HostName"),
      ipv4: getString(n, "IPv4"),
      ipv6: getString(n, "IPv6"),
      stunPort: text(getField(n, "STUNPort")),
      derpPort: text(getField(n, "DERPPort")),
      stunOnly: getField(n, "STUNOnly") === true,
      base: n,
    }));
  return {
    id,
    code: getString(base, "RegionCode"),
    name: getString(base, "RegionName"),
    nodes: region ? nodes : [emptyNode()],
    base,
  };
}

/** The node name used when none is given: the region ID and a letter, as Tailscale names its own. */
export function defaultNodeName(id: string, index: number): string {
  return `${id.trim()}${String.fromCharCode(97 + (index % 26))}`;
}

export function formToRegion(f: DerpRegionForm): PolicyElement {
  const id = Number(f.id.trim());
  const num = (s: string) => (s.trim() === "" ? undefined : Number(s.trim()));
  const nodes = f.nodes.map((n, i) => {
    let v = setField(n.base, "Name", n.name.trim() || defaultNodeName(f.id, i));
    v = setField(v, "RegionID", id);
    v = setField(v, "HostName", n.hostName.trim());
    v = setField(v, "IPv4", n.ipv4.trim());
    v = setField(v, "IPv6", n.ipv6.trim());
    v = setField(v, "STUNPort", num(n.stunPort));
    v = setField(v, "DERPPort", num(n.derpPort));
    v = setField(v, "STUNOnly", n.stunOnly ? true : undefined);
    return v;
  });
  let region = setField(f.base, "RegionID", id);
  region = setField(region, "RegionCode", f.code.trim());
  region = setField(region, "RegionName", f.name.trim());
  region = setField(region, "Nodes", nodes);
  return region;
}

function isTailscaleHost(host: string): boolean {
  const h = host.trim().toLowerCase().replace(/\.$/, "");
  return h === "tailscale.com" || h.endsWith(".tailscale.com");
}

function portIssue(what: string, raw: string, allowOff: boolean): Issue | null {
  const s = raw.trim();
  if (s === "" || (allowOff && s === "-1")) return null;
  if (!/^\d{1,5}$/.test(s) || Number(s) < 1 || Number(s) > 65535) {
    return { level: "error", text: `${what} is a port from 1 to 65535${allowOff ? ", or -1 for none" : ""}` };
  }
  return null;
}

function addressIssue(what: string, raw: string, v6: boolean): Issue | null {
  const s = raw.trim();
  if (s === "" || s === "none") return null;
  if (s.includes("/") || !isIpOrCidr(s) || s.includes(":") !== v6) {
    return { level: "error", text: `${what} is one ${v6 ? "IPv6" : "IPv4"} address, or "none" to never use it` };
  }
  return null;
}

/** What is wrong with a region to add. taken: the IDs of the other regions in the policy. */
export function validateRegionForm(f: DerpRegionForm, taken: string[]): Issue[] {
  const issues: Issue[] = [];
  const id = f.id.trim();
  if (!/^\d+$/.test(id) || Number(id) < 900 || Number(id) > 999) {
    issues.push({ level: "error", text: "a region added in the policy needs an ID from 900 to 999" });
  } else if (taken.includes(String(Number(id)))) {
    issues.push({ level: "error", text: `region ${id} is already in the policy` });
  }
  if (!f.code.trim()) issues.push({ level: "warn", text: "without a code, clients show the region by its number" });
  if (f.nodes.length === 0) issues.push({ level: "error", text: "a region needs at least one node" });
  f.nodes.forEach((n, i) => {
    const what = `node ${i + 1}`;
    const host = n.hostName.trim();
    if (!host) issues.push({ level: "error", text: `${what}: the host name of the DERP server is required` });
    else if (/\s|\//.test(host)) issues.push({ level: "error", text: `${what}: a host name has no spaces, scheme or path` });
    else if (isTailscaleHost(host)) issues.push({ level: "error", text: `${what}: headscale refuses tailscale.com and its subdomains as a host name` });
    for (const issue of [
      addressIssue(`${what}: IPv4`, n.ipv4, false),
      addressIssue(`${what}: IPv6`, n.ipv6, true),
      portIssue(`${what}: the DERP port`, n.derpPort, false),
      portIssue(`${what}: the STUN port`, n.stunPort, true),
    ]) {
      if (issue) issues.push(issue);
    }
  });
  return issues;
}

/** What is wrong with a region ID to remove. Any configured region can be removed. */
export function validateRemovedId(raw: string, taken: string[]): Issue | null {
  const id = raw.trim();
  if (!/^[1-9]\d{0,4}$/.test(id)) return { level: "error", text: "a region ID is a number, such as 1" };
  if (taken.includes(id)) return { level: "error", text: `region ${id} is already in the policy` };
  return null;
}

/** The regions the policy adds and the IDs it removes, each sorted by number. */
export function splitRegions(dm: PolicyDerpMap): { added: Array<[string, PolicyElement]>; removed: string[] } {
  const ids = Object.keys(dm.regions).sort((a, b) => Number(a) - Number(b));
  return {
    added: ids.flatMap((id) => (dm.regions[id] ? [[id, dm.regions[id]] as [string, PolicyElement]] : [])),
    removed: ids.filter((id) => dm.regions[id] === null),
  };
}

/** What is wrong with the section as a whole. */
export function validateDerpMap(dm: PolicyDerpMap): Issue[] {
  if (dm.omitDefaultRegions && splitRegions(dm).added.length === 0) {
    return [{ level: "error", text: "with only the policy's regions in use, the policy must add at least one — headscale refuses it otherwise" }];
  }
  return [];
}

/** One line about a region: its nodes' host names. */
export function regionHosts(region: PolicyElement): string[] {
  return regionToForm("", region).nodes.map((n) => n.hostName || n.name || "?");
}
