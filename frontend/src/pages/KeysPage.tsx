// Keys: auth keys (filters, notes, create/revoke), API keys (create/revoke
// with self-lockout guard, guided rotation checklist) and OAuth clients (in
// OAuthClientsTab.tsx). Headscale 0.30 revokes keys instead of deleting them:
// a revoked key stops working at once and its record stays listed, marked
// revoked, until headscale removes it.

import { useMemo, useState } from "react";
import { ApiError } from "../api/client";
import {
  useApiKeys,
  useAuthKeys,
  useCreateApiKey,
  useCreateAuthKey,
  useMeta,
  useRevokeApiKey,
  useRevokeAuthKey,
  useSetKeyLabel,
  useUsers,
} from "../api/queries";
import type { ApiKey, AuthKey } from "../api/types";
import { PageHeader } from "../components/Layout";
import {
  CapabilityNotice,
  CliHint,
  Code,
  ConfirmDialog,
  CopyButton,
  RemovalNote,
  SecretModal,
  StateBadge,
  errorText,
} from "../components/common";
import { Badge, Button, Card, Checkbox, EmptyState, Field, Input, Modal, RowMenu, Select, Table, Td, Th, useToast } from "../components/ui";
import { DAY, absoluteTime, expiresWithin, ownerLabel, relativeTime, userLabel } from "../lib/format";
import { mayStopIn032 } from "../lib/keys";
import { OAuthClientsTab } from "./OAuthClientsTab";
import { badTagIn, splitTags } from "./oauthScopes";

/** headscale's limit for an auth key's description. */
const MAX_DESCRIPTION = 50;

/** Marks a key that headscale 0.32 may refuse (see lib/keys.ts). */
function OldKeyBadge() {
  return (
    <span className="mt-0.5 block">
      <Badge
        tone="yellow"
        title="Made before this Head-Control first saw headscale 0.30 and not used since. If an older headscale made it, headscale 0.32 will refuse it unless it is used once before."
      >
        use before 0.32
      </Badge>
    </span>
  );
}

function OldKeyNote({ count, since }: { count: number; since: string | null | undefined }) {
  if (count === 0 || !since) return null;
  return (
    <div className="mt-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs leading-relaxed text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
      <strong>
        {count} key{count === 1 ? "" : "s"} marked “use before 0.32”.
      </strong>{" "}
      Keys made by a headscale older than 0.30 work on 0.30 and 0.31, but headscale 0.32 refuses those that were
      not used once in between. Headscale does not say which keys are old, so this marks every working key made
      before {absoluteTime(since)} (when this Head-Control first reached headscale 0.30) that was not used since.
      For each one you still need: use it once, or make a new key. A key made on headscale 0.30 can be ignored.
    </div>
  );
}

