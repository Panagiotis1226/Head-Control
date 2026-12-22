// OAuth clients (headscale 0.30): an ID and a secret that a program trades
// for one-hour access tokens limited to the client's scopes and tags. The
// secret also joins tagged nodes in place of an auth key. A client has no
// expiry: it works until it is revoked.

import { useMemo, useState } from "react";
import { ApiError } from "../api/client";
import { useCreateOAuthClient, useMeta, useOAuthClients, useRevokeOAuthClient } from "../api/queries";
import type { OAuthClient } from "../api/types";
import {
  CliHint,
  Code,
  ConfirmDialog,
  CopyButton,
  RemovalNote,
  SecretModal,
  StateBadge,
  errorText,
} from "../components/common";
import { Badge, Button, Checkbox, EmptyState, Field, Input, Modal, Table, Td, Th, useToast } from "../components/ui";
import { absoluteTime, relativeTime } from "../lib/format";
import {
  SCOPE_LABELS,
  badTagIn,
  canJoinNodes,
  chosenScopes,
  joinCommand,
  levelsOf,
  scopeLabel,
  scopeRows,
  scopesNeedingTags,
  splitTags,
  type ScopeLevel,
} from "./oauthScopes";

/** headscale's limit for a client's description. */
const MAX_DESCRIPTION = 50;

type ClientModal = { kind: "create" } | { kind: "revoke"; client: OAuthClient } | null;

