// Bulk actions on the Machines page: approve, update the Tailscale client,
// expire. One request per machine, one after the other and slowly enough
// for headscale's rate limit, with the result of every machine shown.
// Deleting stays a single action on purpose.

import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { ApiError, conflictNode, post, seg } from "../api/client";
import type { Node } from "../api/types";
import { errorText } from "../components/common";
import { Button, Modal } from "../components/ui";
import { bulkSummary, runBulk, type BulkRow } from "../lib/bulk";

export type BulkAction = "approve" | "update-client" | "expire";

interface ActionSpec {
  /** The button in the bar. */
  label: string;
  /** "Approve 3 machines?" */
  title: (n: number) => string;
  /** What happens, for the confirmation. */
  explain: string;
  confirm: string;
  danger?: boolean;
  /** Why the action does not apply to a machine, or undefined when it does. */
  skip: (n: Node) => string | undefined;
  run: (n: Node) => Promise<unknown>;
  /** The CLI command for one machine. */
  cli: (n: Node) => string;
}

export const BULK_ACTIONS: Record<BulkAction, ActionSpec> = {
  approve: {
    label: "Approve",
    title: (n) => `Approve ${plural(n)}?`,
    explain: "Each device may use the tailnet from then on.",
    confirm: "Approve",
    skip: (n) => (n.approved ? "already approved" : undefined),
    run: (n) => post(`/api/hs/nodes/${seg(n.id)}/approval`, { approved: true, revision: n.revision }),
    cli: (n) => `headscale nodes approve ${n.id}`,
  },
  "update-client": {
    label: "Update client",
    title: (n) => `Update the Tailscale client on ${plural(n)}?`,
    explain:
      "Each machine installs the newest stable Tailscale client; its connection drops for a moment while the client restarts. A machine can refuse — the result says why.",
    confirm: "Start updates",
    skip: (n) =>
      !n.updateAvailable ? "no update available" : !n.connectedToControl ? "not connected" : undefined,
    run: (n) => post(`/api/hs/nodes/${seg(n.id)}/update-client`),
    cli: (n) => `headscale nodes update-client ${n.id}`,
  },
  expire: {
    label: "Expire…",
    title: (n) => `Expire ${plural(n)}?`,
    explain:
      "Each machine is logged out at once and stays listed. Its user has to log in again before it can use the tailnet.",
    confirm: "Expire",
    danger: true,
    skip: (n) => (n.expired ? "already expired" : undefined),
    run: (n) => post(`/api/hs/nodes/${seg(n.id)}/expire`, { mode: "now", revision: n.revision }),
    cli: (n) => `headscale nodes expire ${n.id}`,
  },
};

const plural = (n: number) => `${n} machine${n === 1 ? "" : "s"}`;

/** Why headscale says a machine did not start its update, in words. */
export function updateRefusedText(e: unknown): string | undefined {
  if (!(e instanceof ApiError) || e.code !== "update_refused") return undefined;
  const reason = String(e.details?.reason ?? "");
  const clientError = String(e.details?.clientError ?? "");
  switch (reason) {
    case "notConnected":
      return "The machine is not connected.";
    case "updatesNotAllowed":
      return "The machine does not allow updates from the server. Run tailscale set --auto-update on it once.";
    case "clientRefused":
      return clientError ? `Its Tailscale client refused: ${clientError}` : "Its Tailscale client refused.";
    case "timeout":
      return "The machine did not answer in time.";
  }
  return reason ? `The machine did not start the update (${reason}).` : "The machine did not start the update.";
}

function failureText(e: unknown): string {
  if (conflictNode(e) || (e instanceof ApiError && e.status === 409 && e.code === "conflict")) {
    return "changed since the list was loaded — nothing written";
  }
  return updateRefusedText(e) ?? errorText(e);
}

/** How many of the machines an action applies to. */
export function bulkCount(action: BulkAction, nodes: Node[]): number {
  return nodes.filter((n) => !BULK_ACTIONS[action].skip(n)).length;
}

export function BulkBar({
  selected,
  deviceApproval,
  onAction,
  onClear,
}: {
  selected: Node[];
  deviceApproval: boolean;
  onAction: (action: BulkAction) => void;
  onClear: () => void;
}) {
  const actions: BulkAction[] = deviceApproval ? ["approve", "update-client", "expire"] : ["update-client", "expire"];
  return (
    <div className="mb-3 flex flex-wrap items-center gap-2 rounded-md border border-indigo-200 bg-indigo-50 px-3 py-2 text-sm dark:border-indigo-800 dark:bg-indigo-950/40">
      <span className="font-medium text-slate-800 dark:text-slate-100">{selected.length} selected</span>
      {actions.map((a) => {
        const n = bulkCount(a, selected);
        return (
          <Button key={a} disabled={n === 0} onClick={() => onAction(a)}>
            {BULK_ACTIONS[a].label.replace("…", "")} ({n}){BULK_ACTIONS[a].label.endsWith("…") ? "…" : ""}
          </Button>
        );
      })}
      <button className="ml-auto text-xs text-slate-500 hover:underline" onClick={onClear}>
        Clear selection
      </button>
    </div>
  );
}

