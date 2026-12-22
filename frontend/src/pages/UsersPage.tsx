// Users: table with avatars, provider badges and machine counts, plus
// create / edit / delete flows with policy-awareness warnings. Deleting shows
// what headscale would remove before anything is removed. A click on a user
// opens what belongs to it: machines, auth keys, API keys (UserDetail.tsx).

import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { ApiError } from "../api/client";
import {
  previewDeleteUser,
  useCreateUser,
  useDeleteUser,
  usePolicy,
  useUpdateUser,
  useUserActivity,
  useUsers,
} from "../api/queries";
import type { DeletedUser, NodeRef, User, UserActivity } from "../api/types";
import { PageHeader } from "../components/Layout";
import {
  CapabilityNotice,
  CliHint,
  Code,
  CopyButton,
  errorText,
} from "../components/common";
import {
  Badge,
  Button,
  Checkbox,
  EmptyState,
  Field,
  Input,
  Modal,
  OnlineDot,
  RowMenu,
  Table,
  Td,
  Th,
  useToast,
} from "../components/ui";
import { absoluteTime, relativeTime, userLabel } from "../lib/format";
import { userNameError } from "../lib/userName";
import { UserDetail } from "./UserDetail";

const isValidUsername = (name: string) => userNameError(name) === null;

const isOidcUser = (u: User) => u.provider === "oidc";

export function UsersPage() {
  const { data: users, isLoading } = useUsers();
  // When each user was last seen (from headscale's /api/v2); absent when it does not answer.
  const { data: activityList } = useUserActivity();
  const activity = new Map((activityList ?? []).map((a) => [a.id, a]));
  const navigate = useNavigate();
  const [modal, setModal] = useState<
    | { kind: "create" }
    | { kind: "edit"; user: User }
    | { kind: "delete"; user: User }
    | null
  >(null);
  // The user whose drawer is open, by ID so the drawer follows fresh data.
  const [detailId, setDetailId] = useState<string | null>(null);
  const detail = (users ?? []).find((u) => u.id === detailId);
  // Profile pictures come from addresses the identity provider passes on, so
  // they load only when asked for, per browser.
  const [pictures, setPictures] = useState(readShowPictures);
  const anyPicture = (users ?? []).some((u) => !!u.profilePicUrl);
  const togglePictures = (on: boolean) => {
    setPictures(on);
    try {
      localStorage.setItem(PICTURES_KEY, on ? "1" : "0");
    } catch {
      // Without storage the choice lasts until the page is left.
    }
  };

  return (
    <>
      <PageHeader
        title="Users"
        subtitle={
          users ? `${users.length} ${users.length === 1 ? "user" : "users"}` : undefined
        }
        actions={
          <Button variant="primary" onClick={() => setModal({ kind: "create" })}>
            + New user
          </Button>
        }
      />

      {isLoading ? (
        <p className="text-sm text-slate-500">Loading users…</p>
      ) : (users ?? []).length === 0 ? (
        <EmptyState title="No users yet">
          <p>
            Machines belong to users. Create your first user, then register devices to it from the
            Machines page.
          </p>
          <div className="mt-3">
            <Button variant="primary" onClick={() => setModal({ kind: "create" })}>
              + New user
            </Button>
          </div>
        </EmptyState>
      ) : (
        <Table
          head={
            <>
              <Th>User</Th>
              <Th>ID</Th>
              <Th>Email</Th>
              <Th>Provider</Th>
              <Th>Machines</Th>
              <Th>Last seen</Th>
              <Th>Created</Th>
              <Th className="w-10" />
            </>
          }
        >
          {(users ?? []).map((u) => (
            <UserRow
              key={u.id}
              user={u}
              pictures={pictures}
              activity={activity.get(u.id)}
              onOpen={() => setDetailId(u.id)}
              onMachines={() => navigate(`/machines?user=${encodeURIComponent(userLabel(u))}`)}
              onAction={(kind) => setModal({ kind, user: u })}
            />
          ))}
        </Table>
      )}

      {anyPicture && (
        <div className="mt-3 text-xs text-slate-500 dark:text-slate-400">
          <Checkbox
            label="Show profile pictures"
            checked={pictures}
            onChange={(e) => togglePictures(e.target.checked)}
          />
          <p className="mt-1 ml-6">
            A picture is loaded from the address the user's identity provider gives. Whoever runs that
            address sees your IP address and when you open this page. Off, initials are shown.
          </p>
        </div>
      )}

      <div className="mt-6">
        <CapabilityNotice level="impossible">
          Headscale has no user roles, invites, suspend/restore, or SCIM. The closest to suspending a user is
          expiring all their machine keys from the Machines page.
        </CapabilityNotice>
      </div>

      {detail && (
        <UserDetail
          user={detail}
          isOidc={isOidcUser(detail)}
          onClose={() => setDetailId(null)}
          onEdit={() => setModal({ kind: "edit", user: detail })}
          onDelete={() => setModal({ kind: "delete", user: detail })}
        />
      )}
      {modal?.kind === "create" && <CreateUserModal onClose={() => setModal(null)} />}
      {modal?.kind === "edit" && <EditUserModal user={modal.user} onClose={() => setModal(null)} />}
      {modal?.kind === "delete" && <DeleteUserModal user={modal.user} onClose={() => setModal(null)} />}
    </>
  );
}

