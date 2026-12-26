// Settings: server status + integrations, headscale's configuration
// (HeadscaleConfig.tsx), audit log with export, backup (BackupTab.tsx), and
// the advanced tools (backfill IPs, debug node, purge).

import { useState, type ReactNode } from "react";
import {
  useAudit,
  useBackfillIps,
  useDebugCreateNode,
  useLogoutEverywhere,
  useMeta,
  usePurgeAudit,
} from "../api/queries";
import type { AuditEntry } from "../api/types";
import { PageHeader } from "../components/Layout";
import {
  CapabilityNotice,
  CliHint,
  Code,
  ConfirmDialog,
  CopyButton,
  errorText,
} from "../components/common";
import {
  Badge,
  Button,
  Card,
  EmptyState,
  Field,
  Input,
  Select,
  Table,
  Td,
  Th,
  useToast,
} from "../components/ui";
import { absoluteTime, durationWords, relativeTime } from "../lib/format";
import { BackupTab } from "./BackupTab";
import { HeadscaleConfigTab } from "./HeadscaleConfig";

type Tab = "server" | "config" | "audit" | "backup" | "advanced";

export function SettingsPage() {
  const [tab, setTab] = useState<Tab>("server");
  return (
    <>
      <PageHeader title="Settings" />
      {/* Five tabs do not fit a phone's width: the bar scrolls sideways there. */}
      <div className="mb-4 flex max-w-2xl gap-1 overflow-x-auto rounded-md bg-slate-100 p-1 dark:bg-slate-800">
        {(
          [
            ["server", "Server"],
            ["config", "Headscale"],
            ["audit", "Audit log"],
            ["backup", "Backup"],
            ["advanced", "Advanced"],
          ] as const
        ).map(([value, label]) => (
          <button
            key={value}
            onClick={() => setTab(value)}
            className={`flex-1 whitespace-nowrap rounded-sm px-3 py-1.5 text-sm font-medium ${
              tab === value
                ? "bg-white text-slate-900 shadow-sm dark:bg-slate-700 dark:text-slate-100"
                : "text-slate-500"
            }`}
          >
            {label}
          </button>
        ))}
      </div>
      {tab === "server" && <ServerTab />}
      {tab === "config" && <HeadscaleConfigTab />}
      {tab === "audit" && <AuditTab />}
      {tab === "backup" && <BackupTab />}
      {tab === "advanced" && <AdvancedTab />}
    </>
  );
}

function Row({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-baseline justify-between gap-2 border-b border-slate-100 py-2 last:border-0 dark:border-slate-800">
      <div>
        <p className="text-sm font-medium text-slate-700 dark:text-slate-200">{label}</p>
        {hint && <p className="font-mono text-[11px] text-slate-400">{hint}</p>}
      </div>
      <div className="text-sm text-slate-600 dark:text-slate-300">{children}</div>
    </div>
  );
}

