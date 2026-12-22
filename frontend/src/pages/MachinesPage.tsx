// Machines: table with search + filters, rename / tags / routes / expire /
// approve / update client / delete flows, bulk actions on selected rows
// (MachinesBulk.tsx), node detail drawer, and the Add-device wizard.
//
// Every write sends the revision of the machine as it was shown. Headscale
// refuses a write for a machine that changed since (409); the page then says
// so and shows the fresh state instead of writing over the other change.

import { useEffect, useMemo, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ApiError, conflictNode } from "../api/client";
import {
  lookupAuthRequest,
  useCreateAuthKey,
  useDeleteNode,
  useExpireNode,
  useMeta,
  useDevices,
  useNodeDetails,
  useNodes,
  useRegisterDevice,
  useRenameNode,
  useSetApproval,
  useSetRoutes,
  useSetTags,
  useUpdateClient,
  useUsers,
} from "../api/queries";
import type { Device, Node } from "../api/types";
import { PageHeader } from "../components/Layout";
import {
  CapabilityNotice,
  CliHint,
  Code,
  ConfirmDialog,
  CopyButton,
  SecretModal,
  errorText,
} from "../components/common";
import { Badge, Button, Checkbox, EmptyState, Field, Input, Modal, OnlineDot, RowMenu, Select, Table, Td, Th, useToast } from "../components/ui";
import {
  DAY,
  absoluteTime,
  clientTooOld,
  expiresWithin,
  nodeAdvertisesExit,
  nodeIsExitNode,
  ownerLabel,
  relativeTime,
  shortClientVersion,
  subnetRoutesOf,
  userLabel,
} from "../lib/format";
import { BulkBar, BulkModal, updateRefusedText, type BulkAction } from "./MachinesBulk";
import { TagsOverviewModal } from "./TagsOverview";

// A node name is a DNS label: lowercase letters, digits and hyphens, not at
// either end, at most 63 characters.
const HOSTNAME_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

type NodeAction = "rename" | "tags" | "routes" | "expire" | "approve" | "unapprove" | "update-client" | "delete";

/**
 * The toast of a failed write. A machine that changed since it was loaded is
 * its own case: nothing was written, and the list has the fresh state.
 */
function nodeWriteError(toast: ReturnType<typeof useToast>, title: string, e: unknown): boolean {
  if (conflictNode(e) || (e instanceof ApiError && e.status === 409 && e.code === "conflict")) {
    toast.error(
      "This machine changed since you opened it",
      "Another admin, the CLI or headscale itself changed it in the meantime. Nothing was written — the list shows the current state; check it and try again.",
    );
    return true;
  }
  toast.error(title, errorText(e));
  return false;
}

type Filter =
  | { kind: "state"; value: "online" | "offline" | "expired" | "expires-soon" | "pending-approval" }
  | { kind: "user"; value: string }
  | { kind: "tag"; value: string }
  | { kind: "is"; value: string }
  | { kind: "registered"; value: string };

function nodeMatches(n: Node, search: string, filters: Filter[], minClient?: string, device?: Device): boolean {
  if (search) {
    const hay = [n.name, n.hostname, ...(n.addresses ?? []), ownerLabel(n.owner), n.os, n.clientVersion]
      .join(" ")
      .toLowerCase();
    if (!hay.includes(search.toLowerCase())) return false;
  }
  // AND across kinds, OR within one kind.
  const kinds = new Map<string, Filter[]>();
  for (const f of filters) {
    const k = f.kind + (f.kind === "is" ? ":" + f.value : "");
    kinds.set(k, [...(kinds.get(k) ?? []), f]);
  }
  for (const group of kinds.values()) {
    const ok = group.some((f) => {
      switch (f.kind) {
        case "state":
          if (f.value === "online") return n.connectedToControl;
          if (f.value === "offline") return !n.connectedToControl;
          if (f.value === "expired") return n.expired;
          if (f.value === "pending-approval") return !n.approved;
          return !n.expired && expiresWithin(n.expiry, 7 * DAY);
        case "user":
          return !!n.owner.user && userLabel(n.owner.user) === f.value;
        case "tag":
          return n.owner.tags.includes(f.value);
        case "registered":
          return n.registerMethod === f.value;
        case "is":
          switch (f.value) {
            case "exit-node":
              return nodeIsExitNode(n);
            case "subnet-router":
              return subnetRoutesOf(n).advertised.length > 0;
            case "ephemeral":
              return n.ephemeral;
            case "tagged":
              return n.owner.tags.length > 0;
            case "update-available":
              return n.updateAvailable;
            case "client-too-old":
              return clientTooOld(n.clientVersion, minClient);
            case "ssh":
              return device?.sshEnabled === true;
            case "pending-routes":
              return subnetRoutesOf(n).pending.length > 0 ||
                (nodeAdvertisesExit(n) && !nodeIsExitNode(n));
            case "never-expires":
              return !n.expiry;
            default:
              return true;
          }
      }
    });
    if (!ok) return false;
  }
  return true;
}

