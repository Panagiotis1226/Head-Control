import { describe, expect, it } from "vitest";
import { configOn, configValue, docParts, isEmptyValue, parseConfigDoc, searchConfig } from "./configDoc";

// An excerpt in the layout headscale 0.30 writes for GET /config.
const DOC = `# Every key: https://headscale.net/stable/ref/configuration-options/

# The URL clients connect to, with its \`http://\` or \`https://\` scheme.
# Required. Example: https://headscale.example.com
server_url: https://hs.example.com

# The file mode of \`unix_socket\`, in quoted octal.
unix_socket_permission: "0770"

# Covers node key expiry, ephemeral nodes and subnet routes.
node:

  # Makes each new device wait for an administrator's approval.
  device_approval: true

  # Covers the routes nodes advertise. See
  # [Routes](https://headscale.net/stable/ref/routes/).
  routes:

    # Health probing of HA subnet routers.
    ha:

      # How often HA subnet routers are probed.
      probe_interval: 10s

# Name resolution.
dns:

  # Nameservers.
  nameservers:

    # Used for every name.
    global:
      - 1.1.1.1
      - 9.9.9.9

    # Maps a domain to the nameservers that answer for it (split DNS).
    split:
      corp.example.com:
        - 10.0.0.53
      lab.example.com:
        - 10.1.0.53

  # DNS search domains sent to clients.
  search_domains: []

# OpenID Connect.
oidc:

  # The client secret from the provider.
  client_secret: <redacted>

  # Extra parameters.
  extra_params: {}
`;

describe("parseConfigDoc", () => {
  const entries = parseConfigDoc(DOC);
  const byPath = Object.fromEntries(entries.map((e) => [e.path, e]));

  it("finds every documented key, with its path, in order", () => {
    expect(entries.map((e) => e.path)).toEqual([
      "server_url",
      "unix_socket_permission",
      "node",
      "node.device_approval",
      "node.routes",
      "node.routes.ha",
      "node.routes.ha.probe_interval",
      "dns",
      "dns.nameservers",
      "dns.nameservers.global",
      "dns.nameservers.split",
      "dns.search_domains",
      "oidc",
      "oidc.client_secret",
      "oidc.extra_params",
    ]);
  });

  it("keeps the documentation of a key, without the document's header", () => {
    expect(byPath.server_url.doc).toBe(
      "The URL clients connect to, with its `http://` or `https://` scheme.\nRequired. Example: https://headscale.example.com",
    );
    expect(byPath["node.routes"].doc).toContain("[Routes](https://headscale.net/stable/ref/routes/)");
  });

  it("tells sections from values", () => {
    expect(byPath.node.section).toBe(true);
    expect(byPath["node.routes.ha"].section).toBe(true);
    expect(byPath["node.device_approval"].section).toBe(false);
    expect(byPath["node.routes.ha.probe_interval"]).toMatchObject({ value: "10s", depth: 3 });
  });

  it("keeps lists and free-form maps as the value of their key", () => {
    expect(byPath["dns.nameservers.global"].value).toBe("- 1.1.1.1\n- 9.9.9.9");
    // The domains of a split-DNS map are not configuration keys.
    expect(byPath["dns.nameservers.split"].value).toBe(
      "corp.example.com:\n  - 10.0.0.53\nlab.example.com:\n  - 10.1.0.53",
    );
    expect(byPath["dns.nameservers.split"].section).toBe(false);
    expect(byPath["dns.search_domains"].value).toBe("[]");
  });

  it("gives values without their quotes, and knows on from off", () => {
    expect(configValue(entries, "unix_socket_permission")).toBe("0770");
    expect(configValue(entries, "oidc.client_secret")).toBe("<redacted>");
    expect(configValue(entries, "no.such.key")).toBeUndefined();
    expect(configOn(entries, "node.device_approval")).toBe(true);
    expect(configOn(entries, "no.such.key")).toBe(false);
    expect(["", '""', "{}", "[]"].every(isEmptyValue)).toBe(true);
    expect(isEmptyValue("0s")).toBe(false);
  });

  it("reads a document without comments as nothing rather than guessing", () => {
    expect(parseConfigDoc("node:\n  device_approval: true\n")).toEqual([]);
    expect(parseConfigDoc("")).toEqual([]);
  });
});

describe("searchConfig", () => {
  const entries = parseConfigDoc(DOC);
  const paths = (q: string) => searchConfig(entries, q).map((e) => e.path);

  it("matches paths, values and documentation, and keeps the sections above a hit", () => {
    expect(paths("probe_interval")).toEqual(["node", "node.routes", "node.routes.ha", "node.routes.ha.probe_interval"]);
    expect(paths("9.9.9.9")).toEqual(["dns", "dns.nameservers", "dns.nameservers.global"]);
    expect(paths("administrator")).toEqual(["node", "node.device_approval"]);
  });

  it("needs every word, in any order and case", () => {
    expect(paths("SPLIT domain")).toEqual(["dns", "dns.nameservers", "dns.nameservers.split"]);
    expect(paths("split nonsense")).toEqual([]);
  });

  it("shows a whole section when the section itself matches", () => {
    expect(paths("OpenID")).toEqual(["oidc", "oidc.client_secret", "oidc.extra_params"]);
    expect(paths("")).toHaveLength(entries.length);
  });
});

describe("docParts", () => {
  it("splits code and links out of the text", () => {
    expect(docParts("Set `policy.mode` to `file`. See\n[Policy](https://headscale.net/stable/ref/policy/).")).toEqual([
      { kind: "text", text: "Set " },
      { kind: "code", text: "policy.mode" },
      { kind: "text", text: " to " },
      { kind: "code", text: "file" },
      { kind: "text", text: ". See " },
      { kind: "link", text: "Policy", href: "https://headscale.net/stable/ref/policy/" },
      { kind: "text", text: "." },
    ]);
  });

  it("makes a link only of an https address", () => {
    expect(docParts("[x](javascript:alert(1)) and [y](http://plain.example)")).toEqual([
      { kind: "text", text: "[x](javascript:alert(1)) and [y](http://plain.example)" },
    ]);
  });
});