function ServerTab() {
  const { data: m } = useMeta();
  if (!m) return <p className="text-sm text-slate-500">Loading…</p>;
  const hs = m.headscale;
  return (
    <div className="space-y-4">
      {m.proxyHint && (
        <div className="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
          <p className="font-medium">A reverse proxy seems to be in front of Head-Control, but it is not trusted yet</p>
          <p className="mt-1">
            Logins arrive from <Code>{m.proxyHint}</Code> with an <Code>X-Forwarded-For</Code> header. Until that
            address is listed, the header is ignored and everyone behind it shares one login rate limit. If it is
            your reverse proxy, set this on the Head-Control container and restart it:
          </p>
          <p className="mt-2 flex flex-wrap items-center gap-2">
            <Code>{`TRUSTED_PROXIES=${m.proxyHint}`}</Code>
            <CopyButton text={`TRUSTED_PROXIES=${m.proxyHint}`} />
          </p>
          <p className="mt-2 text-xs opacity-80">
            No reverse proxy? Then ignore this: a client sent that header itself, and it was not believed.
          </p>
        </div>
      )}
      <Card title="Headscale connection">
        <Row label="Status">
          {hs.reachable && hs.apiKeyValid && hs.healthy && hs.databaseOk ? (
            hs.warnings.length > 0 ? (
              <Badge tone="yellow">connected, with warnings</Badge>
            ) : (
              <Badge tone="green">connected</Badge>
            )
          ) : (
            <Badge tone="red">degraded</Badge>
          )}
        </Row>
        <Row label="Headscale URL" hint="HEADSCALE_URL">
          <Code>{m.headscaleUrl}</Code>
        </Row>
        <Row label="Public server URL" hint="PUBLIC_SERVER_URL — used in copyable tailscale up commands">
          <Code>{m.publicServerUrl}</Code>
        </Row>
        <Row label="Headscale version">
          {hs.version ? (
            <span className="flex items-center gap-2">
              v{hs.version}{" "}
              {hs.supported ? (
                <Badge tone="green">supported</Badge>
              ) : (
                <Badge tone="yellow" title={hs.supportNote}>
                  unsupported
                </Badge>
              )}
            </span>
          ) : (
            "unknown"
          )}
        </Row>
        <Row label="Database connectivity">{hs.databaseOk ? "ok" : <Badge tone="red">failing</Badge>}</Row>
        <Row label="API key" hint={hs.keyExpiry ? `expires ${absoluteTime(hs.keyExpiry)}` : undefined}>
          {hs.apiKeyValid ? "valid" : <Badge tone="red">rejected</Badge>}
          {m.uiApiKeyPrefix && (
            <span className="ml-2 font-mono text-xs text-slate-400">prefix {m.uiApiKeyPrefix}</span>
          )}
        </Row>
        <Row label="Device approval" hint="node.device_approval in headscale's configuration">
          {hs.deviceApproval ? (
            <Badge tone="blue">on — new devices wait for an admin</Badge>
          ) : (
            <Badge tone="gray">off</Badge>
          )}
        </Row>
        <Row label="API latency">{hs.latencyMs} ms</Row>
        <Row label="Last checked">{relativeTime(hs.checkedAt)}</Row>
        {hs.lastError && (
          <p className="mt-2 text-xs text-red-600 dark:text-red-400">{hs.lastError}</p>
        )}
        {hs.warnings.length > 0 && (
          <ul className="mt-3 space-y-1.5 border-t border-slate-100 pt-3 dark:border-slate-800">
            {hs.warnings.map((w) => (
              <li key={w.code} className="flex items-start gap-2 text-sm">
                <Badge tone="yellow">headscale warning</Badge>
                <span className="min-w-0 text-slate-700 dark:text-slate-300">
                  {w.message} <span className="font-mono text-[11px] text-slate-400">{w.code}</span>
                </span>
              </li>
            ))}
          </ul>
        )}
      </Card>

      <Card title="Integrations">
        <Row label="Policy file mount" hint="POLICY_FILE_PATH — file-mode ACL editing">
          <Badge tone={m.capabilities.policyFileMounted ? "green" : "gray"}>
            {m.capabilities.policyFileMounted ? "mounted" : "not configured"}
          </Badge>
        </Row>
        <Row label="DNS extra records" hint="EXTRA_RECORDS_PATH — editable, hot-reloaded">
          <Badge tone={m.capabilities.extraRecordsWritable ? "green" : "gray"}>
            {m.capabilities.extraRecordsWritable
              ? "editable"
              : m.capabilities.extraRecords
                ? "read-only"
                : "not configured"}
          </Badge>
        </Row>
        <p className="mt-2 text-xs text-slate-400">
          Headscale's configuration and its policy reload are reached through its API. The{" "}
          <Code>config.yaml</Code> mount and the Docker socket that Head-Control 0.2 used are no longer needed.
        </p>
      </Card>

      <SessionsCard limits={m.session} />

      <Card title="About">
        <Row label="Head-Control version">{m.version}</Row>
        <Row label="Base path">{m.basePath || "/"}</Row>
        <p className="mt-2 text-xs text-slate-400">
          Built for headscale 0.30 and its API <Code>/api/headscale/v0</Code>; this is a pre-release that follows
          headscale's own pre-releases. For headscale 0.29, use Head-Control 0.2.x.
        </p>
      </Card>
    </div>
  );
}

function SessionsCard({ limits }: { limits?: { idleSeconds: number; maxSeconds: number } }) {
  const logoutAll = useLogoutEverywhere();
  const toast = useToast();
  const [confirming, setConfirming] = useState(false);
  return (
    <Card title="Sessions">
      <p className="text-sm text-slate-600 dark:text-slate-300">
        End every login session, on every device and browser, including this one. Use it if a
        device was lost or someone else may have had access.
      </p>
      <p className="mt-1 text-xs text-slate-400">
        Sessions also end on their own when the admin password is changed
        {limits && (
          <>
            , after {durationWords(limits.idleSeconds)} without use, and {durationWords(limits.maxSeconds)} after
            login
          </>
        )}
        .
      </p>
      <div className="mt-3">
        <Button variant="danger" onClick={() => setConfirming(true)}>
          Log out everywhere…
        </Button>
      </div>
      {confirming && (
        <ConfirmDialog
          title="Log out everywhere?"
          danger
          confirmLabel="Log out everywhere"
          message="Every session ends immediately, including yours. You will need the admin password to sign in again."
          busy={logoutAll.isPending}
          onCancel={() => setConfirming(false)}
          onConfirm={() =>
            logoutAll.mutate(undefined, {
              // Full reload clears the query cache and CSRF state and shows the login page.
              onSuccess: () => window.location.reload(),
              onError: (e) => {
                setConfirming(false);
                toast.error("Could not end the sessions", errorText(e));
              },
            })
          }
        />
      )}
    </Card>
  );
}