export function MachinesPage() {
  const { data: nodes, isLoading } = useNodes();
  const { data: meta } = useMeta();
  const { id: detailId } = useParams();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const [search, setSearch] = useState("");
  // The dashboard links here with ?approval=pending to show who waits, the
  // Users page with ?user=<name> to show one user's machines.
  const [filters, setFilters] = useState<Filter[]>(() => {
    const initial: Filter[] = [];
    if (searchParams.get("approval") === "pending") initial.push({ kind: "state", value: "pending-approval" });
    const user = searchParams.get("user");
    if (user) initial.push({ kind: "user", value: user });
    return initial;
  });
  const [modal, setModal] = useState<
    | { kind: "rename"; node: Node }
    | { kind: "tags"; node: Node }
    | { kind: "routes"; node: Node }
    | { kind: "expire"; node: Node }
    | { kind: "unapprove"; node: Node }
    | { kind: "update-client"; node: Node }
    | { kind: "delete"; node: Node }
    | { kind: "bulk"; action: BulkAction; nodes: Node[] }
    | { kind: "tags-overview" }
    | { kind: "add" }
    | null
  >(null);
  // Machines ticked for a bulk action, by ID.
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const deviceApproval = meta?.capabilities.deviceApproval ?? false;
  const minClient = meta?.minClientVersion;
  // What /api/v2 adds per machine (Tailscale SSH, …), by node ID; absent
  // when headscale does not answer for it.
  const { data: deviceList } = useDevices();
  const devices = useMemo(() => new Map((deviceList ?? []).map((d) => [d.id, d])), [deviceList]);
  const setApproval = useSetApproval();
  const toast = useToast();

  // Approving lets a waiting device in: one click, no dialog. Taking an
  // approval back cuts a device off, so that one asks first.
  const onAction = (node: Node) => (kind: NodeAction) => {
    if (kind === "approve") {
      setApproval.mutate(
        { id: node.id, approved: true, revision: node.revision },
        {
          onSuccess: (res) => toast.success(`Approved ${res.node.name}`),
          onError: (e) => nodeWriteError(toast, "Approve failed", e),
        },
      );
      return;
    }
    setModal({ kind, node });
  };

  const filtered = useMemo(
    () => (nodes ?? []).filter((n) => nodeMatches(n, search, filters, minClient, devices.get(n.id))),
    [nodes, search, filters, minClient, devices],
  );
  const detailNode = (nodes ?? []).find((n) => n.id === detailId);
  // What is ticked and still exists, in the order of the list.
  const selectedNodes = useMemo(() => (nodes ?? []).filter((n) => selected.has(n.id)), [nodes, selected]);
  const allShownSelected = filtered.length > 0 && filtered.every((n) => selected.has(n.id));
  const toggle = (id: string, on: boolean) =>
    setSelected((cur) => {
      const next = new Set(cur);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  const toggleAllShown = (on: boolean) =>
    setSelected((cur) => {
      const next = new Set(cur);
      for (const n of filtered) {
        if (on) next.add(n.id);
        else next.delete(n.id);
      }
      return next;
    });

  const addFilter = (f: Filter) => {
    setFilters((fs) =>
      fs.some((x) => x.kind === f.kind && x.value === f.value) ? fs : [...fs, f],
    );
  };

  return (
    <>
      <PageHeader
        title="Machines"
        subtitle={
          nodes
            ? `${nodes.filter((n) => n.connectedToControl).length} online of ${nodes.length}` +
              (deviceApproval && nodes.some((n) => !n.approved)
                ? ` · ${nodes.filter((n) => !n.approved).length} waiting for approval`
                : "")
            : undefined
        }
        actions={
          <>
            <Button onClick={() => setModal({ kind: "tags-overview" })}>Tags</Button>
            <Button variant="primary" onClick={() => setModal({ kind: "add" })}>
              + Add device
            </Button>
          </>
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input
          placeholder="Search name, IP, user, tag, OS…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          className="max-w-xs"
        />
        <FilterPicker
          onAdd={addFilter}
          nodes={nodes ?? []}
          deviceApproval={deviceApproval}
          anyTooOld={(nodes ?? []).some((n) => clientTooOld(n.clientVersion, minClient))}
          anySsh={(deviceList ?? []).some((d) => d.sshEnabled)}
        />
        {filters.map((f, i) => (
          <Badge key={i} tone="blue">
            {f.kind}:{f.value}
            <button
              className="ml-1 opacity-70 hover:opacity-100"
              onClick={() => setFilters((fs) => fs.filter((_, j) => j !== i))}
            >
              ✕
            </button>
          </Badge>
        ))}
      </div>

      {selectedNodes.length > 0 && (
        <BulkBar
          selected={selectedNodes}
          deviceApproval={deviceApproval}
          onAction={(action) => setModal({ kind: "bulk", action, nodes: selectedNodes })}
          onClear={() => setSelected(new Set())}
        />
      )}

      {isLoading ? (
        <p className="text-sm text-slate-500">Loading machines…</p>
      ) : (nodes ?? []).length === 0 ? (
        <EmptyState title="No machines yet">
          <p>Connect your first device to headscale:</p>
          <div className="mx-auto mt-2 max-w-md text-left">
            <Code block>{`tailscale up --login-server ${meta?.publicServerUrl ?? "<your-headscale-url>"}`}</Code>
          </div>
          <p className="mt-2">
            …then register it here via <strong>Add device</strong>.
          </p>
        </EmptyState>
      ) : (
        <Table
          head={
            <>
              <Th className="w-8">
                <input
                  type="checkbox"
                  aria-label="Select all machines shown"
                  className="h-4 w-4 rounded-sm border-slate-300 text-indigo-600 focus:ring-indigo-500 dark:border-slate-600"
                  checked={allShownSelected}
                  onChange={(e) => toggleAllShown(e.target.checked)}
                />
              </Th>
              <Th>Machine</Th>
              <Th>Owner</Th>
              <Th>Address</Th>
              <Th>Client</Th>
              <Th>Status</Th>
              <Th>Expiry</Th>
              <Th className="w-10" />
            </>
          }
        >
          {filtered.map((n) => (
            <NodeRow
              key={n.id}
              node={n}
              deviceApproval={deviceApproval}
              minClient={minClient}
              device={devices.get(n.id)}
              selected={selected.has(n.id)}
              onSelect={(on) => toggle(n.id, on)}
              onOpen={() => navigate(`/machines/${n.id}`)}
              onAction={onAction(n)}
              onFilterUser={(u) => addFilter({ kind: "user", value: u })}
              onFilterTag={(t) => addFilter({ kind: "tag", value: t })}
            />
          ))}
        </Table>
      )}

      {modal?.kind === "rename" && <RenameModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "tags" && <TagsModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "routes" && <RoutesModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "expire" && <ExpireModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "unapprove" && <UnapproveModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "update-client" && <UpdateClientModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "delete" && <DeleteModal node={modal.node} onClose={() => setModal(null)} />}
      {modal?.kind === "bulk" && (
        <BulkModal
          action={modal.action}
          nodes={modal.nodes}
          onClose={(doneIds) => {
            // What is done leaves the selection; what failed stays ticked.
            setSelected((cur) => new Set([...cur].filter((id) => !doneIds.includes(id))));
            setModal(null);
          }}
        />
      )}
      {modal?.kind === "tags-overview" && (
        <TagsOverviewModal
          onFilter={(tag) => {
            setFilters([{ kind: "tag", value: tag }]);
            setSearch("");
            setModal(null);
          }}
          onClose={() => setModal(null)}
        />
      )}
      {modal?.kind === "add" && (
        <AddDeviceWizard
          publicServerUrl={meta?.publicServerUrl ?? ""}
          deviceApproval={deviceApproval}
          onClose={() => setModal(null)}
        />
      )}
      {detailNode && (
        <NodeDetail
          node={detailNode}
          deviceApproval={deviceApproval}
          minClient={minClient}
          onClose={() => navigate("/machines")}
          onAction={onAction(detailNode)}
        />
      )}
    </>
  );
}

function FilterPicker({
  onAdd,
  nodes,
  deviceApproval,
  anyTooOld,
  anySsh,
}: {
  onAdd: (f: Filter) => void;
  nodes: Node[];
  deviceApproval: boolean;
  anyTooOld: boolean;
  anySsh: boolean;
}) {
  const users = [...new Set(nodes.flatMap((n) => (n.owner.user ? [userLabel(n.owner.user)] : [])))];
  const tags = [...new Set(nodes.flatMap((n) => n.owner.tags))];
  return (
    <Select
      value=""
      onChange={(e) => {
        const v = e.target.value;
        if (!v) return;
        const [kind, ...rest] = v.split(":");
        onAdd({ kind, value: rest.join(":") } as Filter);
        e.target.value = "";
      }}
    >
      <option value="">+ Filter</option>
      <optgroup label="State">
        <option value="state:online">online</option>
        <option value="state:offline">offline</option>
        <option value="state:expired">expired</option>
        <option value="state:expires-soon">expires soon</option>
        {deviceApproval && <option value="state:pending-approval">waiting for approval</option>}
      </optgroup>
      <optgroup label="Properties">
        <option value="is:exit-node">exit node</option>
        <option value="is:subnet-router">subnet router</option>
        <option value="is:pending-routes">routes pending approval</option>
        <option value="is:ephemeral">ephemeral</option>
        <option value="is:tagged">tagged</option>
        <option value="is:never-expires">never expires</option>
        <option value="is:update-available">client update available</option>
        {anyTooOld && <option value="is:client-too-old">client too old for headscale</option>}
        {anySsh && <option value="is:ssh">runs Tailscale SSH</option>}
      </optgroup>
      <optgroup label="Registered via">
        <option value="registered:authKey">auth key</option>
        <option value="registered:cli">interactive</option>
        <option value="registered:oidc">OIDC</option>
      </optgroup>
      {users.length > 0 && (
        <optgroup label="User">
          {users.map((u) => (
            <option key={u} value={`user:${u}`}>
              {u}
            </option>
          ))}
        </optgroup>
      )}
      {tags.length > 0 && (
        <optgroup label="Tag">
          {tags.map((t) => (
            <option key={t} value={`tag:${t}`}>
              {t}
            </option>
          ))}
        </optgroup>
      )}
    </Select>
  );
}

function NodeBadges({ n, deviceApproval, minClient, device }: { n: Node; deviceApproval: boolean; minClient?: string; device?: Device }) {
  const routes = subnetRoutesOf(n);
  return (
    <span className="flex flex-wrap gap-1">
      {deviceApproval && !n.approved && (
        <Badge tone="yellow" title="This device waits for an admin to approve it before it can use the tailnet">
          Awaiting approval
        </Badge>
      )}
      {n.expired && <Badge tone="red">Expired</Badge>}
      {!n.expired && expiresWithin(n.expiry, 7 * DAY) && <Badge tone="yellow">Expires soon</Badge>}
      {n.ephemeral && <Badge tone="purple">Ephemeral</Badge>}
      {nodeIsExitNode(n) && <Badge tone="blue">Exit node</Badge>}
      {routes.advertised.length > 0 && <Badge tone="blue">Subnet router</Badge>}
      {(routes.pending.length > 0 || (nodeAdvertisesExit(n) && !nodeIsExitNode(n))) && (
        <Badge tone="yellow">Routes pending</Badge>
      )}
      {device?.sshEnabled && (
        <Badge tone="gray" title="This machine runs Tailscale SSH; the policy's SSH rules say who may log in">
          SSH
        </Badge>
      )}
      {device?.blocksIncomingConnections && (
        <Badge tone="gray" title="Shields up: this machine takes no connections from the tailnet">
          Shields up
        </Badge>
      )}
      {clientTooOld(n.clientVersion, minClient) && (
        <Badge
          tone="red"
          title={`Its Tailscale client (${shortClientVersion(n.clientVersion)}) is older than ${minClient}, the oldest this headscale lets connect. Update the client on the machine itself.`}
        >
          Client too old
        </Badge>
      )}
      {n.problems.length > 0 && (
        <Badge tone="red" title={`headscale reports: ${n.problems.join(", ")}`}>
          Needs attention
        </Badge>
      )}
    </span>
  );
}

/** What the row and the drawer offer for a node, given device approval. */
function nodeMenu(n: Node, deviceApproval: boolean): ReadonlyArray<readonly [NodeAction, string]> {
  const approval: Array<readonly [NodeAction, string]> = !deviceApproval
    ? []
    : n.approved
      ? [["unapprove", "Take back approval…"]]
      : [["approve", "Approve device"]];
  const update: Array<readonly [NodeAction, string]> = n.updateAvailable ? [["update-client", "Update client…"]] : [];
  return [
    ...approval,
    ["rename", "Rename"],
    ["tags", "Edit tags"],
    ["routes", "Edit route settings"],
    ["expire", "Expiry…"],
    ...update,
    ["delete", "Delete…"],
  ];
}

function NodeRow({
  node: n,
  deviceApproval,
  minClient,
  device,
  selected,
  onSelect,
  onOpen,
  onAction,
  onFilterUser,
  onFilterTag,
}: {
  node: Node;
  deviceApproval: boolean;
  minClient?: string;
  device?: Device;
  selected: boolean;
  onSelect: (on: boolean) => void;
  onOpen: () => void;
  onAction: (kind: NodeAction) => void;
  onFilterUser: (user: string) => void;
  onFilterTag: (tag: string) => void;
}) {
  const tagged = n.owner.tags.length > 0;
  return (
    <tr className={selected ? "bg-indigo-50/60 dark:bg-indigo-950/30" : "hover:bg-slate-50 dark:hover:bg-slate-800/50"}>
      <Td>
        <input
          type="checkbox"
          aria-label={`Select ${n.name || n.hostname}`}
          className="h-4 w-4 rounded-sm border-slate-300 text-indigo-600 focus:ring-indigo-500 dark:border-slate-600"
          checked={selected}
          onChange={(e) => onSelect(e.target.checked)}
        />
      </Td>
      <Td>
        <button onClick={onOpen} className="text-left">
          <span className="whitespace-nowrap font-medium text-slate-900 hover:underline dark:text-slate-100">
            {n.name || n.hostname}
          </span>
          {n.hostname && n.hostname !== n.name && (
            <span className="ml-1.5 text-xs text-slate-400" title="Hostname the machine reports">
              ({n.hostname})
            </span>
          )}
        </button>
        <div className="mt-1">
          <NodeBadges n={n} deviceApproval={deviceApproval} minClient={minClient} device={device} />
        </div>
      </Td>
      <Td>
        {tagged ? (
          <span className="flex flex-wrap gap-1">
            {n.owner.tags.map((t) => (
              <button key={t} onClick={() => onFilterTag(t)}>
                <Badge tone="purple">{t}</Badge>
              </button>
            ))}
          </span>
        ) : (
          <button
            className="text-slate-700 hover:underline dark:text-slate-300"
            onClick={() => onFilterUser(userLabel(n.owner.user))}
          >
            {userLabel(n.owner.user)}
          </button>
        )}
      </Td>
      <Td>
        <span className="flex items-center gap-1 font-mono text-xs">
          {n.addresses?.[0] ?? "—"}
          {n.addresses?.[0] && <CopyButton text={n.addresses[0]} />}
        </span>
      </Td>
      <Td>
        {n.os || n.clientVersion ? (
          <span className="text-xs text-slate-500">
            {n.os || "?"}
            {n.clientVersion && <span className="ml-1 text-slate-400">{shortClientVersion(n.clientVersion)}</span>}
            {n.updateAvailable && (
              <span className="ml-1.5">
                <Badge tone="yellow" title="A newer Tailscale client is available for this machine">
                  update
                </Badge>
              </span>
            )}
          </span>
        ) : (
          <span className="text-xs text-slate-400">—</span>
        )}
      </Td>
      <Td>
        <span className="flex items-center gap-1.5">
          <OnlineDot online={n.connectedToControl} />
          <span className="text-xs text-slate-500">
            {n.connectedToControl ? "online" : relativeTime(n.lastSeen)}
          </span>
        </span>
      </Td>
      <Td>
        <span className="text-xs text-slate-500" title={absoluteTime(n.expiry)}>
          {n.expiry ? relativeTime(n.expiry) : "never"}
        </span>
      </Td>
      <Td>
        <RowMenu width="w-48" items={nodeMenu(n, deviceApproval)} onSelect={onAction} />
      </Td>
    </tr>
  );
}

// ---- modals ----

function RenameModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const [name, setName] = useState(node.name ?? "");
  const rename = useRenameNode();
  const toast = useToast();
  const valid = HOSTNAME_RE.test(name);
  return (
    <Modal title={`Rename ${node.name}`} onClose={onClose}>
      <div className="space-y-3">
        <Field
          label="New name"
          hint="1–63 lowercase letters, digits or hyphens; becomes the MagicDNS name. A name another machine has is refused."
        >
          <Input
            value={name}
            onChange={(e) => setName(e.target.value.toLowerCase())}
            autoFocus
          />
        </Field>
        {!valid && name.length > 0 && (
          <p className="text-xs text-red-600">Invalid hostname format.</p>
        )}
        {node.hostname && node.hostname !== node.name && (
          <p className="text-xs text-slate-500">
            The machine itself reports the hostname <Code>{node.hostname}</Code>; that does not change.
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={!valid || name === node.name}
            loading={rename.isPending}
            onClick={() =>
              rename.mutate(
                { id: node.id, newName: name, revision: node.revision },
                {
                  onSuccess: () => {
                    toast.success(`Renamed to ${name}`);
                    onClose();
                  },
                  onError: (e) => {
                    if (e instanceof ApiError && e.code === "name_taken") {
                      toast.error("Another machine already has this name");
                      return;
                    }
                    if (nodeWriteError(toast, "Rename failed", e)) onClose();
                  },
                },
              )
            }
          >
            Rename
          </Button>
        </div>
        <CliHint command={`headscale nodes set ${node.id} --name ${name || "<new-name>"}`} />
      </div>
    </Modal>
  );
}

function TagsModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const [tags, setTags] = useState<string[]>(node.owner.tags);
  const [draft, setDraft] = useState("");
  const setTagsMut = useSetTags();
  const toast = useToast();
  const wasUserOwned = node.owner.tags.length === 0;

  const addDraft = () => {
    let t = draft.trim().toLowerCase();
    if (!t) return;
    if (!t.startsWith("tag:")) t = "tag:" + t;
    if (!tags.includes(t)) setTags([...tags, t]);
    setDraft("");
  };

  return (
    <Modal title={`Tags for ${node.name}`} onClose={onClose}>
      <div className="space-y-3">
        {wasUserOwned && tags.length > 0 && (
          <CapabilityNotice level="impossible">
            Adding tags converts this node to <strong>tag ownership</strong>: it no longer belongs to{" "}
            {userLabel(node.owner.user)}, and headscale cannot give it back to a user. Its key expiry stays as it
            is.
          </CapabilityNotice>
        )}
        {!wasUserOwned && tags.length === 0 && (
          <p className="text-xs text-red-600">
            A tagged machine needs at least one tag. To give it back to a user, delete it and register it again.
          </p>
        )}
        <div className="flex flex-wrap gap-1.5">
          {tags.map((t) => (
            <Badge key={t} tone="purple">
              {t}
              <button className="ml-1 opacity-70 hover:opacity-100" onClick={() => setTags(tags.filter((x) => x !== t))}>
                ✕
              </button>
            </Badge>
          ))}
          {tags.length === 0 && <span className="text-xs text-slate-400">no tags</span>}
        </div>
        <div className="flex gap-2">
          <Input
            placeholder="tag:server"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                addDraft();
              }
            }}
          />
          <Button onClick={addDraft}>Add</Button>
        </div>
        <p className="text-xs text-slate-500">
          Headscale accepts only tags the policy defines in <Code>tagOwners</Code>.
        </p>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={tags.length === 0}
            loading={setTagsMut.isPending}
            onClick={() =>
              setTagsMut.mutate(
                { id: node.id, tags, revision: node.revision },
                {
                  onSuccess: () => {
                    toast.success("Tags updated");
                    onClose();
                  },
                  onError: (e) => {
                    if (e instanceof ApiError && e.code === "tags_not_permitted") {
                      const refused = (e.details?.tags as string[] | undefined) ?? [];
                      toast.error(
                        "The policy does not define these tags",
                        `${refused.join(", ") || "A tag"} is not in tagOwners of the policy. Add it there first (Access Controls).`,
                      );
                      return;
                    }
                    if (nodeWriteError(toast, "Tag update failed", e)) onClose();
                  },
                },
              )
            }
          >
            Save tags
          </Button>
        </div>
        <CliHint command={`headscale nodes tags set ${node.id} ${tags.join(",") || "<tags>"}`} />
      </div>
    </Modal>
  );
}

