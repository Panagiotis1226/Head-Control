// TanStack Query hooks for every backend resource. Polling intervals follow
// the plan: nodes 15s, users/keys/policy 60s, meta 30s; all pause when the
// tab is hidden and refetch on focus (TanStack defaults + refetchInterval).

import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationOptions,
} from "@tanstack/react-query";
import { del, get, patch, post, put, seg } from "./client";
import type {
  ApiKey,
  AuditEntry,
  AuthKey,
  AuthRequest,
  DeletedUser,
  Device,
  DnsRecord,
  DnsState,
  Handoff,
  Meta,
  Node,
  NodeDetails,
  OAuthClient,
  Overview,
  PolicySaveResult,
  PolicyModel,
  PolicyModelSave,
  PolicyModelSaveResult,
  PolicyState,
  PolicyVersion,
  Tag,
  User,
  UserActivity,
} from "./types";

// Note: refetchIntervalInBackground defaults to false in TanStack Query, so
// all polling below pauses automatically while the tab is hidden.

// ---- meta / overview ----

export const useMeta = () =>
  useQuery({
    queryKey: ["meta"],
    queryFn: () => get<Meta>("/api/meta"),
    refetchInterval: 30_000,
    staleTime: 10_000,
  });

export const useOverview = () =>
  useQuery({
    queryKey: ["overview"],
    queryFn: () => get<Overview>("/api/overview"),
    refetchInterval: 30_000,
  });

// ---- nodes ----

export const useNodes = () =>
  useQuery({
    queryKey: ["nodes"],
    queryFn: async () => (await get<{ nodes: Node[] }>("/api/hs/nodes")).nodes,
    refetchInterval: 15_000,
  });

export const useNode = (id: string | undefined) =>
  useQuery({
    queryKey: ["node", id],
    queryFn: async () => (await get<{ node: Node }>(`/api/hs/nodes/${seg(id)}`)).node,
    enabled: !!id,
  });

// ---- users ----

export const useUsers = () =>
  useQuery({
    queryKey: ["users"],
    queryFn: async () => (await get<{ users: User[] }>("/api/hs/users")).users,
    refetchInterval: 60_000,
  });

// ---- keys ----

export const useAuthKeys = () =>
  useQuery({
    queryKey: ["authkeys"],
    queryFn: () =>
      get<{ authKeys: AuthKey[]; labels: Record<string, string> | null; onHeadscale030Since: string | null }>(
        "/api/hs/authkeys",
      ),
    refetchInterval: 60_000,
  });

export const useApiKeys = () =>
  useQuery({
    queryKey: ["apikeys"],
    queryFn: () =>
      get<{ apiKeys: ApiKey[]; uiApiKeyId: string; uiApiKeyPrefix: string; onHeadscale030Since: string | null }>(
        "/api/hs/apikeys",
      ),
    refetchInterval: 60_000,
  });

// What only headscale's /api/v2 reports. These are extras: a page works
// without them, so failures are not retried and not shown as errors.

/** Per machine: Tailscale SSH, distribution, endpoints, DERP latency. */
export const useDevices = () =>
  useQuery({
    queryKey: ["devices"],
    queryFn: async () => (await get<{ devices: Device[] }>("/api/hs/devices")).devices,
    refetchInterval: 60_000,
    retry: false,
  });

/** One machine's detail and whether a client update is going on; polled faster while one is. */
export const useNodeDetails = (id: string | undefined) =>
  useQuery({
    queryKey: ["node-details", id],
    queryFn: () => get<NodeDetails>(`/api/hs/nodes/${seg(id)}/details`),
    enabled: !!id,
    retry: false,
    refetchInterval: (q) => (q.state.data?.updateStatus === "updating" ? 5_000 : 30_000),
  });

/** When each user was last seen. */
export const useUserActivity = () =>
  useQuery({
    queryKey: ["user-activity"],
    queryFn: async () => (await get<{ users: UserActivity[] }>("/api/hs/users/activity")).users,
    refetchInterval: 60_000,
    retry: false,
  });