function AuditTab() {
  const [action, setAction] = useState("");
  const [outcome, setOutcome] = useState("");
  const [sinceHours, setSinceHours] = useState<number | undefined>(168);
  const { data: entries } = useAudit({ action: action || undefined, outcome: outcome || undefined, sinceHours });
  const purge = usePurgeAudit();
  const toast = useToast();
  const [purging, setPurging] = useState(false);

  const download = (filename: string, mime: string, content: string) => {
    const url = URL.createObjectURL(new Blob([content], { type: mime }));
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
  };
  const exportJSON = () => download("head-control-audit.json", "application/json", JSON.stringify(entries ?? [], null, 2));
  const exportCSV = () => {
    const esc = (s: string) => `"${(s ?? "").replaceAll('"', '""')}"`;
    const rows = (entries ?? []).map((e: AuditEntry) =>
      [e.time, e.action, e.targetType ?? "", e.targetName || e.targetId || "", e.summary ?? "", e.outcome, e.error ?? "", e.cli ?? ""].map(esc).join(","),
    );
    download("head-control-audit.csv", "text/csv", ["time,action,targetType,target,summary,outcome,error,cli", ...rows].join("\n"));
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Select value={action} onChange={(e) => setAction(e.target.value)}>
          <option value="">All actions</option>
          {["user.", "node.", "authkey.", "apikey.", "policy.", "dns.", "auth.", "oauthclient.", "backup."].map((p) => (
            <option key={p} value={p}>
              {p}*
            </option>
          ))}
        </Select>
        <Select value={outcome} onChange={(e) => setOutcome(e.target.value)}>
          <option value="">All outcomes</option>
          <option value="ok">ok</option>
          <option value="error">error</option>
        </Select>
        <Select
          value={sinceHours ?? ""}
          onChange={(e) => setSinceHours(e.target.value ? Number(e.target.value) : undefined)}
        >
          <option value={24}>Last 24 h</option>
          <option value={168}>Last 7 days</option>
          <option value={720}>Last 30 days</option>
          <option value="">All time</option>
        </Select>
        <span className="flex-1" />
        <Button onClick={exportJSON}>Export JSON</Button>
        <Button onClick={exportCSV}>Export CSV</Button>
      </div>

      {(entries ?? []).length === 0 ? (
        <EmptyState title="No audit entries match" />
      ) : (
        <Table
          head={
            <>
              <Th>Time</Th>
              <Th>Action</Th>
              <Th>Target</Th>
              <Th>Summary</Th>
              <Th>Outcome</Th>
              <Th>CLI</Th>
            </>
          }
        >
          {(entries ?? []).map((e) => (
            <tr key={e.id}>
              <Td>
                <span title={absoluteTime(e.time)} className="whitespace-nowrap text-xs">
                  {relativeTime(e.time)}
                </span>
              </Td>
              <Td>
                <Code>{e.action}</Code>
              </Td>
              <Td>{e.targetName || e.targetId || "—"}</Td>
              <Td className="max-w-[16rem] truncate" >
                <span title={e.summary}>{e.summary || "—"}</span>
              </Td>
              <Td>
                <Badge tone={e.outcome === "ok" ? "green" : "red"} title={e.error}>
                  {e.outcome}
                </Badge>
              </Td>
              <Td>{e.cli ? <CopyButton text={e.cli} label="copy cmd" /> : "—"}</Td>
            </tr>
          ))}
        </Table>
      )}

      <p className="text-xs text-slate-400">
        Only actions performed through this UI are recorded — CLI/API changes made elsewhere are not.
        (ACL history captures external edits via snapshots.) Entries are pruned after 90 days.
      </p>

      <div>
        <Button variant="danger" onClick={() => setPurging(true)}>
          Purge audit log…
        </Button>
        {purging && (
          <ConfirmDialog
            title="Purge the audit log?"
            danger
            confirmLabel="Purge everything"
            message="All audit entries are permanently deleted. This cannot be undone."
            busy={purge.isPending}
            onCancel={() => setPurging(false)}
            onConfirm={() =>
              purge.mutate(undefined, {
                onSuccess: () => {
                  setPurging(false);
                  toast.success("Audit log purged");
                },
                onError: (e) => toast.error("Purge failed", errorText(e)),
              })
            }
          />
        )}
      </div>
    </div>
  );
}