export function RoutesModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const routes = subnetRoutesOf(node);
  const advertisesExit = nodeAdvertisesExit(node);
  const initialExit = nodeIsExitNode(node);
  const allSubnet = [...new Set([...routes.advertised, ...routes.approved])].sort();
  const [approved, setApproved] = useState<Set<string>>(new Set(routes.approved));
  const [exit, setExit] = useState(initialExit);
  const setRoutesMut = useSetRoutes();
  const toast = useToast();

  const approve: string[] = [];
  const revoke: string[] = [];
  for (const r of allSubnet) {
    const was = routes.approved.includes(r);
    const is = approved.has(r);
    if (!was && is) approve.push(r);
    if (was && !is) revoke.push(r);
  }
  if (!initialExit && exit) approve.push("0.0.0.0/0", "::/0");
  if (initialExit && !exit) revoke.push("0.0.0.0/0", "::/0");
  const dirty = approve.length > 0 || revoke.length > 0;

  const submit = () =>
    setRoutesMut.mutate(
      {
        id: node.id,
        approve,
        revoke,
        revision: node.revision,
      },
      {
        onSuccess: () => {
          toast.success("Routes updated");
          onClose();
        },
        onError: (e) => {
          if (nodeWriteError(toast, "Route update failed", e)) onClose();
        },
      },
    );

  return (
    <Modal title={`Route settings — ${node.name}`} onClose={onClose} wide>
      <div className="space-y-4">
        <section>
          <h3 className="mb-2 text-sm font-semibold">Subnet routes</h3>
          {allSubnet.length === 0 ? (
            <p className="text-sm text-slate-500">
              This node advertises no subnet routes. On the device:{" "}
              <Code>tailscale set --advertise-routes=10.0.0.0/24</Code>
            </p>
          ) : (
            <ul className="space-y-1.5">
              {allSubnet.map((r) => {
                const advertised = routes.advertised.includes(r);
                const serving = (node.servingRoutes ?? []).includes(r);
                return (
                  <li key={r} className="flex items-center justify-between gap-2 rounded-md border border-slate-200 px-3 py-2 dark:border-slate-700">
                    <Checkbox
                      checked={approved.has(r)}
                      onChange={(e) => {
                        const next = new Set(approved);
                        e.target.checked ? next.add(r) : next.delete(r);
                        setApproved(next);
                      }}
                      label={<span className="font-mono text-xs">{r}</span>}
                    />
                    <span className="flex gap-1">
                      {serving && <Badge tone="green">serving</Badge>}
                      {advertised && !approved.has(r) && <Badge tone="yellow">awaiting approval</Badge>}
                      {!advertised && <Badge tone="red" title="Approved but the node no longer advertises this route">stale approval</Badge>}
                    </span>
                  </li>
                );
              })}
            </ul>
          )}
        </section>

        <section>
          <h3 className="mb-2 text-sm font-semibold">Exit node</h3>
          {advertisesExit || initialExit ? (
            <Checkbox
              checked={exit}
              onChange={(e) => setExit(e.target.checked)}
              label={
                <>
                  Use as exit node{" "}
                  <span className="text-xs text-slate-400">
                    (approves 0.0.0.0/0 and ::/0 together — headscale pairs them)
                  </span>
                </>
              }
            />
          ) : (
            <p className="text-sm text-slate-500">
              Not advertised by this node. On the device: <Code>tailscale set --advertise-exit-node</Code>
            </p>
          )}
        </section>

        {dirty && (
          <div className="rounded-md border border-slate-200 px-3 py-2 text-xs dark:border-slate-700">
            {approve.length > 0 && (
              <p className="text-emerald-700 dark:text-emerald-400">+ approve: {approve.join(", ")}</p>
            )}
            {revoke.length > 0 && (
              <p className="text-red-700 dark:text-red-400">− revoke: {revoke.join(", ")}</p>
            )}
          </div>
        )}

        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!dirty} loading={setRoutesMut.isPending} onClick={submit}>
            Apply changes
          </Button>
        </div>
        <CliHint command={`headscale nodes routes set ${node.id} <full-list>`} />
      </div>
    </Modal>
  );
}

function ExpireModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const [mode, setMode] = useState<"now" | "at" | "never">("now");
  const [at, setAt] = useState("");
  const expire = useExpireNode();
  const toast = useToast();

  return (
    <Modal title={`Key expiry — ${node.name}`} onClose={onClose}>
      <div className="space-y-3 text-sm">
        <p className="text-xs text-slate-500">
          Now: {node.expired ? "expired " : ""}
          {node.expiry ? `${relativeTime(node.expiry)} (${absoluteTime(node.expiry)})` : "never expires"}. This
          applies to tagged machines too.
        </p>
        {(
          [
            ["now", "Expire now", "forces the device to re-authenticate"],
            ["at", "Expire at…", "schedule a future expiry"],
            ["never", "Never expire", "disables key expiry (recommended for servers)"],
          ] as const
        ).map(([value, label, hint]) => (
          <label key={value} className="flex cursor-pointer items-start gap-2">
            <input
              type="radio"
              name="expire-mode"
              checked={mode === value}
              onChange={() => setMode(value)}
              className="mt-0.5"
            />
            <span>
              <span className="font-medium">{label}</span>
              <span className="ml-1.5 text-xs text-slate-500">{hint}</span>
            </span>
          </label>
        ))}
        {mode === "at" && (
          <Input
            type="datetime-local"
            value={at}
            onChange={(e) => setAt(e.target.value)}
            min={new Date(Date.now() + 60_000).toISOString().slice(0, 16)}
          />
        )}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant={mode === "now" ? "danger" : "primary"}
            loading={expire.isPending}
            disabled={mode === "at" && !at}
            onClick={() =>
              expire.mutate(
                {
                  id: node.id,
                  mode,
                  expiry: mode === "at" ? new Date(at).toISOString() : undefined,
                  revision: node.revision,
                },
                {
                  onSuccess: () => {
                    toast.success("Expiry updated");
                    onClose();
                  },
                  onError: (e) => {
                    if (nodeWriteError(toast, "Expiry update failed", e)) onClose();
                  },
                },
              )
            }
          >
            Apply
          </Button>
        </div>
        <CliHint
          command={
            mode === "never"
              ? `headscale nodes set ${node.id} --expiry never`
              : mode === "at"
                ? `headscale nodes set ${node.id} --expiry ${at ? new Date(at).toISOString() : "<time>"}`
                : `headscale nodes expire ${node.id}`
          }
        />
      </div>
    </Modal>
  );
}

function DeleteModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const deleteNode = useDeleteNode();
  const toast = useToast();
  const serving = (node.servingRoutes ?? []).length > 0;
  return (
    <ConfirmDialog
      title={`Delete ${node.name}?`}
      danger
      typeToConfirm={node.name}
      confirmLabel="Delete machine"
      busy={deleteNode.isPending}
      cli={`headscale nodes delete ${node.id}`}
      message={
        <div className="space-y-2">
          <p>The machine is removed from the tailnet and must re-register to return.</p>
          {serving && (
            <p className="font-medium text-red-600 dark:text-red-400">
              This node is currently serving routes ({(node.servingRoutes ?? []).join(", ")}) — clients
              using them will lose connectivity.
            </p>
          )}
        </div>
      }
      onCancel={onClose}
      onConfirm={() =>
        deleteNode.mutate(
          { id: node.id, revision: node.revision },
          {
            onSuccess: () => {
              toast.success(`Deleted ${node.name}`);
              onClose();
            },
            onError: (e) => {
              if (nodeWriteError(toast, "Delete failed", e)) onClose();
            },
          },
        )
      }
    />
  );
}

/** Taking an approval back cuts the device off until it is approved again. */
function UpdateClientModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const update = useUpdateClient();
  const toast = useToast();
  const name = node.name || node.hostname;
  return (
    <ConfirmDialog
      title={`Update the Tailscale client on ${name}?`}
      confirmLabel="Start update"
      busy={update.isPending}
      cli={`headscale nodes update-client ${node.id}`}
      message={
        <div className="space-y-2">
          <p>
            The machine installs the newest stable Tailscale client
            {node.clientVersion ? <> (it runs {shortClientVersion(node.clientVersion)})</> : null}. Its connection drops
            for a moment while the client restarts.
          </p>
          <p className="text-xs text-slate-500">
            Headscale answers when the machine started, not when it is done; the version shown here changes once the
            machine reconnects. A machine must be connected and allow updates from the server (
            <Code>tailscale set --auto-update</Code>).
          </p>
        </div>
      }
      onCancel={onClose}
      onConfirm={() =>
        update.mutate(
          { id: node.id },
          {
            onSuccess: () => {
              toast.success(`Update started on ${name}`);
              onClose();
            },
            onError: (e) => {
              toast.error(`${name} did not start the update`, updateRefusedText(e) ?? errorText(e));
              onClose();
            },
          },
        )
      }
    />
  );
}