const STATUS_MARK: Record<BulkRow<Node>["status"], { mark: string; className: string }> = {
  waiting: { mark: "·", className: "text-slate-400" },
  running: { mark: "…", className: "text-indigo-600 dark:text-indigo-400" },
  done: { mark: "✓", className: "text-emerald-600 dark:text-emerald-400" },
  failed: { mark: "✕", className: "text-red-600 dark:text-red-400" },
  skipped: { mark: "–", className: "text-slate-400" },
};

export function BulkModal({
  action,
  nodes,
  onClose,
}: {
  action: BulkAction;
  nodes: Node[];
  /** Called with the IDs of the machines that are done, so they can leave the selection. */
  onClose: (doneIds: string[]) => void;
}) {
  const spec = BULK_ACTIONS[action];
  const qc = useQueryClient();
  const [phase, setPhase] = useState<"confirm" | "running" | "finished">("confirm");
  const [rows, setRows] = useState<BulkRow<Node>[]>(() =>
    nodes.map((item) => {
      const why = spec.skip(item);
      return why ? { item, status: "skipped", message: why } : { item, status: "waiting" };
    }),
  );
  const stop = useRef(false);

  const applies = rows.filter((r) => r.status !== "skipped").length;
  const finished = rows.filter((r) => r.status === "done" || r.status === "failed").length;

  const start = async () => {
    setPhase("running");
    await runBulk(nodes, {
      run: spec.run,
      skip: spec.skip,
      describe: failureText,
      retryAfter: (e) => (e instanceof ApiError && e.status === 429 ? (e.retryAfter ?? 10) : undefined),
      onProgress: setRows,
      stopped: () => stop.current,
    });
    setPhase("finished");
    for (const key of [["nodes"], ["overview"]]) qc.invalidateQueries({ queryKey: key });
  };

  const close = () => onClose(rows.filter((r) => r.status === "done").map((r) => r.item.id));

  return (
    <Modal
      title={phase === "confirm" ? spec.title(applies) : phase === "running" ? `${finished} of ${applies}…` : bulkSummary(rows)}
      onClose={phase === "running" ? undefined : close}
    >
      <div className="space-y-3 text-sm">
        {phase === "confirm" && <p className="text-slate-600 dark:text-slate-300">{spec.explain}</p>}
        {phase === "running" && (
          <div className="h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700">
            <div
              className="h-full bg-indigo-600 transition-all"
              style={{ width: `${applies ? (finished / applies) * 100 : 0}%` }}
            />
          </div>
        )}
        <ul className="max-h-72 divide-y divide-slate-100 overflow-y-auto rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-700">
          {rows.map((r) => (
            <li key={r.item.id} className="flex items-start gap-2 px-3 py-1.5">
              <span className={`w-4 shrink-0 text-center font-medium ${STATUS_MARK[r.status].className}`} aria-label={r.status}>
                {STATUS_MARK[r.status].mark}
              </span>
              <span className="min-w-0 flex-1">
                <span className={r.status === "skipped" ? "text-slate-400" : "text-slate-800 dark:text-slate-200"}>
                  {r.item.name || r.item.hostname}
                </span>
                {r.message && (
                  <span className={`block text-xs ${r.status === "failed" ? "text-red-600 dark:text-red-400" : "text-slate-400"}`}>
                    {r.status === "skipped" ? `left out: ${r.message}` : r.message}
                  </span>
                )}
              </span>
            </li>
          ))}
        </ul>
        {phase === "confirm" && (
          <p className="text-xs text-slate-500 dark:text-slate-400">
            One request per machine, about four a second, so headscale's rate limit is not hit. Same as running{" "}
            <code className="font-mono">{spec.cli(nodes[0]).replace(/\S+$/, "<id>")}</code> for each.
          </p>
        )}
        <div className="flex justify-end gap-2">
          {phase === "confirm" && (
            <>
              <Button onClick={close}>Cancel</Button>
              <Button variant={spec.danger ? "danger" : "primary"} disabled={applies === 0} onClick={start}>
                {spec.confirm} {plural(applies)}
              </Button>
            </>
          )}
          {phase === "running" && (
            <Button
              onClick={() => {
                stop.current = true;
              }}
            >
              Stop after this one
            </Button>
          )}
          {phase === "finished" && (
            <Button variant="primary" onClick={close}>
              Close
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}
