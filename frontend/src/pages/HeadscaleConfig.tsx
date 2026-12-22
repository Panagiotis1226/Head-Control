// The configuration headscale runs with, read-only: a summary of what an
// admin most often wants to know, and every key with headscale's own
// documentation, searchable. Headscale replaces secrets with "<redacted>"
// before it answers, so none reaches this page.

import { useMemo, useState } from "react";
import { useHeadscaleConfig } from "../api/queries";
import { CliHint, CopyButton, errorText } from "../components/common";
import { Badge, Button, Card, Input } from "../components/ui";
import {
  configOn,
  configValue,
  docParts,
  isEmptyValue,
  parseConfigDoc,
  searchConfig,
  type ConfigEntry,
} from "../lib/configDoc";

interface Fact {
  label: string;
  value: string;
  /** on: green, off: grey, plain: no dot. */
  state?: "on" | "off";
  /** The key to show when the fact is clicked. */
  path: string;
}

/** What an admin most often wants to know, from the configuration. */
function facts(entries: ConfigEntry[]): Fact[] {
  const v = (path: string) => configValue(entries, path) ?? "";
  const has = (path: string) => entries.some((e) => e.path === path);
  const onOff = (label: string, path: string, on = "on", off = "off"): Fact[] =>
    has(path)
      ? [{ label, value: configOn(entries, path) ? on : off, state: configOn(entries, path) ? "on" : "off", path }]
      : [];
  const plain = (label: string, path: string, value = v(path)): Fact[] => (has(path) ? [{ label, value, path }] : []);

  const out: Fact[] = [
    ...plain("Server URL", "server_url"),
    ...plain(
      "Policy",
      "policy.mode",
      v("policy.mode") === "file" ? `in a file: ${v("policy.path") || "(no path set)"}` : "in the database",
    ),
    ...onOff("Device approval", "node.device_approval", "new devices wait for an admin", "off"),
    ...plain("Default key expiry", "node.expiry", /^-|^0[a-z]*$/.test(v("node.expiry")) ? "none" : v("node.expiry")),
    ...onOff(
      "MagicDNS",
      "dns.magic_dns",
      v("dns.base_domain") ? `on, under ${v("dns.base_domain")}` : "on",
    ),
    ...onOff("Certificates for machines", "dns.certificates.enabled", "tailscale cert works"),
  ];
  if (has("oidc.issuer")) {
    const issuer = v("oidc.issuer");
    out.push({ label: "OIDC login", value: issuer || "off", state: issuer ? "on" : "off", path: "oidc.issuer" });
  }
  out.push(...onOff("TailSQL", "tailsql.enabled"));
  if (has("api.rate_limit.requests")) {
    const requests = v("api.rate_limit.requests");
    out.push({
      label: "API rate limit",
      value: /^0|^-/.test(requests) ? "off" : `${requests} requests per ${v("api.rate_limit.window")}, per client address`,
      path: "api.rate_limit",
    });
  }
  if (has("tls.cert_path")) {
    const acme = v("tls.acme.hostname");
    out.push({
      label: "HTTPS by headscale itself",
      value: v("tls.cert_path") ? "certificate file" : acme ? `ACME for ${acme}` : "no — plain HTTP (TLS is up to a reverse proxy)",
      state: v("tls.cert_path") || acme ? "on" : "off",
      path: "tls",
    });
  }
  if (has("trusted_proxies")) {
    const proxies = entries.find((e) => e.path === "trusted_proxies")?.value ?? "";
    out.push({
      label: "Trusted proxies",
      value: isEmptyValue(proxies) ? "none" : proxies.replace(/^- /gm, "").split("\n").join(", "),
      path: "trusted_proxies",
    });
  }
  out.push(
    ...onOff("Embedded DERP relay", "derp.server.enabled"),
    ...plain("Database", "database.type"),
    ...onOff("Taildrop", "taildrop.enabled"),
    ...plain("Revoked keys are kept for", "credentials.revoked_retention"),
  );
  return out;
}

/** A documentation comment with its `code` and links. */
function DocText({ doc }: { doc: string }) {
  return (
    <>
      {docParts(doc).map((p, i) =>
        p.kind === "code" ? (
          <code key={i} className="rounded-sm bg-slate-100 px-1 font-mono text-[11px] dark:bg-slate-800">
            {p.text}
          </code>
        ) : p.kind === "link" ? (
          <a
            key={i}
            href={p.href}
            target="_blank"
            rel="noopener noreferrer"
            className="text-indigo-600 hover:underline dark:text-indigo-400"
          >
            {p.text}
          </a>
        ) : (
          <span key={i}>{p.text}</span>
        ),
      )}
    </>
  );
}

function Value({ value }: { value: string }) {
  if (value.trim() === "<redacted>") {
    return (
      <Badge tone="gray" title="Headscale does not give secrets out; it sends this in their place">
        set — hidden by headscale
      </Badge>
    );
  }
  if (isEmptyValue(value)) return <span className="text-xs text-slate-400">{value.trim() === "" ? "empty" : `empty (${value.trim()})`}</span>;
  if (value.includes("\n")) {
    return (
      <pre className="overflow-x-auto rounded-sm bg-slate-100 px-2 py-1 font-mono text-xs text-slate-800 dark:bg-slate-800 dark:text-slate-200">
        {value}
      </pre>
    );
  }
  return (
    <span className="break-all rounded-sm bg-slate-100 px-1.5 py-0.5 font-mono text-xs text-slate-800 dark:bg-slate-800 dark:text-slate-200">
      {value}
    </span>
  );
}