function UnapproveModal({ node, onClose }: { node: Node; onClose: () => void }) {
  const setApproval = useSetApproval();
  const toast = useToast();
  return (
    <ConfirmDialog
      title={`Take back the approval of ${node.name}?`}
      danger
      confirmLabel="Take back approval"
      busy={setApproval.isPending}
      cli={`headscale nodes unapprove ${node.id}`}
      message={
        <p>
          The device stays registered but can no longer use the tailnet until an admin approves it again. Nothing
          else about it changes.
        </p>
      }
      onCancel={onClose}
      onConfirm={() =>
        setApproval.mutate(
          { id: node.id, approved: false, revision: node.revision },
          {
            onSuccess: () => {
              toast.success(`${node.name} is no longer approved`);
              onClose();
            },
            onError: (e) => {
              nodeWriteError(toast, "Could not take the approval back", e);
              onClose();
            },
          },
        )
      }
    />
  );
}

// ---- node detail drawer ----

function NodeDetail({
  node: n,
  deviceApproval,
  minClient,
  onClose,
  onAction,
}: {
  node: Node;
  deviceApproval: boolean;
  minClient?: string;
  onClose: () => void;
  onAction: (kind: NodeAction) => void;
}) {
  const registerLabel: Record<string, string> = {
    authKey: "auth key",
    cli: "interactive",
    oidc: "OIDC",
  };
  const attributes = Object.entries(n.attributes ?? {});
  const { data: details } = useNodeDetails(n.id);
  const device = details?.device;
  const updating = details?.updateStatus === "updating";
  return (
    <div className="fixed inset-0 z-40 flex justify-end bg-black/30" onClick={onClose}>
      <div
        className="h-full w-full max-w-lg overflow-y-auto bg-white p-5 shadow-xl dark:bg-slate-900"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-4 flex items-start justify-between">
          <div>
            <h2 className="flex items-center gap-2 text-lg font-semibold">
              <OnlineDot online={n.connectedToControl} /> {n.name || n.hostname}
            </h2>
            <p className="text-xs text-slate-500">{n.fqdn || n.hostname}</p>
            <div className="mt-2">
              <NodeBadges n={n} deviceApproval={deviceApproval} minClient={minClient} device={device} />
            </div>
          </div>
          <button onClick={onClose} className="rounded-sm p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800">
            ✕
          </button>
        </div>

        <div className="mb-4 flex flex-wrap gap-2">
          {deviceApproval && !n.approved && (
            <Button variant="primary" onClick={() => onAction("approve")}>
              Approve device
            </Button>
          )}
          <Button onClick={() => onAction("rename")}>Rename</Button>
          <Button onClick={() => onAction("tags")}>Tags</Button>
          <Button onClick={() => onAction("routes")}>Routes</Button>
          <Button onClick={() => onAction("expire")}>Expiry</Button>
          {deviceApproval && n.approved && <Button onClick={() => onAction("unapprove")}>Take back approval</Button>}
          <Button variant="danger" onClick={() => onAction("delete")}>
            Delete
          </Button>
        </div>

        {n.problems.length > 0 && (
          <div className="mb-4 rounded-md border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-800 dark:border-red-700 dark:bg-red-950/40 dark:text-red-300">
            Headscale reports a problem with this machine: <Code>{n.problems.join(", ")}</Code>.{" "}
            {n.problems.includes("node_name_invalid") && "Give it a valid name with Rename. "}
            {n.problems.includes("node_expiry_invalid") && "Set its expiry again with Expiry. "}
          </div>
        )}

        <dl className="space-y-3 text-sm">
          <DetailRow label="Owner">
            {n.owner.tags.length > 0 ? (
              <span className="flex flex-wrap gap-1">
                {n.owner.tags.map((t) => (
                  <Badge key={t} tone="purple">
                    {t}
                  </Badge>
                ))}
              </span>
            ) : (
              userLabel(n.owner.user)
            )}
            <p className="mt-1 text-xs text-slate-400">
              A machine keeps its user. It can be turned into a tagged machine, but not back and not moved to
              another user.
            </p>
          </DetailRow>
          {deviceApproval && (
            <DetailRow label="Device approval">
              {n.approved ? <Badge tone="green">approved</Badge> : <Badge tone="yellow">waiting for approval</Badge>}
            </DetailRow>
          )}
          <DetailRow label="Name and hostname">
            <span className="font-mono text-xs">{n.name}</span>
            {n.hostname !== n.name && (
              <span className="ml-2 text-xs text-slate-500">
                reports itself as <span className="font-mono">{n.hostname}</span>
              </span>
            )}
          </DetailRow>
          <DetailRow label="Addresses">
            <ul className="space-y-0.5">
              {(n.addresses ?? []).map((ip) => (
                <li key={ip} className="flex items-center gap-1 font-mono text-xs">
                  {ip} <CopyButton text={ip} />
                </li>
              ))}
            </ul>
          </DetailRow>
          <DetailRow label="Client">
            {n.os || n.clientVersion ? (
              <span className="flex flex-wrap items-center gap-2">
                <span>
                  {n.os || "unknown OS"}
                  {n.clientVersion && <span className="ml-1.5 font-mono text-xs text-slate-500">{n.clientVersion}</span>}
                </span>
                {updating && (
                  <Badge tone="blue" title="A client update was started; this stays until the machine runs a new version">
                    updating…
                  </Badge>
                )}
                {n.updateAvailable && !updating && <Badge tone="yellow">update available</Badge>}
                {n.updateAvailable && !updating && (
                  <Button className="px-2 py-0.5 text-xs" onClick={() => onAction("update-client")}>
                    Update client…
                  </Button>
                )}
              </span>
            ) : (
              <span className="text-slate-400">not reported yet (the machine has not connected)</span>
            )}
            {clientTooOld(n.clientVersion, minClient) && (
              <p className="mt-1 text-xs text-red-600 dark:text-red-400">
                Older than {minClient}, the oldest client this headscale lets connect. It cannot be updated from here:
                update Tailscale on the machine itself.
              </p>
            )}
          </DetailRow>
          {device?.distro?.name && (
            <DetailRow label="Distribution">
              {[device.distro.name, device.distro.version, device.distro.codeName && `(${device.distro.codeName})`].filter(Boolean).join(" ")}
            </DetailRow>
          )}
          {device && <Connectivity device={device} online={n.connectedToControl} />}
          <DetailRow label="Registered">
            {registerLabel[n.registerMethod] ?? "unknown"} · {relativeTime(n.created)}
            {n.createdBy && <span className="text-slate-500"> · by {n.createdBy.loginName || `user ${n.createdBy.id}`}</span>}
            {n.authKeyId && <span className="text-slate-500"> · auth key #{n.authKeyId}</span>}
          </DetailRow>
          <DetailRow label="Last seen">{n.connectedToControl ? "online now" : relativeTime(n.lastSeen)}</DetailRow>
          <DetailRow label="Expiry">
            {n.expiry ? (
              <span title={absoluteTime(n.expiry)}>
                {n.expired ? "expired " : ""}
                {relativeTime(n.expiry)}
              </span>
            ) : (
              "never"
            )}
          </DetailRow>
          <DetailRow label="Machine key">
            <span className="break-all font-mono text-xs">{n.machineKey}</span>
          </DetailRow>
          <DetailRow label="Node key">
            <span className="break-all font-mono text-xs">{n.nodeKey}</span>
          </DetailRow>
          <DetailRow label="Routes">
            <RouteSummary n={n} />
          </DetailRow>
          {attributes.length > 0 && (
            <DetailRow label="Posture attributes">
              <ul className="space-y-0.5 font-mono text-xs">
                {attributes.map(([k, v]) => (
                  <li key={k}>
                    {k} = {v}
                  </li>
                ))}
              </ul>
            </DetailRow>
          )}
        </dl>
      </div>
    </div>
  );
}

/** What the machine found out about its own network, as headscale's /api/v2 reports it. */
function Connectivity({ device, online }: { device: Device; online: boolean }) {
  const c = device.clientConnectivity;
  const regions = Object.entries(c?.latency ?? {}).sort((a, b) => a[1].latencyMs - b[1].latencyMs);
  const supports = c?.clientSupports;
  // A machine that never connected reports none of this.
  const reported = !!c && (c.endpoints.length > 0 || regions.length > 0 || !!supports?.udp || !!supports?.ipv6);
  return (
    <>
      <DetailRow label="Tailscale SSH">
        {device.sshEnabled === null ? (
          <span className="text-slate-400">unknown</span>
        ) : device.sshEnabled ? (
          <>
            <Badge tone="green">on</Badge>
            <span className="ml-2 text-xs text-slate-500">the policy's SSH rules say who may log in</span>
          </>
        ) : (
          <span className="text-slate-500">off</span>
        )}
        {device.blocksIncomingConnections && (
          <p className="mt-1 text-xs text-slate-500">Shields up: the machine takes no connections from the tailnet.</p>
        )}
      </DetailRow>
      <DetailRow label="Connectivity">
        {!reported ? (
          <span className="text-slate-400">
            {online ? "nothing reported yet" : "not reported (the machine has not connected with a client that reports it)"}
          </span>
        ) : (
          <div className="space-y-2">
            {c.endpoints.length > 0 && (
              <div>
                <p className="text-xs text-slate-500">Reachable directly at</p>
                <ul className="font-mono text-xs">
                  {c.endpoints.map((e) => (
                    <li key={e}>{e}</li>
                  ))}
                </ul>
              </div>
            )}
            {regions.length > 0 && (
              <div>
                <p className="text-xs text-slate-500">Relay (DERP) regions, by delay</p>
                <ul className="text-xs">
                  {regions.map(([name, l]) => (
                    <li key={name} className="flex items-center gap-2">
                      <span className="w-14 text-right font-mono">{l.latencyMs.toFixed(l.latencyMs < 10 ? 1 : 0)} ms</span>
                      <span>{name}</span>
                      {l.preferred && <Badge tone="blue">home</Badge>}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <div className="flex flex-wrap gap-1">
              {(
                [
                  ["UDP", supports?.udp],
                  ["IPv6", supports?.ipv6],
                  ["UPnP", supports?.upnp],
                  ["NAT-PMP", supports?.pmp],
                  ["PCP", supports?.pcp],
                  ["hairpinning", supports?.hairPinning ?? false],
                ] as const
              ).map(([label, ok]) => (
                <Badge key={label} tone={ok ? "green" : "gray"} title={ok ? `${label}: available` : `${label}: not available`}>
                  {ok ? "✓" : "–"} {label}
                </Badge>
              ))}
            </div>
            {c.mappingVariesByDestIP && (
              <p className="text-xs text-amber-700 dark:text-amber-400">
                Behind a NAT that changes its port per destination: direct connections are less likely, traffic may go
                through a relay.
              </p>
            )}
          </div>
        )}
      </DetailRow>
    </>
  );
}

function DetailRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <dt className="text-xs font-medium uppercase tracking-wide text-slate-400">{label}</dt>
      <dd className="mt-0.5">{children}</dd>
    </div>
  );
}

function RouteSummary({ n }: { n: Node }) {
  const routes = subnetRoutesOf(n);
  if (routes.advertised.length === 0 && !nodeAdvertisesExit(n) && routes.approved.length === 0) {
    return <span className="text-slate-400">none advertised</span>;
  }
  return (
    <ul className="space-y-1 text-xs">
      {[...new Set([...routes.advertised, ...routes.approved])].sort().map((r) => (
        <li key={r} className="flex items-center gap-2 font-mono">
          {r}
          {(n.servingRoutes ?? []).includes(r) ? (
            <Badge tone="green">serving</Badge>
          ) : routes.approved.includes(r) ? (
            <Badge tone="blue">approved</Badge>
          ) : (
            <Badge tone="yellow">pending</Badge>
          )}
        </li>
      ))}
      {nodeAdvertisesExit(n) && (
        <li className="flex items-center gap-2 font-mono">
          exit node{" "}
          {nodeIsExitNode(n) ? <Badge tone="green">approved</Badge> : <Badge tone="yellow">pending</Badge>}
        </li>
      )}
    </ul>
  );
}

// ---- add device wizard ----

function AddDeviceWizard({
  publicServerUrl,
  deviceApproval,
  onClose,
}: {
  publicServerUrl: string;
  deviceApproval: boolean;
  onClose: () => void;
}) {
  const [tab, setTab] = useState<"key" | "interactive">("key");
  return (
    <Modal title="Add device" onClose={onClose} wide>
      <div className="mb-4 flex gap-1 rounded-md bg-slate-100 p-1 dark:bg-slate-800">
        {(
          [
            ["key", "Auth key (unattended)"],
            ["interactive", "Interactive login"],
          ] as const
        ).map(([value, label]) => (
          <button
            key={value}
            onClick={() => setTab(value)}
            className={`flex-1 rounded-sm px-3 py-1.5 text-sm font-medium ${
              tab === value
                ? "bg-white text-slate-900 shadow-sm dark:bg-slate-700 dark:text-slate-100"
                : "text-slate-500"
            }`}
          >
            {label}
          </button>
        ))}
      </div>
      {tab === "key" ? (
        <AuthKeyFlow publicServerUrl={publicServerUrl} deviceApproval={deviceApproval} onClose={onClose} />
      ) : (
        <InteractiveFlow publicServerUrl={publicServerUrl} onClose={onClose} />
      )}
    </Modal>
  );
}

function AuthKeyFlow({
  publicServerUrl,
  deviceApproval,
  onClose,
}: {
  publicServerUrl: string;
  deviceApproval: boolean;
  onClose: () => void;
}) {
  const { data: users } = useUsers();
  const [userId, setUserId] = useState("");
  const [reusable, setReusable] = useState(false);
  const [ephemeral, setEphemeral] = useState(false);
  const [preapproved, setPreapproved] = useState(false);
  const [hours, setHours] = useState(1);
  const [secret, setSecret] = useState("");
  const create = useCreateAuthKey();
  const toast = useToast();

  if (secret) {
    return (
      <SecretModal
        title="Auth key created"
        secret={secret}
        extraCommand={{
          label: "Run on the device:",
          command: `tailscale up --login-server ${publicServerUrl} --authkey ${secret}`,
        }}
        onClose={onClose}
      />
    );
  }

  const user = (users ?? []).find((u) => u.id === userId);
  return (
    <div className="space-y-3">
      <Field label="User">
        <Select value={userId} onChange={(e) => setUserId(e.target.value)}>
          <option value="">Select a user…</option>
          {(users ?? []).map((u) => (
            <option key={u.id} value={u.id}>
              {userLabel(u)}
            </option>
          ))}
        </Select>
      </Field>
      <div className="flex flex-wrap gap-4">
        <Checkbox checked={reusable} onChange={(e) => setReusable(e.target.checked)} label="Reusable" />
        <Checkbox
          checked={ephemeral}
          onChange={(e) => setEphemeral(e.target.checked)}
          label={
            <>
              Ephemeral <span className="text-xs text-slate-400">(node auto-removed when offline)</span>
            </>
          }
        />
        {deviceApproval && (
          <Checkbox
            checked={preapproved}
            onChange={(e) => setPreapproved(e.target.checked)}
            label={
              <>
                Preapproved <span className="text-xs text-slate-400">(skips device approval)</span>
              </>
            }
          />
        )}
      </div>
      <Field label="Expires in" hint="Headscale requires an expiry for every key.">
        <Select value={hours} onChange={(e) => setHours(Number(e.target.value))}>
          <option value={1}>1 hour (headscale default)</option>
          <option value={8}>8 hours</option>
          <option value={24}>24 hours</option>
          <option value={24 * 7}>7 days</option>
          <option value={24 * 90}>90 days</option>
        </Select>
      </Field>
      <p className="text-xs text-slate-500 dark:text-slate-400">
        For a key that registers tagged machines, or one with a description, use <strong>Keys → Create key</strong>.
      </p>
      {deviceApproval && !preapproved && (
        <p className="text-xs text-amber-700 dark:text-amber-400">
          Device approval is on: a device that joins with this key waits here until you approve it.
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button
          variant="primary"
          disabled={!userId}
          loading={create.isPending}
          onClick={() =>
            create.mutate(
              {
                userId,
                reusable,
                ephemeral,
                preapproved: deviceApproval && preapproved,
                expiry: new Date(Date.now() + hours * 3600_000).toISOString(),
              },
              {
                onSuccess: (res) => setSecret(res.authKey.key ?? ""),
                onError: (e) => toast.error("Key creation failed", errorText(e)),
              },
            )
          }
        >
          Create key
        </Button>
      </div>
      <CliHint
        command={`headscale auth keys create ${user?.name || "<user>"} --expiry ${hours}h${reusable ? " --reusable" : ""}${ephemeral ? " --ephemeral" : ""}${deviceApproval && preapproved ? " --preapproved" : ""}`}
      />
    </div>
  );
}

function InteractiveFlow({ publicServerUrl, onClose }: { publicServerUrl: string; onClose: () => void }) {
  const { data: users } = useUsers();
  const [userId, setUserId] = useState("");
  const [authId, setAuthId] = useState("");
  // What waits under the pasted code, looked up as soon as it looks complete.
  const [waiting, setWaiting] = useState<{ hostname: string; kind: string } | "unknown" | null>(null);
  const register = useRegisterDevice();
  const toast = useToast();

  useEffect(() => {
    setWaiting(null);
    const code = authId.trim();
    if (!/hskey-[A-Za-z]+-[0-9A-Za-z-]{8,}/.test(code)) return;
    let stale = false;
    const timer = setTimeout(() => {
      lookupAuthRequest(code)
        .then((r) => !stale && setWaiting({ hostname: r.hostname, kind: r.kind }))
        .catch(() => !stale && setWaiting("unknown"));
    }, 400);
    return () => {
      stale = true;
      clearTimeout(timer);
    };
  }, [authId]);

  const user = (users ?? []).find((u) => u.id === userId);
  const isSshCheck = waiting !== null && waiting !== "unknown" && waiting.kind !== "registration";
  return (
    <div className="space-y-3">
      <ol className="list-decimal space-y-1.5 pl-5 text-sm text-slate-600 dark:text-slate-300">
        <li>
          On the device, run <Code>{`tailscale up --login-server ${publicServerUrl}`}</Code>
        </li>
        <li>The device shows a registration page with a code — paste the code or the whole URL below.</li>
      </ol>
      <Field label="Registration code or URL">
        <Input
          value={authId}
          onChange={(e) => setAuthId(e.target.value)}
          placeholder="hskey-authreq-… or https://…/register/hskey-authreq-…"
        />
      </Field>
      {waiting === "unknown" && (
        <p className="text-xs text-red-600">
          Headscale knows no waiting request with this code. It may have been answered or timed out — run tailscale
          up again for a new one.
        </p>
      )}
      {waiting !== null && waiting !== "unknown" && !isSshCheck && (
        <p className="text-xs text-emerald-700 dark:text-emerald-400">
          ✓ The machine <strong>{waiting.hostname || "(no hostname)"}</strong> waits to be registered.
        </p>
      )}
      {isSshCheck && (
        <p className="text-xs text-amber-700 dark:text-amber-400">
          This code belongs to an SSH check, not a registration. Answer it on the Registrations page.
        </p>
      )}
      <Field label="Register to user">
        <Select value={userId} onChange={(e) => setUserId(e.target.value)}>
          <option value="">Select a user…</option>
          {(users ?? []).map((u) => (
            <option key={u.id} value={u.id}>
              {userLabel(u)}
            </option>
          ))}
        </Select>
      </Field>
      <div className="flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button
          variant="primary"
          disabled={!userId || !authId.trim() || isSshCheck}
          loading={register.isPending}
          onClick={() =>
            register.mutate(
              { userId, authId: authId.trim() },
              {
                onSuccess: (res) => {
                  toast.success(`Registered ${res.node.name || "device"}`);
                  onClose();
                },
                onError: (e) =>
                  toast.error(
                    "Registration failed",
                    e instanceof ApiError && e.status === 404
                      ? "No waiting request with that code: it was answered already or timed out. Ask the user to run tailscale up again."
                      : errorText(e),
                  ),
              },
            )
          }
        >
          Register device
        </Button>
      </div>
      <CliHint command={`headscale auth register <auth-id> ${user?.name || "<user>"}`} />
    </div>
  );
}
