// Types mirroring the Head-Control backend API, which passes headscale 0.30's
// own objects through (API /api/headscale/v0). IDs are strings — never parse
// them to numbers.

/** The user that owns a node or key. */
export interface OwnerUser {
  id: string;
  name: string;
  loginName: string;
  displayName: string;
  email: string;
}

/** Who owns a node or key: one user, or tags. Exactly one side is set. */
export interface Owner {
  user: OwnerUser | null;
  tags: string[];
}

export interface UserRef {
  id: string;
  loginName: string;
}

export interface NodeRef {
  id: string;
  name: string;
}

export interface User {
  id: string;
  name: string;
  loginName: string;
  displayName: string;
  email: string;
  profilePicUrl: string;
  provider: "local" | "oidc" | string;
  providerId: string;
  nodeCount: number;
  nodes: NodeRef[];
  created: string;
}

export type KeyState = "valid" | "used" | "expired" | "revoked";

/**
 * A key a machine joins the tailnet with (headscale 0.29: pre-auth key). A
 * key is one user's or for tags. Revoking keeps the record, marked revoked,
 * until headscale removes it (`removal`).
 */
export interface AuthKey {
  id: string;
  key?: string; // full secret ONLY in the create response
  prefix: string;
  description: string;
  owner: Owner;
  createdBy: UserRef | null;
  state: KeyState | string;
  used: boolean;
  firstUsed: string | null;
  reusable: boolean;
  preapproved: boolean;
  ephemeral: boolean;
  expiry: string | null;
  created: string | null;
  revoked: string | null;
  removal: string | null;
}

export type RegisterMethod = "authKey" | "cli" | "oidc" | "";

/**
 * A machine. `name` is its name in the tailnet, `hostname` what it reports
 * about itself. `advertisedRoutes` is what it offers, `enabledRoutes` what is
 * approved, `servingRoutes` what it serves right now.
 */
export interface Node {
  id: string;
  name: string;
  hostname: string;
  fqdn: string;
  owner: Owner;
  addresses: string[];
  connectedToControl: boolean;
  lastSeen: string | null;
  expiry: string | null;
  expired: boolean;
  created: string;
  clientVersion: string;
  updateAvailable: boolean;
  os: string;
  enabledRoutes: string[];
  advertisedRoutes: string[];
  servingRoutes: string[];
  ephemeral: boolean;
  /** Device approval; only matters when headscale asks for it. */
  approved: boolean;
  registerMethod: RegisterMethod | string;
  authKeyId: string | null;
  createdBy: UserRef | null;
  machineKey: string;
  nodeKey: string;
  discoKey: string;
  attributes: Record<string, string>;
  /**
   * Changes when the owner, tags, routes, name, expiry or approval change.
   * Sent back with a write, it makes the write fail (409) when the node
   * changed since it was loaded.
   */
  revision: string;
  /** Checks of headscale the node fails, e.g. a name that is not valid. */
  problems: string[];
}

export interface ApiKey {
  id: string;
  key?: string; // full secret ONLY in the create response
  prefix: string;
  owner: Owner | null;
  state: KeyState | string;
  expiry: string | null;
  created: string | null;
  lastSeen: string | null;
  revoked: string | null;
  removal: string | null;
}

/**
 * What headscale's Tailscale-compatible API (/api/v2) reports about a machine
 * beyond the Node of API v0. `id` is the node's ID.
 */
export interface Device {
  id: string;
  /** Runs Tailscale SSH; null when unknown. */
  sshEnabled: boolean | null;
  /** "Shields up": takes no connections from the tailnet. */
  blocksIncomingConnections: boolean;
  keyExpiryDisabled: boolean;
  distro: { name: string; version: string; codeName: string } | null;
  clientConnectivity: {
    /** Addresses (ip:port) peers can try to reach the machine at directly. */
    endpoints: string[];
    /** Behind a NAT that gives every destination another port. */
    mappingVariesByDestIP: boolean;
    /** Delay to each DERP region, by region name. */
    latency: Record<string, { latencyMs: number; preferred?: boolean }>;
    clientSupports: { hairPinning: boolean | null; ipv6: boolean; pcp: boolean; pmp: boolean; udp: boolean; upnp: boolean };
  } | null;
}

export interface NodeDetails {
  device: Device;
  updateStatus: "updating" | "not-updating" | string;
}

/** When a user was last seen, from /api/v2. */
export interface UserActivity {
  id: string;
  deviceCount: number;
  lastSeen: string | null;
  currentlyConnected: boolean;
}