export function KeysPage() {
  const [tab, setTab] = useState<"auth" | "api" | "oauth">("auth");
  return (
    <>
      <PageHeader
        title="Keys"
        subtitle="Auth keys register devices unattended; API keys grant full access to the headscale API; OAuth clients grant limited access."
      />

      <div className="mb-4 flex max-w-md gap-1 rounded-md bg-slate-100 p-1 dark:bg-slate-800">
        {(
          [
            ["auth", "Auth keys"],
            ["api", "API keys"],
            ["oauth", "OAuth clients"],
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

      {tab === "auth" ? (
        <AuthKeysTab />
      ) : tab === "api" ? (
        <ApiKeysTab onOpenOAuth={() => setTab("oauth")} />
      ) : (
        <OAuthClientsTab />
      )}
    </>
  );
}

// ---- auth keys ----

type StateFilter = "working" | "all" | "valid" | "used" | "expired" | "revoked";

type AuthKeyModal =
  | { kind: "create" }
  | { kind: "label"; authKey: AuthKey }
  | { kind: "revoke"; authKey: AuthKey }
  | null;

/** How a key shows without its secret: the part of it headscale still knows. */
const authKeyName = (k: AuthKey) => `hskey-auth-${k.prefix}-…`;

function matchesState(state: string, filter: StateFilter): boolean {
  if (filter === "all") return true;
  if (filter === "working") return state === "valid";
  return state === filter;
}

function AuthKeysTab() {
  const { data, isLoading } = useAuthKeys();
  const { data: users } = useUsers();
  const { data: meta } = useMeta();
  // "" = everyone, "tags" = keys for tags, otherwise a user ID.
  const [ownerFilter, setOwnerFilter] = useState("");
  const [stateFilter, setStateFilter] = useState<StateFilter>("all");
  const [onlyEphemeral, setOnlyEphemeral] = useState(false);
  const [modal, setModal] = useState<AuthKeyModal>(null);

  const revoke = useRevokeAuthKey();
  const toast = useToast();

  const keys = data?.authKeys ?? [];
  const labels = data?.labels ?? {};
  const since = data?.onHeadscale030Since;
  const old = (k: AuthKey) => mayStopIn032({ state: k.state, created: k.created, lastUsed: k.firstUsed }, since);

  const filtered = useMemo(
    () =>
      keys.filter(
        (k) =>
          (!ownerFilter || (ownerFilter === "tags" ? !k.owner.user : k.owner.user?.id === ownerFilter)) &&
          matchesState(k.state, stateFilter) &&
          (!onlyEphemeral || k.ephemeral),
      ),
    [keys, ownerFilter, stateFilter, onlyEphemeral],
  );

  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Select value={ownerFilter} onChange={(e) => setOwnerFilter(e.target.value)}>
          <option value="">All owners</option>
          <option value="tags">Keys for tags</option>
          {(users ?? []).map((u) => (
            <option key={u.id} value={u.id}>
              {userLabel(u)}
            </option>
          ))}
        </Select>
        <Select value={stateFilter} onChange={(e) => setStateFilter(e.target.value as StateFilter)}>
          <option value="all">All states</option>
          <option value="valid">valid</option>
          <option value="used">used</option>
          <option value="expired">expired</option>
          <option value="revoked">revoked</option>
        </Select>
        <Checkbox
          checked={onlyEphemeral}
          onChange={(e) => setOnlyEphemeral(e.target.checked)}
          label="ephemeral"
        />
        <div className="ml-auto">
          <Button variant="primary" onClick={() => setModal({ kind: "create" })}>
            + Create key
          </Button>
        </div>
      </div>

      {isLoading ? (
        <p className="text-sm text-slate-500">Loading auth keys…</p>
      ) : keys.length === 0 ? (
        <EmptyState title="No auth keys">
          <p>Create one to register devices without interactive login.</p>
        </EmptyState>
      ) : (
        <>
          <Table
            head={
              <>
                <Th>Key</Th>
                <Th>Owner</Th>
                <Th>Flags</Th>
                <Th>State</Th>
                <Th>Created</Th>
                <Th>Expires</Th>
                <Th className="w-10" />
              </>
            }
          >
            {filtered.length === 0 ? (
              <tr>
                <Td colSpan={7} className="text-center text-slate-400">
                  No keys match the current filters.
                </Td>
              </tr>
            ) : (
              filtered.map((k) => (
                <AuthKeyRow
                  key={k.id}
                  authKey={k}
                  label={labels[k.id]}
                  old={old(k)}
                  onAction={(kind) => setModal({ kind, authKey: k })}
                />
              ))
            )}
          </Table>
          <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">
            Headscale stores only a hash of each key, so listings show its prefix. A revoked, used or expired key
            stays listed until headscale removes it.
          </p>
          <OldKeyNote count={keys.filter(old).length} since={since} />
        </>
      )}

      {modal?.kind === "create" && (
        <CreateAuthKeyModal
          publicServerUrl={meta?.publicServerUrl ?? ""}
          deviceApproval={meta?.capabilities.deviceApproval ?? false}
          onClose={() => setModal(null)}
        />
      )}
      {modal?.kind === "label" && (
        <EditLabelModal
          authKey={modal.authKey}
          currentLabel={labels[modal.authKey.id] ?? ""}
          onClose={() => setModal(null)}
        />
      )}
      {modal?.kind === "revoke" && (
        <ConfirmDialog
          title="Revoke auth key?"
          danger
          confirmLabel="Revoke key"
          busy={revoke.isPending}
          cli={`headscale auth keys delete ${modal.authKey.id}`}
          message={
            <div className="space-y-2">
              <p>
                Key <Code>{authKeyName(modal.authKey)}</Code> stops accepting registrations immediately. This cannot
                be undone.
              </p>
              <p className="text-xs text-slate-500">
                Nodes that already joined with it stay. The key remains listed as revoked until headscale removes
                its record.
              </p>
            </div>
          }
          onCancel={() => setModal(null)}
          onConfirm={() =>
            revoke.mutate(
              { id: modal.authKey.id },
              {
                onSuccess: () => {
                  toast.success("Auth key revoked");
                  setModal(null);
                },
                onError: (e) => toast.error("Revoke failed", errorText(e)),
              },
            )
          }
        />
      )}
    </>
  );
}

function AuthKeyRow({
  authKey: k,
  label,
  old,
  onAction,
}: {
  authKey: AuthKey;
  label?: string;
  /** headscale 0.32 may refuse it. */
  old: boolean;
  onAction: (kind: "label" | "revoke") => void;
}) {
  const works = k.state === "valid";
  return (
    <tr className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
      <Td>
        <span className={`font-mono text-xs ${works ? "" : "text-slate-400"}`}>{authKeyName(k)}</span>
        {k.description && <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-300">{k.description}</p>}
        {label && (
          <p className="mt-0.5 text-xs text-slate-400" title="Note stored by Head-Control, visible only in this UI">
            ✎ {label}
          </p>
        )}
      </Td>
      <Td>
        {k.owner.user ? (
          userLabel(k.owner.user)
        ) : (
          <span className="flex flex-wrap gap-1">
            {k.owner.tags.map((t) => (
              <Badge key={t} tone="purple">
                {t}
              </Badge>
            ))}
          </span>
        )}
      </Td>
      <Td>
        <span className="flex flex-wrap gap-1">
          {k.reusable && <Badge tone="blue">reusable</Badge>}
          {k.ephemeral && <Badge tone="purple">ephemeral</Badge>}
          {k.preapproved && (
            <Badge tone="green" title="A device that joins with this key skips device approval">
              preapproved
            </Badge>
          )}
          {!k.reusable && !k.ephemeral && !k.preapproved && (
            <span className="text-xs text-slate-400">single-use</span>
          )}
        </span>
      </Td>
      <Td>
        <StateBadge state={k.state} />
        {k.reusable && k.used && works && (
          <span className="block text-[11px] text-slate-400" title={absoluteTime(k.firstUsed)}>
            first used {relativeTime(k.firstUsed)}
          </span>
        )}
        {!works && <RemovalNote removal={k.removal} />}
        {old && <OldKeyBadge />}
      </Td>
      <Td>
        <span className="text-xs text-slate-500">{relativeTime(k.created)}</span>
      </Td>
      <Td>
        <span className="flex items-center gap-1.5">
          <span className="text-xs text-slate-500" title={absoluteTime(k.expiry)}>
            {k.expiry ? relativeTime(k.expiry) : "never"}
          </span>
          {works && expiresWithin(k.expiry, 3 * DAY) && <Badge tone="yellow">expires soon</Badge>}
        </span>
      </Td>
      <Td>
        <RowMenu
          width="w-36"
          items={
            works
              ? ([
                  ["label", "Edit note"],
                  ["revoke", "Revoke…"],
                ] as const)
              : ([["label", "Edit note"]] as const)
          }
          onSelect={onAction}
        />
      </Td>
    </tr>
  );
}

function EditLabelModal({
  authKey,
  currentLabel,
  onClose,
}: {
  authKey: AuthKey;
  currentLabel: string;
  onClose: () => void;
}) {
  const [label, setLabel] = useState(currentLabel);
  const setLabelMut = useSetKeyLabel();
  const toast = useToast();
  return (
    <Modal title="Edit key note" onClose={onClose}>
      <div className="space-y-3">
        <CapabilityNotice level="ui-local">
          Notes are stored by Head-Control and visible only in this UI. A key's description lives in headscale and
          cannot be changed after the key was created — a note can.
        </CapabilityNotice>
        <Field label={<>Note for <Code>{authKeyName(authKey)}</Code></>}>
          <Input
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            placeholder="e.g. rotate before the audit"
            autoFocus
          />
        </Field>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            loading={setLabelMut.isPending}
            onClick={() =>
              setLabelMut.mutate(
                { id: authKey.id, label: label.trim() },
                {
                  onSuccess: () => {
                    toast.success("Note saved");
                    onClose();
                  },
                  onError: (e) => toast.error("Could not save the note", errorText(e)),
                },
              )
            }
          >
            Save note
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function CreateAuthKeyModal({
  publicServerUrl,
  deviceApproval,
  onClose,
}: {
  publicServerUrl: string;
  deviceApproval: boolean;
  onClose: () => void;
}) {
  const { data: users } = useUsers();
  const [ownerKind, setOwnerKind] = useState<"user" | "tags">("user");
  const [userId, setUserId] = useState("");
  const [tags, setTags] = useState("");
  const [reusable, setReusable] = useState(false);
  const [ephemeral, setEphemeral] = useState(false);
  const [preapproved, setPreapproved] = useState(false);
  const [hours, setHours] = useState(1);
  const [description, setDescription] = useState("");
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

  const tagList = splitTags(tags);
  const badTag = badTagIn(tagList);
  const ownerOk = ownerKind === "user" ? !!userId : tagList.length > 0 && !badTag;
  const user = (users ?? []).find((u) => u.id === userId);
  const cliOwner = ownerKind === "user" ? user?.name || "<user>" : tagList.join(",") || "<tags>";

  return (
    <Modal title="Create auth key" onClose={onClose}>
      <div className="space-y-3">
        <Field label="Nodes that join with this key belong to">
          <div className="flex gap-4">
            <label className="flex cursor-pointer items-center gap-1.5 text-sm">
              <input type="radio" checked={ownerKind === "user"} onChange={() => setOwnerKind("user")} />a user
            </label>
            <label className="flex cursor-pointer items-center gap-1.5 text-sm">
              <input type="radio" checked={ownerKind === "tags"} onChange={() => setOwnerKind("tags")} />
              tags
            </label>
          </div>
        </Field>
        {ownerKind === "user" ? (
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
        ) : (
          <Field
            label="Tags"
            hint="Comma-separated, e.g. tag:server,tag:ci. Each tag must be in tagOwners of the policy. Tagged nodes belong to no user."
          >
            <Input value={tags} onChange={(e) => setTags(e.target.value)} placeholder="tag:server" autoFocus />
          </Field>
        )}
        {ownerKind === "tags" && badTag && (
          <p className="text-xs text-red-600">
            <Code>{badTag}</Code> is not a tag: tags start with <Code>tag:</Code> and are lowercase.
          </p>
        )}
        <div className="flex flex-wrap gap-4">
          <Checkbox
            checked={reusable}
            onChange={(e) => setReusable(e.target.checked)}
            label="Reusable"
          />
          <Checkbox
            checked={ephemeral}
            onChange={(e) => setEphemeral(e.target.checked)}
            label={
              <>
                Ephemeral{" "}
                <span className="text-xs text-slate-400">(node auto-removed when offline)</span>
              </>
            }
          />
          {deviceApproval && (
            <Checkbox
              checked={preapproved}
              onChange={(e) => setPreapproved(e.target.checked)}
              label={
                <>
                  Preapproved{" "}
                  <span className="text-xs text-slate-400">(devices skip device approval)</span>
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
            <option value={24 * 365}>1 year</option>
          </Select>
        </Field>
        <Field
          label="Description (optional)"
          hint={`What the key is for. Stored in headscale, shown by its CLI too; at most ${MAX_DESCRIPTION} characters and fixed once the key exists.`}
        >
          <Input
            value={description}
            maxLength={MAX_DESCRIPTION}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="e.g. CI runners"
          />
        </Field>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={!ownerOk}
            loading={create.isPending}
            onClick={() =>
              create.mutate(
                {
                  ...(ownerKind === "user" ? { userId } : { tags: tagList }),
                  description: description.trim() || undefined,
                  reusable,
                  ephemeral,
                  preapproved: deviceApproval && preapproved,
                  expiry: new Date(Date.now() + hours * 3600_000).toISOString(),
                },
                {
                  onSuccess: (res) => {
                    toast.success("Auth key created");
                    setSecret(res.authKey.key ?? "");
                  },
                  onError: (e) => {
                    const refused = e instanceof ApiError && e.code === "tags_not_permitted";
                    toast.error(
                      "Key creation failed",
                      refused
                        ? `The policy does not define ${((e.details?.tags as string[] | undefined) ?? tagList).join(", ")} in tagOwners. Add it there first.`
                        : errorText(e),
                    );
                  },
                },
              )
            }
          >
            Create key
          </Button>
        </div>
        <CliHint
          command={`headscale auth keys create ${cliOwner} --expiry ${hours}h${reusable ? " --reusable" : ""}${ephemeral ? " --ephemeral" : ""}${deviceApproval && preapproved ? " --preapproved" : ""}`}
        />
      </div>
    </Modal>
  );
}

// ---- API keys ----

type ApiKeyModal =
  | { kind: "create" }
  | { kind: "revoke"; key: ApiKey }
  | { kind: "revoke-lockout"; key: ApiKey }
  | null;

function ApiKeysTab({ onOpenOAuth }: { onOpenOAuth: () => void }) {
  const { data, isLoading } = useApiKeys();
  const [modal, setModal] = useState<ApiKeyModal>(null);
  const revoke = useRevokeApiKey();
  const toast = useToast();

  const keys = data?.apiKeys ?? [];
  // The key in use is recognised by the ID headscale reports for it.
  const uiKeyId = data?.uiApiKeyId ?? "";
  const since = data?.onHeadscale030Since;
  // The key this UI uses is in use by definition; headscale writes "last
  // seen" at most once a minute, so its time can lag behind.
  const old = (k: ApiKey) =>
    k.id !== uiKeyId && mayStopIn032({ state: k.state, created: k.created, lastUsed: k.lastSeen }, since);

  const doRevoke = (key: ApiKey, confirmSelfLockout: boolean) =>
    revoke.mutate(
      { id: key.id, confirmSelfLockout: confirmSelfLockout || undefined },
      {
        onSuccess: () => {
          toast.success(`Revoked ${key.prefix}`);
          setModal(null);
        },
        onError: (e) => {
          if (e instanceof ApiError && e.status === 409 && e.code === "self_lockout") {
            setModal({ kind: "revoke-lockout", key });
            return;
          }
          toast.error("Revoke failed", errorText(e));
        },
      },
    );

  return (
    <>
      <div className="mb-4 flex justify-end">
        <Button variant="primary" onClick={() => setModal({ kind: "create" })}>
          + Create key
        </Button>
      </div>

      {isLoading ? (
        <p className="text-sm text-slate-500">Loading API keys…</p>
      ) : keys.length === 0 ? (
        <EmptyState title="No API keys">
          <p>
            Unexpected — Head-Control itself authenticates with an API key. Create one for
            automation or rotation.
          </p>
        </EmptyState>
      ) : (
        <Table
          head={
            <>
              <Th>Prefix</Th>
              <Th>State</Th>
              <Th>Created</Th>
              <Th>Expires</Th>
              <Th>Last seen</Th>
              <Th className="w-24" />
            </>
          }
        >
          {keys.map((k) => {
            const works = k.state === "valid";
            return (
              <tr key={k.id} className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
                <Td>
                  <span className="flex items-center gap-1.5">
                    <span className={`font-mono text-xs ${works ? "" : "text-slate-400"}`}>{k.prefix}</span>
                    <CopyButton text={k.prefix} />
                    {k.id === uiKeyId && <Badge tone="blue">used by this UI</Badge>}
                  </span>
                  {k.owner && <span className="block text-xs text-slate-400">owner: {ownerLabel(k.owner)}</span>}
                </Td>
                <Td>
                  <StateBadge state={k.state} />
                  {!works && <RemovalNote removal={k.removal} />}
                  {old(k) && <OldKeyBadge />}
                </Td>
                <Td>
                  <span className="text-xs text-slate-500">{relativeTime(k.created)}</span>
                </Td>
                <Td>
                  <span className="flex items-center gap-1.5">
                    <span className="text-xs text-slate-500" title={absoluteTime(k.expiry)}>
                      {k.expiry ? relativeTime(k.expiry) : "never"}
                    </span>
                    {works && expiresWithin(k.expiry, 14 * DAY) && <Badge tone="yellow">expires soon</Badge>}
                  </span>
                </Td>
                <Td>
                  <span className="text-xs text-slate-500" title={absoluteTime(k.lastSeen)}>
                    {k.lastSeen ? relativeTime(k.lastSeen) : "never"}
                  </span>
                </Td>
                <Td>
                  {works && (
                    <span className="flex justify-end">
                      <Button
                        variant="ghost"
                        className="text-red-600 dark:text-red-400"
                        onClick={() => setModal({ kind: "revoke", key: k })}
                      >
                        Revoke
                      </Button>
                    </span>
                  )}
                </Td>
              </tr>
            );
          })}
        </Table>
      )}
      <OldKeyNote count={keys.filter(old).length} since={since} />

      <Card title="Rotate a key" className="mt-6">
        <ol className="list-decimal space-y-3 pl-5 text-sm text-slate-600 dark:text-slate-300">
          <li>
            Create a new key.{" "}
            <Button className="ml-1" onClick={() => setModal({ kind: "create" })}>
              + Create key
            </Button>
          </li>
          <li>
            Update every consumer with the new secret.
            <div className="mt-1.5 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
              Rotating the key this UI uses? Update <Code>HEADSCALE_API_KEY</Code> in the container
              environment and restart Head-Control <strong>before</strong> step 3 — revoking the old
              key first locks the UI out.
            </div>
          </li>
          <li>Revoke the old key from the table above.</li>
        </ol>
        <div className="mt-4">
          <p className="text-xs text-slate-500 dark:text-slate-400">
            API keys have no scopes — every key has full access. For a program that should do less, make an{" "}
            <button className="text-indigo-600 hover:underline dark:text-indigo-400" onClick={onOpenOAuth}>
              OAuth client
            </button>{" "}
            with only the scopes it needs.
          </p>
        </div>
      </Card>

      {modal?.kind === "create" && <CreateApiKeyModal onClose={() => setModal(null)} />}
      {modal?.kind === "revoke" && (
        <ConfirmDialog
          title={`Revoke ${modal.key.prefix}?`}
          danger
          confirmLabel="Revoke key"
          busy={revoke.isPending}
          cli={`headscale api keys delete ${modal.key.id}`}
          message={
            <p>
              Headscale refuses the key from its next request on, and this cannot be undone. Any automation still
              using it will start failing. The key stays listed as revoked until headscale removes its record.
            </p>
          }
          onCancel={() => setModal(null)}
          onConfirm={() => doRevoke(modal.key, false)}
        />
      )}
      {modal?.kind === "revoke-lockout" && (
        <ConfirmDialog
          title="Revoke the UI's own key?"
          danger
          confirmLabel="Revoke anyway"
          typeToConfirm={modal.key.prefix}
          busy={revoke.isPending}
          cli={`headscale api keys delete ${modal.key.id}`}
          message={
            <p>
              This is the key <strong>Head-Control itself</strong> uses to talk to headscale — the
              UI will break until <Code>HEADSCALE_API_KEY</Code> is updated and the container
              restarts.
            </p>
          }
          onCancel={() => setModal(null)}
          onConfirm={() => doRevoke(modal.key, true)}
        />
      )}
    </>
  );
}

function CreateApiKeyModal({ onClose }: { onClose: () => void }) {
  const [preset, setPreset] = useState("90");
  const [customAt, setCustomAt] = useState("");
  const [ownerId, setOwnerId] = useState("");
  const [secret, setSecret] = useState("");
  const { data: users } = useUsers();
  const create = useCreateApiKey();
  const toast = useToast();
  const owner = (users ?? []).find((u) => u.id === ownerId);

  if (secret) {
    return (
      <SecretModal
        title="API key created"
        secret={secret}
        description="Use for automation or to rotate the key this UI uses (update HEADSCALE_API_KEY and restart the container)."
        onClose={onClose}
      />
    );
  }

  const expiry =
    preset === "custom"
      ? customAt
        ? new Date(customAt).toISOString()
        : undefined
      : new Date(Date.now() + Number(preset) * DAY).toISOString();

  return (
    <Modal title="Create API key" onClose={onClose}>
      <div className="space-y-3">
        <Field label="Expires in" hint="Headscale requires an expiry for every key.">
          <Select value={preset} onChange={(e) => setPreset(e.target.value)} className="w-full">
            <option value="30">30 days</option>
            <option value="90">90 days (headscale default)</option>
            <option value="180">180 days</option>
            <option value="custom">Custom date…</option>
          </Select>
        </Field>
        {preset === "custom" && (
          <Field label="Expiry date">
            <Input
              type="datetime-local"
              value={customAt}
              onChange={(e) => setCustomAt(e.target.value)}
              min={new Date(Date.now() + 60_000).toISOString().slice(0, 16)}
            />
          </Field>
        )}
        <Field
          label="Owner (optional)"
          hint="Only a record of whose key this is. An owner does not limit the key — every API key may do everything — but headscale deletes the key when that user is deleted."
        >
          <Select value={ownerId} onChange={(e) => setOwnerId(e.target.value)} className="w-full">
            <option value="">No owner</option>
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
            disabled={preset === "custom" && !customAt}
            loading={create.isPending}
            onClick={() =>
              create.mutate(
                { expiry, userId: ownerId || undefined },
                {
                  onSuccess: (res) => {
                    toast.success("API key created");
                    setSecret(res.apiKey.key ?? "");
                  },
                  onError: (e) => toast.error("Key creation failed", errorText(e)),
                },
              )
            }
          >
            Create key
          </Button>
        </div>
        <CliHint
          command={`headscale api keys create --expiry ${preset === "custom" ? "<date or duration>" : `${preset}d`}${owner ? ` --user ${owner.name || owner.id}` : ""}`}
        />
      </div>
    </Modal>
  );
}