/** The configuration headscale runs with: YAML, every key with its documentation. */
export const useHeadscaleConfig = () =>
  useQuery({
    queryKey: ["headscale-config"],
    queryFn: () => get<{ yaml: string }>("/api/hs/config"),
    // It only changes when headscale restarts.
    staleTime: 60_000,
  });

/** Every tag a machine has or the policy in force defines, with its machines. */
export const useTags = (enabled = true) =>
  useQuery({
    queryKey: ["tags"],
    queryFn: async () => (await get<{ tags: Tag[] }>("/api/hs/tags")).tags,
    enabled,
  });

/** OAuth clients, and the scopes this headscale knows (for the create form). */
export const useOAuthClients = () =>
  useQuery({
    queryKey: ["oauthclients"],
    queryFn: () => get<{ oauthClients: OAuthClient[]; scopes: string[] }>("/api/hs/oauthclients"),
    refetchInterval: 60_000,
  });

// ---- policy ----

export const usePolicy = (enabled = true) =>
  useQuery({
    queryKey: ["policy"],
    queryFn: () => get<PolicyState>("/api/policy"),
    refetchInterval: 60_000,
    enabled,
  });

export const usePolicyVersions = () =>
  useQuery({
    queryKey: ["policy-versions"],
    queryFn: async () =>
      (await get<{ versions: PolicyVersion[] }>("/api/policy/versions")).versions,
  });

export const getPolicyVersion = async (id: number) =>
  (await get<{ version: PolicyVersion }>(`/api/policy/versions/${seg(id)}`)).version;

/** Structured view for the ACLs Beta editor. */
export const usePolicyModel = () =>
  useQuery({
    queryKey: ["policy-model"],
    queryFn: () => get<PolicyModel>("/api/policy/model"),
    refetchInterval: 60_000,
  });

// ---- dns ----

export const useDns = () =>
  useQuery({
    queryKey: ["dns"],
    queryFn: () => get<DnsState>("/api/dns"),
    refetchInterval: 60_000,
  });

// ---- audit / handoffs ----

export const useAudit = (params: { action?: string; outcome?: string; sinceHours?: number; limit?: number } = {}) =>
  useQuery({
    queryKey: ["audit", params],
    queryFn: async () => {
      const q = new URLSearchParams();
      if (params.action) q.set("action", params.action);
      if (params.outcome) q.set("outcome", params.outcome);
      if (params.sinceHours) q.set("sinceHours", String(params.sinceHours));
      if (params.limit) q.set("limit", String(params.limit));
      const qs = q.toString();
      return (await get<{ entries: AuditEntry[] }>(`/api/audit${qs ? "?" + qs : ""}`)).entries;
    },
  });

export const useHandoffs = () =>
  useQuery({
    queryKey: ["handoffs"],
    queryFn: async () => (await get<{ handoffs: Handoff[] }>("/api/handoffs")).handoffs,
    refetchInterval: 60_000,
  });

// ---- mutations ----

/** Invalidate one or more query keys after a mutation settles. */
function useInvalidating<TData, TVariables>(
  keys: string[][],
  fn: (vars: TVariables) => Promise<TData>,
  options?: Omit<UseMutationOptions<TData, Error, TVariables>, "mutationFn">,
) {
  const qc = useQueryClient();
  return useMutation<TData, Error, TVariables>({
    mutationFn: fn,
    ...options,
    onSettled: (...args) => {
      keys.forEach((k) => qc.invalidateQueries({ queryKey: k }));
      options?.onSettled?.(...args);
    },
  });
}

// Users
export const useCreateUser = () =>
  useInvalidating(
    [["users"], ["overview"]],
    (v: { name: string; displayName?: string; email?: string }) =>
      post<{ user: User }>("/api/hs/users", v),
  );

/** Changes the fields that are sent; "" clears display name or email. */
export const useUpdateUser = () =>
  useInvalidating(
    [["users"], ["nodes"], ["authkeys"]],
    (v: { id: string; name?: string; displayName?: string; email?: string }) => {
      const { id, ...fields } = v;
      return patch<{ user: User }>(`/api/hs/users/${seg(id)}`, fields);
    },
  );