/** A tag a machine has or the policy in force defines. */
export interface Tag {
  tag: string;
  /** In tagOwners of the policy in force. */
  inPolicy: boolean;
  nodeCount: number;
  nodes: NodeRef[];
}

/**
 * A client of headscale's Tailscale-compatible API: an ID and a secret that
 * a program trades for short-lived tokens with the client's scopes and tags.
 * The secret also joins nodes in place of an auth key. It has no expiry.
 */
export interface OAuthClient {
  /** The client ID; it is also the middle of the secret. */
  id: string;
  key?: string; // full secret ONLY in the create response
  description: string;
  scopes: string[];
  tags: string[];
  createdBy: UserRef | null;
  created: string | null;
  state: "valid" | "revoked" | string;
  revoked: string | null;
  removal: string | null;
}

/** What a machine waits for an answer to, looked up by its auth ID. */
export interface AuthRequest {
  id: string;
  kind: "registration" | "sshCheck" | string;
  hostname: string;
  source: NodeRef | null;
  destination: NodeRef | null;
}

/** What deleting a user removed, or with a dry run what it would remove. */
export interface DeletedUser {
  nodes: NodeRef[];
  authKeyCount: number;
  apiKeyCount: number;
  expect: string;
}

/** A warning of headscale's health check, e.g. a policy file it refused. */
export interface HealthMessage {
  code: string;
  message: string;
  details: Record<string, unknown>;
}

export interface HeadscaleStatus {
  reachable: boolean;
  apiKeyValid: boolean;
  healthy: boolean;
  databaseOk: boolean;
  warnings: HealthMessage[];
  version?: string;
  supported: boolean;
  supportNote?: string;
  deviceApproval: boolean;
  keyId?: string;
  keyExpiry?: string;
  latencyMs: number;
  checkedAt?: string;
  lastError?: string;
}

export interface Meta {
  version: string;
  headscale: HeadscaleStatus;
  headscaleUrl: string;
  publicServerUrl: string;
  /** The oldest Tailscale client this headscale lets connect, e.g. "1.86". */
  minClientVersion?: string;
  basePath: string;
  capabilities: {
    policyFileMounted: boolean;
    extraRecords: boolean;
    extraRecordsWritable: boolean;
    /** headscale runs with node.device_approval: new devices wait for an admin. */
    deviceApproval: boolean;
  };
  /** ID of the API key Head-Control itself uses, as headscale reports it. */
  uiApiKeyId: string;
  uiApiKeyPrefix: string;
  /**
   * Address logins arrived from carrying X-Forwarded-For while TRUSTED_PROXIES
   * is unset — probably an unlisted reverse proxy. Empty when there is none.
   */
  proxyHint?: string;
  /** Configured session limits (SESSION_LIFETIME / SESSION_MAX_LIFETIME). */
  session?: { idleSeconds: number; maxSeconds: number };
}

export interface Overview {
  nodes: { total: number; online: number; expired: number; expiringSoon: number; pendingApproval: number };
  users: number;
  authKeys: { active: number; expiringSoon: number };
  apiKeys: { total: number; expiringSoon: number; uiKeyExpiring: boolean };
  pendingRouteApprovals: number;
  recentAudit: AuditEntry[] | null;
}

export interface AuditEntry {
  id: number;
  time: string;
  action: string;
  targetType?: string;
  targetId?: string;
  targetName?: string;
  summary?: string;
  outcome: "ok" | "error";
  error?: string;
  cli?: string;
}

export interface PolicyState {
  /** The policy in force. In file mode: the last valid file headscale read. */
  policy: string;
  /** Hash of `policy`; sent back as baseHash so a stale save is refused. */
  hash: string;
  updatedAt?: string;
  /** As headscale reports it. */
  mode: "database" | "file";
  /** Where headscale reads the policy file from, in file mode. */
  path?: string;
  writable: boolean;
  fileMounted: boolean;
  fileWritable: boolean;
  /** File mode: the mounted file differs from the policy in force. */
  reloadPending: boolean;
}

export interface PolicySaveResult {
  mode: string;
  updatedAt?: string;
  reloadPending: boolean;
  reloaded: boolean;
  versionId: number;
  warning?: string;
}

/** One problem headscale found in a policy; line and column are 1-based. */
export interface PolicyError {
  message: string;
  line: number | null;
  column: number | null;
}