function AdvancedTab() {
  const backfill = useBackfillIps();
  const debugCreate = useDebugCreateNode();
  const toast = useToast();

  const [backfillOpen, setBackfillOpen] = useState(false);
  const [changes, setChanges] = useState<string[] | null>(null);
  const [debug, setDebug] = useState({ hostname: "", routes: "" });
  const [debugAuthId, setDebugAuthId] = useState<string | null>(null);

  return (
    <div className="space-y-4">
      <Card title="Backfill IP addresses">
        <p className="mb-3 text-sm text-slate-600 dark:text-slate-300">
          Assigns missing IPv4/IPv6 addresses to nodes after you enable an additional address family
          in headscale's <Code>prefixes</Code> config. Headscale 0.30 has no dry run for this: the
          changes are applied and then listed.
        </p>
        <Button variant="danger" loading={backfill.isPending} onClick={() => setBackfillOpen(true)}>
          Assign missing addresses…
        </Button>
        {changes !== null && (
          <ul className="mt-3 max-h-48 space-y-0.5 overflow-y-auto rounded-sm bg-slate-50 p-2 font-mono text-xs dark:bg-slate-800">
            {changes.length === 0 ? <li>no changes were needed</li> : changes.map((c, i) => <li key={i}>{c}</li>)}
          </ul>
        )}
        <p className="mt-3 text-xs text-slate-400">
          This is the one call that uses headscale's legacy API (<Code>/api/v1</Code>): headscale offers it
          nowhere else, not in its newer APIs and not in its CLI. Headscale plans to remove <Code>/api/v1</Code>{" "}
          in 0.33.
        </p>
        {backfillOpen && (
          <ConfirmDialog
            title="Assign missing addresses"
            message="Every node that lacks an address in one of the configured prefixes gets one now. This cannot be previewed or undone."
            confirmLabel="Assign addresses"
            danger
            busy={backfill.isPending}
            onCancel={() => setBackfillOpen(false)}
            onConfirm={() =>
              backfill.mutate(undefined, {
                onSuccess: (res) => {
                  setChanges(res.changes ?? []);
                  setBackfillOpen(false);
                  toast.success("Backfill applied");
                },
                onError: (e) => {
                  setBackfillOpen(false);
                  toast.error("Backfill failed", errorText(e));
                },
              })
            }
          />
        )}
      </Card>

      <Card title="Create debug registration">
        <div className="mb-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
          Testing only — makes a registration of a made-up machine, as if a client had asked to join. Register
          it on the Registrations page to turn it into a node.
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Hostname">
            <Input
              value={debug.hostname}
              onChange={(e) => setDebug({ ...debug, hostname: e.target.value })}
              placeholder="test-node"
            />
          </Field>
          <Field label="Advertised routes (optional)">
            <Input
              value={debug.routes}
              onChange={(e) => setDebug({ ...debug, routes: e.target.value })}
              placeholder="10.0.0.0/24,192.168.1.0/24"
            />
          </Field>
        </div>
        <div className="mt-3">
          <Button
            variant="primary"
            disabled={!debug.hostname.trim()}
            loading={debugCreate.isPending}
            onClick={() =>
              debugCreate.mutate(
                {
                  hostname: debug.hostname.trim(),
                  routes: debug.routes.split(",").map((r) => r.trim()).filter(Boolean),
                },
                {
                  onSuccess: (res) => {
                    setDebugAuthId(res.request.id);
                    toast.success("Debug registration created");
                  },
                  onError: (e) => toast.error("Creation failed", errorText(e)),
                },
              )
            }
          >
            Create debug registration
          </Button>
        </div>
        {debugAuthId && (
          <div className="mt-3 rounded-md border border-slate-200 bg-slate-50 px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-800">
            <p className="text-slate-600 dark:text-slate-300">
              Auth ID of the waiting registration — paste it on the Registrations page:
            </p>
            <p className="mt-1 flex flex-wrap items-center gap-2">
              <Code>{debugAuthId}</Code>
              <CopyButton text={debugAuthId} />
            </p>
          </div>
        )}
        <CliHint command={`headscale debug create-node --name ${debug.hostname || "<hostname>"} --key <auth-id>`} />
      </Card>

      <CapabilityNotice level="ui-local">
        Everything on this page except backfill/debug-node lives in Head-Control's own database —
        purging it never touches headscale state.
      </CapabilityNotice>
    </div>
  );
}
