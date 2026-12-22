// What belongs to one user: its machines, its auth keys and the API keys
// that record it as owner. Headscale deletes all three with the user.

import { Link } from "react-router-dom";
import { useApiKeys, useAuthKeys, useNodes } from "../api/queries";
import type { User } from "../api/types";
import { CopyButton, RemovalNote, StateBadge } from "../components/common";
import { Badge, Button, OnlineDot } from "../components/ui";
import { absoluteTime, relativeTime, userLabel } from "../lib/format";

function Section({ title, count, action, children }: { title: string; count: number; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="mt-6">
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
          {title} <span className="font-normal text-slate-400">{count}</span>
        </h3>
        {action}
      </div>
      {children}
    </section>
  );
}

const linkClass = "text-xs text-indigo-600 hover:underline dark:text-indigo-400";
const listClass = "divide-y divide-slate-100 rounded-md border border-slate-200 text-sm dark:divide-slate-800 dark:border-slate-700";
const none = (text: string) => <p className="text-xs text-slate-400">{text}</p>;

export function UserDetail({
  user: u,
  isOidc,
  onClose,
  onEdit,
  onDelete,
}: {
  user: User;
  isOidc: boolean;
  onClose: () => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const { data: nodes } = useNodes();
  const { data: authKeyData } = useAuthKeys();
  const { data: apiKeyData } = useApiKeys();

  const machines = (nodes ?? []).filter((n) => n.owner.user?.id === u.id);
  // Keys that work first; the rest stay listed until headscale removes them.
  const working = <T extends { state: string }>(a: T, b: T) => Number(b.state === "valid") - Number(a.state === "valid");
  const authKeys = (authKeyData?.authKeys ?? []).filter((k) => k.owner.user?.id === u.id).sort(working);
  const apiKeys = (apiKeyData?.apiKeys ?? []).filter((k) => k.owner?.user?.id === u.id).sort(working);
  const machinesLink = `/machines?user=${encodeURIComponent(userLabel(u))}`;

  return (
    <div className="fixed inset-0 z-40 flex justify-end bg-black/30" onClick={onClose}>
      <div
        className="h-full w-full max-w-lg overflow-y-auto bg-white p-5 shadow-xl dark:bg-slate-900"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-label={`User ${userLabel(u)}`}
      >
        <div className="mb-4 flex items-start justify-between">
          <div>
            <h2 className="flex items-center gap-2 text-lg font-semibold">
              {userLabel(u)}
              {isOidc ? <Badge tone="blue">OIDC</Badge> : <Badge tone="gray">Local</Badge>}
            </h2>
            {u.displayName && u.displayName !== u.name && <p className="text-sm text-slate-500">{u.displayName}</p>}
            <p className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-slate-500">
              <span className="flex items-center gap-1">
                ID <span className="font-mono">{u.id}</span> <CopyButton text={u.id} />
              </span>
              {u.email && <span>{u.email}</span>}
              <span title={absoluteTime(u.created)}>created {relativeTime(u.created)}</span>
            </p>
          </div>
          <button onClick={onClose} aria-label="Close" className="rounded-sm p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800">
            ✕
          </button>
        </div>

        <div className="flex flex-wrap gap-2">
          {!isOidc && <Button onClick={onEdit}>Edit</Button>}
          <Button variant="danger" onClick={onDelete}>
            Delete…
          </Button>
        </div>

        <Section
          title="Machines"
          count={machines.length}
          action={
            machines.length > 0 && (
              <Link to={machinesLink} className={linkClass} title="Select them there to expire or approve several at once">
                Open on the Machines page →
              </Link>
            )
          }
        >
          {machines.length === 0 ? (
            none("No machines. Tagged machines belong to no user, also those this user registered.")
          ) : (
            <ul className={listClass}>
              {machines.map((n) => (
                <li key={n.id} className="flex items-center gap-2 px-3 py-1.5">
                  <OnlineDot online={n.connectedToControl} />
                  <Link to={`/machines/${n.id}`} className="min-w-0 flex-1 truncate font-medium hover:underline">
                    {n.name || n.hostname}
                  </Link>
                  {n.expired && <Badge tone="red">Expired</Badge>}
                  {!n.approved && <Badge tone="yellow">Awaiting approval</Badge>}
                  <span className="shrink-0 text-xs text-slate-500">
                    {n.connectedToControl ? "online" : relativeTime(n.lastSeen)}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Section>

        <Section
          title="Auth keys"
          count={authKeys.length}
          action={
            <Link to="/keys" className={linkClass}>
              Keys page →
            </Link>
          }
        >
          {authKeys.length === 0 ? (
            none("No auth keys for this user.")
          ) : (
            <ul className={listClass}>
              {authKeys.map((k) => (
                <li key={k.id} className="flex items-start gap-2 px-3 py-1.5">
                  <span className="min-w-0 flex-1">
                    <span className={`font-mono text-xs ${k.state === "valid" ? "" : "text-slate-400"}`}>hskey-auth-{k.prefix}-…</span>
                    {k.description && <span className="block truncate text-xs text-slate-500">{k.description}</span>}
                  </span>
                  <span className="shrink-0 text-right">
                    <StateBadge state={k.state} />
                    {k.state === "valid" ? (
                      <span className="block text-[11px] text-slate-400" title={absoluteTime(k.expiry)}>
                        {k.expiry ? `expires ${relativeTime(k.expiry)}` : "no expiry"}
                      </span>
                    ) : (
                      <RemovalNote removal={k.removal} />
                    )}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Section>

        <Section title="API keys recorded as this user's" count={apiKeys.length}>
          {apiKeys.length === 0 ? (
            none("None. An API key can name a user as its owner when it is created.")
          ) : (
            <ul className={listClass}>
              {apiKeys.map((k) => (
                <li key={k.id} className="flex items-start gap-2 px-3 py-1.5">
                  <span className={`min-w-0 flex-1 font-mono text-xs ${k.state === "valid" ? "" : "text-slate-400"}`}>{k.prefix}</span>
                  <span className="shrink-0 text-right">
                    <StateBadge state={k.state} />
                    {k.state === "valid" ? (
                      <span className="block text-[11px] text-slate-400" title={absoluteTime(k.lastSeen)}>
                        {k.lastSeen ? `last seen ${relativeTime(k.lastSeen)}` : "never used"}
                      </span>
                    ) : (
                      <RemovalNote removal={k.removal} />
                    )}
                  </span>
                </li>
              ))}
            </ul>
          )}
          {apiKeys.some((k) => k.state === "valid") && (
            <p className="mt-1.5 text-xs text-slate-500 dark:text-slate-400">
              The owner is only a record: each of these keys may do everything the API allows.
            </p>
          )}
        </Section>

        <p className="mt-6 text-xs text-slate-500 dark:text-slate-400">
          Deleting the user deletes its auth keys and these API keys with it. Headscale refuses the delete while the
          user still has machines, unless they are deleted along.
        </p>
      </div>
    </div>
  );
}