function EntryRow({ entry: e }: { entry: ConfigEntry }) {
  // Two levels of indentation at most, so deep keys stay readable on a phone.
  const pad = ["", "pl-3", "pl-6", "pl-6"][Math.min(e.depth, 3)];
  if (e.section) {
    return (
      <div className={`${pad} ${e.depth === 0 ? "border-t border-slate-200 pt-4 first:border-0 first:pt-0 dark:border-slate-700" : "pt-1"}`}>
        <h3
          className={`font-mono ${e.depth === 0 ? "text-sm font-semibold text-slate-900 dark:text-slate-100" : "text-xs font-semibold text-slate-700 dark:text-slate-300"}`}
        >
          {e.depth === 0 ? e.key : e.path}
        </h3>
        <p className="mt-0.5 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
          <DocText doc={e.doc} />
        </p>
      </div>
    );
  }
  return (
    <div className={pad} data-config-key={e.path}>
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="font-mono text-xs font-medium text-slate-800 dark:text-slate-200" title={e.path}>
          {e.depth > 1 ? e.path.split(".").slice(1).join(".") : e.key}
        </span>
        <Value value={e.value} />
      </div>
      <p className="mt-0.5 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
        <DocText doc={e.doc} />
      </p>
    </div>
  );
}

export function HeadscaleConfigTab() {
  const { data, isLoading, error, refetch, isFetching } = useHeadscaleConfig();
  const [query, setQuery] = useState("");
  const [raw, setRaw] = useState(false);
  const entries = useMemo(() => parseConfigDoc(data?.yaml ?? ""), [data]);
  const shown = useMemo(() => searchConfig(entries, query), [entries, query]);
  const summary = useMemo(() => facts(entries), [entries]);

  if (isLoading) return <p className="text-sm text-slate-500">Loading headscale's configuration…</p>;
  if (error) return <p className="text-sm text-red-600">Could not load headscale's configuration: {errorText(error)}</p>;
  const yaml = data?.yaml ?? "";

  return (
    <div className="space-y-4">
      <p className="max-w-3xl text-sm text-slate-600 dark:text-slate-300">
        What headscale runs with right now, as headscale reports it. It is read-only here: headscale reads its
        configuration from its file and environment when it starts, so a change is made there, followed by a restart.
        Secrets never leave headscale.
      </p>

      {summary.length > 0 && (
        <Card title="At a glance">
          <div className="grid gap-x-6 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
            {summary.map((f) => (
              <button
                key={f.label}
                onClick={() => {
                  setRaw(false);
                  setQuery(f.path);
                }}
                title={`Show ${f.path}`}
                className="min-w-0 rounded-sm text-left hover:bg-slate-50 dark:hover:bg-slate-800/60"
              >
                <span className="block text-xs text-slate-500 dark:text-slate-400">{f.label}</span>
                <span className="flex items-baseline gap-1.5 text-sm text-slate-900 dark:text-slate-100">
                  {f.state && (
                    <span
                      className={`inline-block h-2 w-2 shrink-0 rounded-full ${f.state === "on" ? "bg-emerald-500" : "bg-slate-300 dark:bg-slate-600"}`}
                    />
                  )}
                  <span className="min-w-0 break-words">{f.value}</span>
                </span>
              </button>
            ))}
          </div>
        </Card>
      )}

      <Card
        title="Every key"
        actions={
          <span className="flex items-center gap-2">
            <Button className="px-2 py-1 text-xs" onClick={() => setRaw(!raw)}>
              {raw ? "Show with documentation" : "Show as YAML"}
            </Button>
            <Button className="px-2 py-1 text-xs" loading={isFetching} onClick={() => refetch()}>
              Reload
            </Button>
          </span>
        }
      >
        {raw || entries.length === 0 ? (
          <>
            {entries.length === 0 && yaml && (
              <p className="mb-2 text-xs text-amber-700 dark:text-amber-400">
                This headscale's answer is not in the documented layout this page knows, so it is shown as it came.
              </p>
            )}
            <div className="mb-2 flex justify-end">
              <CopyButton text={yaml} label="copy YAML" />
            </div>
            <pre className="max-h-[70vh] overflow-auto rounded-md bg-slate-950 p-3 font-mono text-xs leading-relaxed text-slate-100">
              {yaml}
            </pre>
          </>
        ) : (
          <>
            <div className="mb-4 flex flex-wrap items-center gap-2">
              <Input
                placeholder="Search keys, values and documentation…"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                className="max-w-sm"
              />
              {query && (
                <>
                  <span className="text-xs text-slate-500">
                    {shown.filter((e) => !e.section).length} of {entries.filter((e) => !e.section).length} keys
                  </span>
                  <button className="text-xs text-indigo-600 hover:underline dark:text-indigo-400" onClick={() => setQuery("")}>
                    show all
                  </button>
                </>
              )}
            </div>
            {shown.length === 0 ? (
              <p className="text-sm text-slate-500">No key matches “{query}”.</p>
            ) : (
              <div className="space-y-3">
                {shown.map((e) => (
                  <EntryRow key={e.path} entry={e} />
                ))}
              </div>
            )}
          </>
        )}
        <CliHint command="headscale generate config --running" />
      </Card>
    </div>
  );
}