/** What deleting the user would remove; nothing is removed. */
export const previewDeleteUser = async (id: string, withNodes: boolean) =>
  (await del<{ deleted: DeletedUser }>(`/api/hs/users/${seg(id)}?dryRun=true${withNodes ? "&withNodes=true" : ""}`))
    .deleted;

/**
 * Deletes a user. `expect` comes from previewDeleteUser: the delete is refused
 * when a node or key of the user came or went since that preview.
 */
export const useDeleteUser = () =>
  useInvalidating(
    [["users"], ["nodes"], ["authkeys"], ["apikeys"], ["overview"]],
    (v: { id: string; withNodes: boolean; expect?: string }) => {
      const q = new URLSearchParams();
      if (v.withNodes) q.set("withNodes", "true");
      if (v.expect) q.set("expect", v.expect);
      const qs = q.toString();
      return del<{ deleted: DeletedUser }>(`/api/hs/users/${seg(v.id)}${qs ? "?" + qs : ""}`);
    },
  );

// Nodes. Every write carries the revision of the node as it was shown; a
// node that changed since answers 409 with the fresh node (see conflictNode).
export const useRenameNode = () =>
  useInvalidating([["nodes"]], (v: { id: string; newName: string; revision?: string }) =>
    post<{ node: Node }>(`/api/hs/nodes/${seg(v.id)}/rename`, { newName: v.newName, revision: v.revision }),
  );

export const useSetTags = () =>
  useInvalidating([["nodes"]], (v: { id: string; tags: string[]; revision?: string }) =>
    post<{ node: Node }>(`/api/hs/nodes/${seg(v.id)}/tags`, { tags: v.tags, revision: v.revision }),
  );

export const useExpireNode = () =>
  useInvalidating(
    [["nodes"], ["overview"]],
    (v: { id: string; mode: "now" | "at" | "never"; expiry?: string; revision?: string }) =>
      post<{ node: Node }>(`/api/hs/nodes/${seg(v.id)}/expire`, { mode: v.mode, expiry: v.expiry, revision: v.revision }),
  );

export const useDeleteNode = () =>
  useInvalidating([["nodes"], ["users"], ["overview"]], (v: { id: string; revision?: string }) =>
    del<{ ok: boolean }>(
      `/api/hs/nodes/${seg(v.id)}${v.revision ? "?revision=" + encodeURIComponent(v.revision) : ""}`,
    ),
  );

export const useSetRoutes = () =>
  useInvalidating(
    [["nodes"], ["overview"]],
    (v: { id: string; approve: string[]; revoke: string[]; revision?: string }) =>
      post<{ node: Node }>(`/api/hs/nodes/${seg(v.id)}/routes`, {
        approve: v.approve,
        revoke: v.revoke,
        revision: v.revision,
      }),
  );

/** Device approval: let a waiting device in, or take its approval back. */
export const useSetApproval = () =>
  useInvalidating([["nodes"], ["overview"]], (v: { id: string; approved: boolean; revision?: string }) =>
    post<{ node: Node }>(`/api/hs/nodes/${seg(v.id)}/approval`, { approved: v.approved, revision: v.revision }),
  );

/** Asks the machine to update its Tailscale client; answers once it started. */
export const useUpdateClient = () =>
  useInvalidating([["nodes"], ["node-details"]], (v: { id: string }) => post<{ node: Node }>(`/api/hs/nodes/${seg(v.id)}/update-client`));

export const useBackfillIps = () =>
  useInvalidating([["nodes"]], () =>
    post<{ changes: string[]; confirmed: boolean }>("/api/hs/nodes/backfillips?confirmed=true"),
  );

/** Test tool: a registration of a made-up machine, to register afterwards. */
export const useDebugCreateNode = () =>
  useInvalidating([], (v: { hostname: string; routes?: string[] }) =>
    post<{ request: AuthRequest }>("/api/hs/debug/node", v),
  );

// Registration
/** What waits under an auth ID: a registration or an SSH check. */
export const lookupAuthRequest = async (authId: string) =>
  (await post<{ request: AuthRequest }>("/api/hs/auth/lookup", { authId })).request;

export const useRegisterDevice = () =>
  useInvalidating([["nodes"], ["users"], ["handoffs"], ["overview"]], (v: { userId: string; authId: string }) =>
    post<{ node: Node }>("/api/hs/register", v),
  );

