import { describe, expect, it } from "vitest";
import {
  defaultNodeName,
  formToRegion,
  regionHosts,
  regionToForm,
  splitRegions,
  validateDerpMap,
  validateRegionForm,
  validateRemovedId,
  type DerpRegionForm,
} from "./derp";

const fra = {
  RegionID: 900,
  RegionCode: "fra",
  RegionName: "Frankfurt",
  Latitude: 50.1,
  Nodes: [{ Name: "900a", RegionID: 900, HostName: "derp-fra.example.com", IPv4: "203.0.113.5", STUNPort: 3478, CanPort80: true }],
};

const form = (over: Partial<DerpRegionForm> = {}): DerpRegionForm => ({ ...regionToForm("900", fra), ...over });

describe("region form", () => {
  it("reads a region, also one written with other letter case", () => {
    const f = regionToForm("900", fra);
    expect(f).toMatchObject({ id: "900", code: "fra", name: "Frankfurt" });
    expect(f.nodes[0]).toMatchObject({ name: "900a", hostName: "derp-fra.example.com", ipv4: "203.0.113.5", stunPort: "3478", derpPort: "", stunOnly: false });
    const lower = regionToForm("901", { regionid: 901, regioncode: "ams", nodes: [{ name: "a", regionid: 901, hostname: "d.example.com", stunonly: true }] });
    expect(lower.code).toBe("ams");
    expect(lower.nodes[0]).toMatchObject({ hostName: "d.example.com", stunOnly: true });
  });

  it("starts a new region with one empty node", () => {
    const f = regionToForm("", undefined);
    expect(f.nodes).toHaveLength(1);
    expect(f.nodes[0].hostName).toBe("");
  });

  it("writes a region back unchanged, members it does not show included", () => {
    expect(formToRegion(regionToForm("900", fra))).toEqual(fra);
  });

  it("writes the ID into the region and every node, and names unnamed nodes", () => {
    const f = regionToForm("900", fra);
    f.id = "905";
    f.nodes.push({ name: "", hostName: "derp2.example.com", ipv4: "", ipv6: "", stunPort: "-1", derpPort: "8443", stunOnly: false, base: {} });
    const out = formToRegion(f) as { RegionID: number; Nodes: Array<Record<string, unknown>> };
    expect(out.RegionID).toBe(905);
    expect(out.Nodes.map((n) => n.RegionID)).toEqual([905, 905]);
    expect(out.Nodes[1]).toEqual({ Name: "905b", RegionID: 905, HostName: "derp2.example.com", STUNPort: -1, DERPPort: 8443 });
    expect(defaultNodeName("900", 0)).toBe("900a");
  });

  it("keeps the spelling of keys that are there", () => {
    const f = regionToForm("901", { regionid: 901, nodes: [{ name: "a", regionid: 901, hostname: "d.example.com" }] });
    f.code = "ams";
    expect(formToRegion(f)).toEqual({ regionid: 901, RegionCode: "ams", nodes: [{ name: "a", regionid: 901, hostname: "d.example.com" }] });
  });
});

describe("validateRegionForm", () => {
  const errors = (f: DerpRegionForm, taken: string[] = []) => validateRegionForm(f, taken).filter((i) => i.level === "error").map((i) => i.text);

  it("accepts a region headscale accepts", () => {
    expect(errors(form())).toEqual([]);
  });

  it("holds back what headscale refuses", () => {
    expect(errors(form({ id: "500" }))[0]).toMatch(/900 to 999/);
    expect(errors(form({ id: "abc" }))[0]).toMatch(/900 to 999/);
    expect(errors(form({ nodes: [] }))[0]).toMatch(/at least one node/);
    const ts = form();
    ts.nodes[0].hostName = "derp1.Tailscale.com";
    expect(errors(ts)[0]).toMatch(/tailscale\.com/);
    const apex = form();
    apex.nodes[0].hostName = "tailscale.com";
    expect(errors(apex)).toHaveLength(1);
    // A name that only ends the same way is fine.
    const other = form();
    other.nodes[0].hostName = "derp.nottailscale.com";
    expect(errors(other)).toEqual([]);
  });

  it("holds back a second region with the same ID", () => {
    expect(errors(form(), ["900"])[0]).toMatch(/already in the policy/);
    expect(errors(form({ id: "0900" }), ["900"])[0]).toMatch(/already in the policy/);
    expect(errors(form(), ["901", "1"])).toEqual([]);
  });

  it("checks host names, addresses and ports", () => {
    const f = form();
    f.nodes[0] = { ...f.nodes[0], hostName: "", ipv4: "2001:db8::1", ipv6: "10.0.0.1", derpPort: "70000", stunPort: "x" };
    expect(errors(f)).toHaveLength(5);
    const ok = form();
    ok.nodes[0] = { ...ok.nodes[0], ipv4: "none", ipv6: "2001:db8::5", derpPort: "443", stunPort: "-1" };
    expect(errors(ok)).toEqual([]);
    const url = form();
    url.nodes[0].hostName = "https://derp.example.com/";
    expect(errors(url)[0]).toMatch(/no spaces, scheme or path/);
    const cidr = form();
    cidr.nodes[0].ipv4 = "10.0.0.0/24";
    expect(errors(cidr)[0]).toMatch(/one IPv4 address/);
  });
});

describe("the section", () => {
  it("tells added regions from removed ones, by number", () => {
    const s = splitRegions({ omitDefaultRegions: false, regions: { "900": fra, "10": null, "9": null, "901": { RegionID: 901 } } });
    expect(s.added.map(([id]) => id)).toEqual(["900", "901"]);
    expect(s.removed).toEqual(["9", "10"]);
    expect(regionHosts(fra)).toEqual(["derp-fra.example.com"]);
  });

  it("needs a region of its own when the configured ones are left out", () => {
    expect(validateDerpMap({ omitDefaultRegions: true, regions: { "1": null } })).toHaveLength(1);
    expect(validateDerpMap({ omitDefaultRegions: true, regions: { "900": fra } })).toEqual([]);
    expect(validateDerpMap({ omitDefaultRegions: false, regions: {} })).toEqual([]);
  });

  it("takes any region number to remove, once", () => {
    expect(validateRemovedId("1", [])).toBeNull();
    expect(validateRemovedId("900", [])).toBeNull();
    expect(validateRemovedId("0", [])?.level).toBe("error");
    expect(validateRemovedId("fra", [])?.level).toBe("error");
    expect(validateRemovedId("1", ["1"])?.text).toMatch(/already/);
  });
});