export function OAuthClientsTab() {
  const { data, isLoading, error } = useOAuthClients();
  const { data: meta } = useMeta();
  const [showRevoked, setShowRevoked] = useState(true);
  const [modal, setModal] = useState<ClientModal>(null);
  const revoke = useRevokeOAuthClient();
  const toast = useToast();

  const clients = data?.oauthClients ?? [];
  const shown = showRevoked ? clients : clients.filter((c) => c.state === "valid");
  const anyRevoked = clients.some((c) => c.state !== "valid");

  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="max-w-2xl text-sm text-slate-600 dark:text-slate-300">
          For programs that should not hold a full API key. A client trades its ID and secret for one-hour tokens
          that can do only what its scopes allow, and its secret can join tagged nodes in place of an auth key.
        </p>
        <div className="ml-auto flex items-center gap-3">
          {anyRevoked && (
            <Checkbox checked={showRevoked} onChange={(e) => setShowRevoked(e.target.checked)} label="show revoked" />
          )}
          <Button variant="primary" onClick={() => setModal({ kind: "create" })}>
            + Create client
          </Button>
        </div>
      </div>

      {isLoading ? (
        <p className="text-sm text-slate-500">Loading OAuth clients…</p>
      ) : error ? (
        <p className="text-sm text-red-600">Could not load OAuth clients: {errorText(error)}</p>
      ) : clients.length === 0 ? (
        <EmptyState title="No OAuth clients">
          <p>Create one for a CI job that joins nodes, or for a tool that only reads.</p>
        </EmptyState>
      ) : (
        <>
          <Table
            head={
              <>
                <Th>Client</Th>
                <Th>May do</Th>
                <Th>Tags</Th>
                <Th>State</Th>
                <Th>Created</Th>
                <Th className="w-24" />
              </>
            }
          >
            {shown.length === 0 ? (
              <tr>
                <Td colSpan={6} className="text-center text-slate-400">
                  Every client is revoked.
                </Td>
              </tr>
            ) : (
              shown.map((c) => (
                <ClientRow key={c.id} client={c} onRevoke={() => setModal({ kind: "revoke", client: c })} />
              ))
            )}
          </Table>
          <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">
            Headscale stores only a hash of each secret, so a client shows by its ID. A client has no expiry; a
            revoked one stays listed until headscale removes it.
          </p>
        </>
      )}

      {modal?.kind === "create" && (
        <CreateClientModal
          scopes={data?.scopes ?? []}
          publicServerUrl={meta?.publicServerUrl ?? ""}
          deviceApproval={meta?.capabilities.deviceApproval ?? false}
          onClose={() => setModal(null)}
        />
      )}
      {modal?.kind === "revoke" && (
        <ConfirmDialog
          title="Revoke OAuth client?"
          danger
          confirmLabel="Revoke client"
          busy={revoke.isPending}
          cli={`headscale api oauth-clients delete ${modal.client.id}`}
          message={
            <div className="space-y-2">
              <p>
                Client <Code>{modal.client.id}</Code>
                {modal.client.description ? ` (${modal.client.description})` : ""} stops working at once, and so
                does every token it made. This cannot be undone.
              </p>
              <p className="text-xs text-slate-500">
                Auth keys and nodes made with it stay. The client remains listed as revoked until headscale removes
                its record.
              </p>
            </div>
          }
          onCancel={() => setModal(null)}
          onConfirm={() =>
            revoke.mutate(
              { id: modal.client.id },
              {
                onSuccess: () => {
                  toast.success("OAuth client revoked");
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

/** A client's scopes in words: "Auth keys", "Devices (read)". */
function ScopeBadges({ scopes }: { scopes: string[] }) {
  const levels = levelsOf(scopes);
  return (
    <span className="flex flex-wrap gap-1">
      {Object.entries(levels).map(([base, level]) => (
        <Badge
          key={base}
          tone={level === "full" ? (base === "all" ? "red" : "blue") : "gray"}
          title={level === "full" ? base : `${base}:read`}
        >
          {scopeLabel(base)}
          {level === "read" ? " (read)" : ""}
        </Badge>
      ))}
    </span>
  );
}

function ClientRow({ client: c, onRevoke }: { client: OAuthClient; onRevoke: () => void }) {
  const works = c.state === "valid";
  return (
    <tr className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
      <Td>
        <span className="flex items-center gap-1.5">
          <span className={`font-mono text-xs ${works ? "" : "text-slate-400"}`}>{c.id}</span>
          <CopyButton text={c.id} />
        </span>
        {c.description && <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-300">{c.description}</p>}
      </Td>
      <Td>
        <ScopeBadges scopes={c.scopes} />
      </Td>
      <Td>
        {c.tags.length > 0 ? (
          <span className="flex flex-wrap gap-1">
            {c.tags.map((t) => (
              <Badge key={t} tone="purple">
                {t}
              </Badge>
            ))}
          </span>
        ) : (
          <span className="text-xs text-slate-400">—</span>
        )}
      </Td>
      <Td>
        <StateBadge state={c.state} />
        {!works && <RemovalNote removal={c.removal} />}
      </Td>
      <Td>
        <span className="text-xs text-slate-500" title={absoluteTime(c.created)}>
          {relativeTime(c.created)}
        </span>
        {c.createdBy?.loginName && (
          <span className="block text-[11px] text-slate-400">by {c.createdBy.loginName}</span>
        )}
      </Td>
      <Td>
        {works && (
          <span className="flex justify-end">
            <Button variant="ghost" className="text-red-600 dark:text-red-400" onClick={onRevoke}>
              Revoke
            </Button>
          </span>
        )}
      </Td>
    </tr>
  );
}

const PRESETS: { label: string; levels: Record<string, ScopeLevel> }[] = [
  { label: "Join nodes", levels: { auth_keys: "full" } },
  { label: "Read everything", levels: { all: "read" } },
  { label: "Manage devices", levels: { "devices:core": "full", "devices:routes": "full" } },
];

function CreateClientModal({
  scopes,
  publicServerUrl,
  deviceApproval,
  onClose,
}: {
  scopes: string[];
  publicServerUrl: string;
  deviceApproval: boolean;
  onClose: () => void;
}) {
  const rows = useMemo(() => scopeRows(scopes), [scopes]);
  const [levels, setLevels] = useState<Record<string, ScopeLevel>>({});
  const [tags, setTags] = useState("");
  const [description, setDescription] = useState("");
  const [created, setCreated] = useState<OAuthClient | null>(null);
  const create = useCreateOAuthClient();
  const toast = useToast();

  if (created) {
    return (
      <CreatedClientModal
        client={created}
        publicServerUrl={publicServerUrl}
        deviceApproval={deviceApproval}
        onClose={onClose}
      />
    );
  }

  const chosen = chosenScopes(rows, levels);
  const tagList = splitTags(tags);
  const badTag = badTagIn(tagList);
  const needTags = tagList.length === 0 ? scopesNeedingTags(chosen) : [];
  const everything = levels.all === "full";
  const ok = chosen.length > 0 && !badTag && needTags.length === 0;

  const setLevel = (base: string, level: ScopeLevel) => setLevels((l) => ({ ...l, [base]: level }));

  return (
    <Modal title="Create OAuth client" onClose={onClose} wide>
      <div className="space-y-4">
        {/* Not a Field: that is a <label>, and a click anywhere in a label
            presses the first button inside it. */}
        <div role="group" aria-label="What may its tokens do?" className="[&>*+*]:mt-1">
          <p className="text-sm font-medium text-slate-700 dark:text-slate-200">What may its tokens do?</p>
          <div className="mb-2 flex flex-wrap items-center gap-2 text-xs text-slate-500">
            Start from:
            {PRESETS.map((p) => (
              <Button key={p.label} onClick={() => setLevels(p.levels)}>
                {p.label}
              </Button>
            ))}
          </div>
          <div className="divide-y divide-slate-100 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-700">
            {rows.map((row) => {
              const level = levels[row.base] ?? "none";
              const covered = everything && row.base !== "all";
              const info = SCOPE_LABELS[row.base];
              return (
                <div
                  key={row.base}
                  className={`flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-2 ${covered ? "opacity-40" : ""}`}
                >
                  <div className="min-w-0 flex-1 basis-56">
                    <p className="text-sm text-slate-800 dark:text-slate-200">
                      {scopeLabel(row.base)}{" "}
                      {info && <span className="font-mono text-[11px] text-slate-400">{row.base}</span>}
                    </p>
                    {info?.hint && <p className="text-xs text-slate-500 dark:text-slate-400">{info.hint}</p>}
                  </div>
                  <div className="flex shrink-0 gap-3 text-sm">
                    {(
                      [
                        ["none", "No", true],
                        ["read", "Read", row.hasRead],
                        ["full", "Read and write", row.hasFull],
                      ] as const
                    ).map(
                      ([value, label, offered]) =>
                        offered && (
                          <label key={value} className="flex cursor-pointer items-center gap-1.5">
                            <input
                              type="radio"
                              name={`scope-${row.base}`}
                              checked={level === value}
                              disabled={covered}
                              onChange={() => setLevel(row.base, value)}
                            />
                            {label}
                          </label>
                        ),
                    )}
                  </div>
                </div>
              );
            })}
          </div>
          <p className="text-xs text-slate-500 dark:text-slate-400">
            Scopes apply to the whole tailnet: a token that may read devices reads every device.
          </p>
        </div>

        <Field
          label={needTags.length > 0 ? "Tags (required)" : "Tags"}
          hint="Comma-separated, e.g. tag:ci. The tags its tokens may put on auth keys and nodes; each must be in tagOwners of the policy."
        >
          <Input value={tags} onChange={(e) => setTags(e.target.value)} placeholder="tag:ci" />
        </Field>
        {badTag && (
          <p className="text-xs text-red-600">
            <Code>{badTag}</Code> is not a tag: tags start with <Code>tag:</Code> and are lowercase.
          </p>
        )}
        {needTags.length > 0 && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            {needTags.map(scopeLabel).join(" and ")} with write access {needTags.length > 1 ? "make" : "makes"} tagged
            keys and nodes, so headscale wants at least one tag.
          </p>
        )}
        {everything && tagList.length === 0 && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            Everything without tags may put any tag on keys and nodes — this client can do what an API key can,
            except make API keys, register a node to a user and approve SSH checks.
          </p>
        )}

        <Field
          label="Description (optional)"
          hint={`What the client is for. At most ${MAX_DESCRIPTION} characters, fixed once the client exists.`}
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
            disabled={!ok}
            loading={create.isPending}
            onClick={() =>
              create.mutate(
                {
                  description: description.trim() || undefined,
                  scopes: chosen,
                  tags: tagList.length > 0 ? tagList : undefined,
                },
                {
                  onSuccess: (res) => {
                    toast.success("OAuth client created");
                    setCreated(res.oauthClient);
                  },
                  onError: (e) => toast.error("Client creation failed", createErrorText(e, tagList)),
                },
              )
            }
          >
            Create client
          </Button>
        </div>
        <CliHint
          command={`headscale api oauth-clients create ${chosen.join(",") || "<scopes>"}${tagList.length > 0 ? ` --tags ${tagList.join(",")}` : ""}${description.trim() ? ` -d "${description.trim().replace(/"/g, '\\"')}"` : ""}`}
        />
      </div>
    </Modal>
  );
}

/** headscale's refusals of a new client, in the form's words. */
function createErrorText(e: unknown, tags: string[]): string {
  if (!(e instanceof ApiError)) return errorText(e);
  const named = (key: string, fallback: string[]) => ((e.details?.[key] as string[] | undefined) ?? fallback).join(", ");
  switch (e.code) {
    case "tags_not_permitted":
      return `The policy does not define ${named("tags", tags)} in tagOwners. Add it there first.`;
    case "scope_requires_tags":
      return `${named("scopes", [])} needs at least one tag.`;
    case "invalid_scope":
      return `This headscale does not know the scope ${named("scopes", [])}.`;
  }
  return errorText(e);
}

/** The secret, once, with the two ways to use it. */
function CreatedClientModal({
  client,
  publicServerUrl,
  deviceApproval,
  onClose,
}: {
  client: OAuthClient;
  publicServerUrl: string;
  deviceApproval: boolean;
  onClose: () => void;
}) {
  const [keep, setKeep] = useState(false);
  const [preapproved, setPreapproved] = useState(false);
  const secret = client.key ?? "";
  const base = publicServerUrl.replace(/\/+$/, "");
  const join = canJoinNodes(client.scopes)
    ? joinCommand(secret, publicServerUrl, client.tags, { keep, preapproved: deviceApproval && preapproved })
    : "";
  const tokenCommand = `curl -d "client_id=${client.id}" -d "client_secret=${secret}" ${base}/api/v2/oauth/token`;

  return (
    <SecretModal
      title="OAuth client created"
      secret={secret}
      description={
        <>
          Client ID <Code>{client.id}</Code>. The client has no expiry — it works until you revoke it.
        </>
      }
      onClose={onClose}
    >
      <div>
        <p className="mb-1 text-xs font-medium text-slate-500">Get a token (valid for one hour):</p>
        <div className="flex items-start gap-2">
          <Code block>{tokenCommand}</Code>
          <CopyButton text={tokenCommand} />
        </div>
        <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
          Send the token as <Code>Authorization: Bearer …</Code> to headscale's API.
        </p>
      </div>
      {join && (
        <div>
          <p className="mb-1 text-xs font-medium text-slate-500">Or join a node with the secret, in place of an auth key:</p>
          <div className="flex items-start gap-2">
            <Code block>{join}</Code>
            <CopyButton text={join} />
          </div>
          <div className="mt-2 flex flex-wrap gap-4">
            <Checkbox
              checked={keep}
              onChange={(e) => setKeep(e.target.checked)}
              label={
                <>
                  Keep the node when it goes offline{" "}
                  <span className="text-xs text-slate-400">(otherwise it is ephemeral)</span>
                </>
              }
            />
            {deviceApproval && (
              <Checkbox
                checked={preapproved}
                onChange={(e) => setPreapproved(e.target.checked)}
                label="Skip device approval"
              />
            )}
          </div>
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            The prefix is <Code>tskey-client-</Code> on purpose, and <Code>baseURL</Code> must stay: without it the
            Tailscale client sends the secret to Tailscale's servers.
            {client.tags.length === 0 && " Replace <tags> with the tags the node should get."}
          </p>
        </div>
      )}
    </SecretModal>
  );
}