// ---- row + avatar ----

const PICTURES_KEY = "hc-user-pictures";

function readShowPictures(): boolean {
  try {
    return localStorage.getItem(PICTURES_KEY) === "1";
  } catch {
    return false;
  }
}

function Avatar({ user, pictures }: { user: User; pictures: boolean }) {
  const [broken, setBroken] = useState(false);
  const label = userLabel(user);
  const initials =
    label
      .split(/[\s@._-]+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((part) => part.charAt(0).toUpperCase())
      .join("") || "?";
  if (pictures && user.profilePicUrl && !broken) {
    return (
      <img
        src={user.profilePicUrl}
        alt=""
        referrerPolicy="no-referrer"
        onError={() => setBroken(true)}
        className="h-8 w-8 shrink-0 rounded-full border border-slate-200 object-cover dark:border-slate-700"
      />
    );
  }
  return (
    <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-indigo-100 text-xs font-semibold text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300">
      {initials}
    </span>
  );
}

function UserRow({
  user: u,
  pictures,
  activity,
  onOpen,
  onMachines,
  onAction,
}: {
  user: User;
  pictures: boolean;
  activity?: UserActivity;
  onOpen: () => void;
  onMachines: () => void;
  onAction: (kind: "edit" | "delete") => void;
}) {
  return (
    <tr className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
      <Td>
        <span className="flex items-center gap-2.5">
          <Avatar user={u} pictures={pictures} />
          <span>
            <span className="flex items-center gap-1.5">
              <button
                onClick={onOpen}
                title="Machines and keys of this user"
                className="font-medium text-slate-900 hover:underline dark:text-slate-100"
              >
                {userLabel(u)}
              </button>
              {!u.name && <Badge tone="yellow">unnamed (OIDC)</Badge>}
            </span>
            {u.displayName && u.displayName !== u.name && (
              <span className="block text-xs text-slate-400">{u.displayName}</span>
            )}
          </span>
        </span>
      </Td>
      <Td>
        <span className="flex items-center gap-1 font-mono text-xs text-slate-400">
          {u.id}
          <CopyButton text={u.id} />
        </span>
      </Td>
      <Td>
        {u.email ? (
          <span className="text-xs">{u.email}</span>
        ) : (
          <span className="text-slate-400">—</span>
        )}
      </Td>
      <Td>
        {isOidcUser(u) ? (
          <Badge tone="blue" title={u.providerId}>
            OIDC
          </Badge>
        ) : (
          <Badge tone="gray">Local</Badge>
        )}
      </Td>
      <Td>
        <button
          onClick={onMachines}
          title="Show this user's machines on the Machines page"
          className="text-slate-700 hover:underline dark:text-slate-300"
        >
          {u.nodeCount}
        </button>
      </Td>
      <Td>
        {!activity ? (
          <span className="text-xs text-slate-400">—</span>
        ) : activity.currentlyConnected ? (
          <span className="flex items-center gap-1.5 text-xs text-slate-500">
            <OnlineDot online /> connected
          </span>
        ) : (
          <span className="text-xs text-slate-500" title={absoluteTime(activity.lastSeen)}>
            {activity.lastSeen ? relativeTime(activity.lastSeen) : "never"}
          </span>
        )}
      </Td>
      <Td>
        <span className="text-xs text-slate-500">{relativeTime(u.created)}</span>
      </Td>
      <Td>
        {/* A user that comes from OIDC is changed at the provider; headscale refuses edits. */}
        <RowMenu
          items={
            isOidcUser(u)
              ? ([["delete", "Delete…"]] as const)
              : ([
                  ["edit", "Edit"],
                  ["delete", "Delete…"],
                ] as const)
          }
          onSelect={onAction}
        />
      </Td>
    </tr>
  );
}

// ---- modals ----

function NameValidationError({ name }: { name: string }) {
  const problem = name.length === 0 ? null : userNameError(name);
  if (!problem) return null;
  return <p className="text-xs text-red-600">{problem}</p>;
}

function CreateUserModal({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const create = useCreateUser();
  const toast = useToast();
  const valid = isValidUsername(name);

  return (
    <Modal title="New user" onClose={onClose}>
      <div className="space-y-3">
        <Field
          label="Name"
          hint="Policy files reference users as name@ — use a short, stable name"
        >
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="alice"
            autoFocus
          />
        </Field>
        <NameValidationError name={name} />
        <Field label="Display name (optional)">
          <Input
            value={displayName}
            onChange={(e) => setDisplayName(e.target.value)}
            placeholder="Alice Example"
          />
        </Field>
        <Field label="Email (optional)">
          <Input
            type="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            placeholder="alice@example.com"
          />
        </Field>
        <p className="text-xs text-slate-500 dark:text-slate-400">
          OIDC users are auto-provisioned on first login — manual creation is for CLI and auth-key
          workflows.
        </p>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={!valid}
            loading={create.isPending}
            onClick={() =>
              create.mutate(
                {
                  name,
                  displayName: displayName || undefined,
                  email: email || undefined,
                },
                {
                  onSuccess: () => {
                    toast.success(`Created user ${name}`);
                    onClose();
                  },
                  onError: (e) => toast.error("User creation failed", errorText(e)),
                },
              )
            }
          >
            Create user
          </Button>
        </div>
        <CliHint command={`headscale users create ${name || "<name>"}`} />
      </div>
    </Modal>
  );
}

function EditUserModal({ user, onClose }: { user: User; onClose: () => void }) {
  const [name, setName] = useState(user.name ?? "");
  const [displayName, setDisplayName] = useState(user.displayName ?? "");
  const [email, setEmail] = useState(user.email ?? "");
  const update = useUpdateUser();
  const toast = useToast();
  const { data: policy } = usePolicy();
  const valid = isValidUsername(name);
  const renamed = name !== user.name;
  const policyReferencesUser =
    renamed && !!user.name && !!policy?.policy && policy.policy.includes(`${user.name}@`);

  // Only what changed is sent; headscale leaves the other fields alone.
  const changes: { name?: string; displayName?: string; email?: string } = {};
  if (renamed) changes.name = name;
  if (displayName !== (user.displayName ?? "")) changes.displayName = displayName;
  if (email !== (user.email ?? "")) changes.email = email;
  const changed = Object.keys(changes).length > 0;

  const cli =
    `headscale users set ${user.id}` +
    (changes.name !== undefined ? ` --name ${changes.name || "<name>"}` : "") +
    (changes.displayName !== undefined ? ` --display-name "${changes.displayName}"` : "") +
    (changes.email !== undefined ? ` --email "${changes.email}"` : "");

  return (
    <Modal title={`Edit ${userLabel(user)}`} onClose={onClose}>
      <div className="space-y-3">
        <Field
          label="Name"
          hint="Policy files reference users as name@ — use a short, stable name"
        >
          <Input value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        </Field>
        <NameValidationError name={name} />
        {policyReferencesUser && (
          <div className="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
            {`Your ACL policy references "${user.name}@" — update the policy after renaming or rules may break.`}
          </div>
        )}
        <Field label="Display name" hint="Leave empty to clear it">
          <Input value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="Alice Example" />
        </Field>
        <Field label="Email" hint="Leave empty to clear it">
          <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="alice@example.com" />
        </Field>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={!valid || !changed}
            loading={update.isPending}
            onClick={() =>
              update.mutate(
                { id: user.id, ...changes },
                {
                  onSuccess: (res) => {
                    toast.success(`Saved ${userLabel(res.user)}`);
                    onClose();
                  },
                  onError: (e) => toast.error("Could not save the user", errorText(e)),
                },
              )
            }
          >
            Save
          </Button>
        </div>
        <CliHint command={changed ? cli : `headscale users set ${user.id} --name <name>`} />
      </div>
    </Modal>
  );
}

/**
 * Deleting a user removes its auth keys and API keys with it, and its
 * machines only when asked to. The dialog first asks headscale what would go
 * (a dry run), shows that, and then deletes exactly what was shown: if a
 * machine or key of the user came or went in between, headscale refuses and
 * the dialog shows the new state.
 */
function DeleteUserModal({ user, onClose }: { user: User; onClose: () => void }) {
  const deleteUser = useDeleteUser();
  const toast = useToast();
  const [withNodes, setWithNodes] = useState(false);
  const [plan, setPlan] = useState<DeletedUser | null>(null);
  // Machines that block the delete while "also delete machines" is off.
  const [blocking, setBlocking] = useState<NodeRef[] | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [typed, setTyped] = useState("");
  const label = userLabel(user);

  const load = (includeNodes: boolean) => {
    setPlan(null);
    setBlocking(null);
    setLoadError(null);
    previewDeleteUser(user.id, includeNodes)
      .then(setPlan)
      .catch((e) => {
        if (e instanceof ApiError && e.code === "user_has_nodes") {
          setBlocking((e.details?.nodes as NodeRef[] | undefined) ?? []);
          return;
        }
        setLoadError(errorText(e));
      });
  };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => load(withNodes), [withNodes]);

  const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

  return (
    <Modal title={`Delete ${label}?`} onClose={onClose}>
      <div className="space-y-3 text-sm text-slate-700 dark:text-slate-300">
        {loadError && <p className="text-red-600 dark:text-red-400">{loadError}</p>}
        {!plan && !blocking && !loadError && <p className="text-slate-500">Asking headscale what would be removed…</p>}
        {notice && (
          <div className="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
            {notice}
          </div>
        )}

        {blocking && (
          <div className="space-y-2">
            <p>
              <strong>{label}</strong> still owns {count(blocking.length, "machine", "machines")}. Headscale deletes a
              user only without machines, unless they are deleted with it:
            </p>
            <NodeList nodes={blocking} />
          </div>
        )}

        {plan && (
          <div className="space-y-2">
            <p>This removes, in one step that cannot be undone:</p>
            <ul className="list-disc space-y-0.5 pl-5">
              <li>
                the user <strong>{label}</strong>
              </li>
              <li>{count(plan.authKeyCount, "auth key", "auth keys")} owned by the user</li>
              <li>{count(plan.apiKeyCount, "API key", "API keys")} owned by the user</li>
              {withNodes && <li>{count(plan.nodes.length, "machine", "machines")}, which must register again to return</li>}
            </ul>
            {withNodes && plan.nodes.length > 0 && <NodeList nodes={plan.nodes} />}
            <p className="text-xs text-slate-500">Tagged machines and keys the user only created stay.</p>
          </div>
        )}

        {(blocking || withNodes) && (
          <Checkbox
            checked={withNodes}
            onChange={(e) => {
              setNotice(null);
              setWithNodes(e.target.checked);
            }}
            label="Also delete this user's machines"
          />
        )}

        {plan && (
          <div>
            <p className="mb-1 text-xs text-slate-500">
              Type <Code>{label}</Code> to confirm:
            </p>
            <input
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              className="w-full rounded-md border border-slate-300 px-3 py-1.5 text-sm dark:border-slate-600 dark:bg-slate-800 dark:text-slate-100"
              autoFocus
            />
          </div>
        )}

        <div className="flex justify-end gap-2 pt-1">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="danger"
            disabled={!plan || typed !== label}
            loading={deleteUser.isPending}
            onClick={() =>
              plan &&
              deleteUser.mutate(
                { id: user.id, withNodes, expect: plan.expect },
                {
                  onSuccess: () => {
                    toast.success(`Deleted ${label}`);
                    onClose();
                  },
                  onError: (e) => {
                    if (e instanceof ApiError && (e.code === "user_changed" || e.code === "user_has_nodes")) {
                      // Something of the user came or went since the preview:
                      // nothing was removed. Show what the delete means now.
                      setNotice("A machine or key of this user changed while this dialog was open. Nothing was removed — check the list again.");
                      setTyped("");
                      load(withNodes);
                      return;
                    }
                    toast.error("Delete failed", errorText(e));
                  },
                },
              )
            }
          >
            Delete user
          </Button>
        </div>
        <CliHint command={`headscale users delete ${user.id}${withNodes ? " --with-nodes" : ""}`} />
      </div>
    </Modal>
  );
}

function NodeList({ nodes }: { nodes: NodeRef[] }) {
  return (
    <ul className="max-h-32 overflow-y-auto rounded-sm bg-slate-50 px-3 py-2 font-mono text-xs dark:bg-slate-800">
      {nodes.map((n) => (
        <li key={n.id}>
          {n.name} <span className="text-slate-400">#{n.id}</span>
        </li>
      ))}
    </ul>
  );
}