export const useAuthDecision = () =>
  useInvalidating([["handoffs"]], (v: { authId: string; kind: "approve" | "reject" }) =>
    post<{ ok: boolean }>(`/api/hs/auth/${v.kind}`, { authId: v.authId }),
  );

// Auth keys
export const useCreateAuthKey = () =>
  useInvalidating(
    [["authkeys"], ["overview"]],
    (v: {
      /** Exactly one of userId and tags. */
      userId?: string;
      tags?: string[];
      description?: string;
      reusable: boolean;
      ephemeral: boolean;
      preapproved: boolean;
      expiry?: string;
    }) => post<{ authKey: AuthKey }>("/api/hs/authkeys", v),
  );

/** Stops the key from working at once; the record stays, marked revoked. */
export const useRevokeAuthKey = () =>
  useInvalidating([["authkeys"], ["overview"]], (v: { id: string }) =>
    del<{ ok: boolean }>(`/api/hs/authkeys/${seg(v.id)}`),
  );

export const useSetKeyLabel = () =>
  useInvalidating([["authkeys"]], (v: { id: string; label: string }) =>
    put<{ ok: boolean }>(`/api/keylabels/${seg(v.id)}`, { label: v.label }),
  );

// API keys
export const useCreateApiKey = () =>
  useInvalidating([["apikeys"], ["overview"]], (v: { expiry?: string; userId?: string }) =>
    post<{ apiKey: ApiKey }>("/api/hs/apikeys", v),
  );

/** headscale refuses the key from its next request on; the record stays. */
export const useRevokeApiKey = () =>
  useInvalidating([["apikeys"], ["overview"]], (v: { id: string; confirmSelfLockout?: boolean }) =>
    del<{ ok: boolean }>(
      `/api/hs/apikeys/${seg(v.id)}${v.confirmSelfLockout ? "?confirmSelfLockout=true" : ""}`,
    ),
  );

// OAuth clients
export const useCreateOAuthClient = () =>
  useInvalidating([["oauthclients"]], (v: { description?: string; scopes: string[]; tags?: string[] }) =>
    post<{ oauthClient: OAuthClient }>("/api/hs/oauthclients", v),
  );

/** Stops the client and every token it minted; keys and nodes made with it stay. */
export const useRevokeOAuthClient = () =>
  useInvalidating([["oauthclients"]], (v: { id: string }) =>
    del<{ ok: boolean }>(`/api/hs/oauthclients/${seg(v.id)}`),
  );

// Policy
export const checkPolicy = (policy: string) =>
  post<{ valid: boolean }>("/api/policy/check", { policy });

export const useSavePolicy = () =>
  useInvalidating([["policy"], ["policy-model"], ["policy-versions"]], (v: { policy: string; comment?: string; baseHash?: string }) =>
    put<PolicySaveResult>("/api/policy", v),
  );

export const useSavePolicyModel = () =>
  useInvalidating([["policy"], ["policy-model"], ["policy-versions"]], (v: PolicyModelSave) =>
    put<PolicyModelSaveResult>("/api/policy/model", v),
  );

/**
 * Asks headscale to read its policy again. In file mode this puts a file
 * changed by hand in force, or says why headscale refuses it (policy_invalid).
 */
export const useReloadPolicy = () =>
  useInvalidating([["policy"], ["policy-model"], ["policy-versions"], ["meta"]], () =>
    post<PolicyState>("/api/policy/reload"),
  );

// Sessions
/** Ends every login session on every device, including this one. */
export const useLogoutEverywhere = () =>
  useInvalidating([], () => post<{ ok: boolean }>("/api/auth/logout-all"));

// DNS
export const useSaveDnsRecords = () =>
  useInvalidating([["dns"]], (v: { records: DnsRecord[]; expectedHash: string; force?: boolean }) =>
    put<{ records: DnsRecord[]; hash: string }>("/api/dns/records", v),
  );

// Audit
export const usePurgeAudit = () =>
  useInvalidating([["audit"], ["overview"]], () => post<{ ok: boolean }>("/api/audit/purge"));