/** One test of the policy's tests or sshTests that did not hold. */
export interface FailedPolicyTest {
  kind: "acl" | "ssh";
  index: number;
  src: string;
  dst: string;
  user: string | null;
  want: string;
  got: string;
  line: number | null;
  column: number | null;
}

/** The details of a policy_invalid error. Lists are capped; counts are not. */
export interface PolicyInvalidDetails {
  policyErrors: PolicyError[];
  policyErrorCount: number;
  failedTests: FailedPolicyTest[];
  failedTestCount: number;
  testsNotRun: number;
}

export interface PolicyVersion {
  id: number;
  savedAt: string;
  source: "ui" | "external-snapshot";
  mode?: string;
  content?: string;
  hash: string;
  comment?: string;
}

// ---- ACLs Beta structured model ----

export interface PolicyModelRule {
  id: string; // content fingerprint
  action: "accept";
  proto?: string;
  src: string[];
  dst: string[];
  name: string;
  description: string;
  enabled: boolean;
}

/** A grants / ssh / nodeAttrs / tests / sshTests entry, kept as raw JSON. */
export type PolicyElement = Record<string, unknown>;

export interface PolicyAutoApprovers {
  routes: Record<string, string[]>;
  exitNode: string[];
}

/**
 * The derpMap section: changes to the DERP map headscale builds from its
 * configuration. A region that is null is removed; any other is added.
 */
export interface PolicyDerpMap {
  omitDefaultRegions: boolean;
  regions: Record<string, PolicyElement | null>;
}

export interface PolicyModel {
  hash: string;
  mode: PolicyState["mode"];
  writable: boolean;
  reloadPending: boolean;
  updatedAt?: string;
  groups: Record<string, string[]>;
  tagOwners: Record<string, string[]>;
  hosts: Record<string, string>;
  rules: PolicyModelRule[];
  grants: PolicyElement[];
  ssh: PolicyElement[];
  nodeAttrs: PolicyElement[];
  tests: PolicyElement[];
  sshTests: PolicyElement[];
  autoApprovers: PolicyAutoApprovers;
  randomizeClientPort: boolean;
  derpMap?: PolicyDerpMap;
  otherSections: string[];
}

export interface PolicyModelSaveRule {
  action: "accept";
  proto?: string;
  src: string[];
  dst: string[];
  name: string;
  description: string;
  enabled: boolean;
}

export interface PolicyModelSave {
  baseHash: string;
  comment?: string;
  groups: Record<string, string[]>;
  tagOwners: Record<string, string[]>;
  hosts: Record<string, string>;
  rules: PolicyModelSaveRule[];
  grants: PolicyElement[];
  ssh: PolicyElement[];
  nodeAttrs: PolicyElement[];
  tests: PolicyElement[];
  sshTests: PolicyElement[];
  autoApprovers: PolicyAutoApprovers;
  randomizeClientPort: boolean;
  derpMap: PolicyDerpMap;
}

export interface PolicyModelSaveResult extends PolicySaveResult {
  policyChanged: boolean;
}

export interface DnsRecord {
  name: string;
  type: "A" | "AAAA";
  value: string;
}

export interface DnsConfigView {
  magicDns?: boolean;
  baseDomain?: string;
  overrideLocalDns?: boolean;
  nameservers?: { global?: string[]; split?: Record<string, string[]> };
  searchDomains?: string[];
  extraRecords?: DnsRecord[];
  extraRecordsPath?: string;
}

export interface DnsState {
  recordsEnabled: boolean;
  recordsWritable: boolean;
  records?: DnsRecord[];
  recordsHash?: string;
  config?: DnsConfigView;
  configError?: string;
}

export interface Handoff {
  id: number;
  time: string;
  authId: string;
  kind: "register" | "approve" | "reject";
  userName?: string;
  status: "ok" | "failed";
  detail?: string;
}

// The backend's error envelope.
export interface ApiErrorBody {
  error: {
    /** Head-Control's own code, or headscale's (name_taken, policy_invalid, ...). */
    code: string;
    message: string;
    headscaleCode?: string;
    headscaleStatus?: number;
    /** Request fields headscale refused. */
    fields?: { location: string; message: string }[];
    /** headscale's detail object for the code. */
    details?: Record<string, unknown>;
    requestId?: string;
  };
  // 409 conflicts on a node carry the node as it is now:
  node?: Node;
  // DNS conflicts carry the current file state; policy conflicts the current state or model:
  current?: { records: DnsRecord[]; hash: string } | PolicyModel | PolicyState;
}
