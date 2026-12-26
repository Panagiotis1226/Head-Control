// Fetch wrapper for the Head-Control backend: base-path aware (via
// <base href>), CSRF header on mutations, unified error envelope.

import type { ApiErrorBody, Node, PolicyInvalidDetails } from "./types";

// The backend rewrites <base href> at startup, so the app works under any
// BASE_PATH. All API URLs are resolved against it.
const apiBase = new URL(".", document.baseURI).pathname.replace(/\/$/, "");

/** The address of an API path, for a link the browser follows itself (a download). */
export const apiUrl = (path: string) => apiBase + path;

let csrfToken = "";
export function setCsrfToken(token: string) {
  csrfToken = token;
}

/** Raised for every non-2xx API response. */
export class ApiError extends Error {
  status: number;
  code: string;
  /** headscale's detail object for the code, when headscale refused. */
  details?: Record<string, unknown>;
  body?: ApiErrorBody;
  /** Seconds until headscale's rate limit lets a request through again. */
  retryAfter?: number;

  constructor(status: number, body: ApiErrorBody | null, fallback: string) {
    super(body?.error?.message || fallback);
    this.status = status;
    this.code = body?.error?.code ?? "unknown";
    this.details = body?.error?.details;
    this.body = body ?? undefined;
  }
}

/** The node a 409 carries when a machine changed since it was loaded. */
export function conflictNode(err: unknown): Node | undefined {
  return err instanceof ApiError && err.status === 409 && err.code === "conflict" ? err.body?.node : undefined;
}

/** The problems and failed tests of a policy headscale refused. */
export function policyInvalid(err: unknown): PolicyInvalidDetails | undefined {
  if (!(err instanceof ApiError) || err.code !== "policy_invalid" || !err.details) return undefined;
  const d = err.details as Partial<PolicyInvalidDetails>;
  return {
    policyErrors: d.policyErrors ?? [],
    policyErrorCount: d.policyErrorCount ?? d.policyErrors?.length ?? 0,
    failedTests: d.failedTests ?? [],
    failedTestCount: d.failedTestCount ?? d.failedTests?.length ?? 0,
    testsNotRun: d.testsNotRun ?? 0,
  };
}

/** True when the UI session is gone (needs re-login). */
export function isSessionExpired(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401 && err.code === "unauthenticated";
}

type Listener = () => void;
const sessionExpiredListeners: Listener[] = [];
export function onSessionExpired(fn: Listener) {
  sessionExpiredListeners.push(fn);
}

export async function api<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  // A file is sent as it is; everything else as JSON.
  const isFile = body instanceof Blob;
  const headers: Record<string, string> = {};
  if (body !== undefined) headers["Content-Type"] = isFile ? "application/octet-stream" : "application/json";
  if (method !== "GET" && method !== "HEAD") headers["X-CSRF-Token"] = csrfToken;

  let resp: Response;
  try {
    resp = await fetch(apiBase + path, {
      method,
      headers,
      body: body === undefined ? undefined : isFile ? body : JSON.stringify(body),
      credentials: "same-origin",
    });
  } catch (e) {
    throw new ApiError(0, null, "cannot reach the Head-Control server — is it running?");
  }

  if (resp.ok) {
    if (resp.status === 204) return undefined as T;
    return (await resp.json()) as T;
  }

  let parsed: ApiErrorBody | null = null;
  try {
    parsed = (await resp.json()) as ApiErrorBody;
  } catch {
    // Non-JSON body (misconfigured proxy etc.) — fall through with fallback text.
  }
  const err = new ApiError(
    resp.status,
    parsed,
    `unexpected ${resp.status} response from the server — check your reverse proxy configuration`,
  );
  const retryAfter = Number(resp.headers.get("Retry-After"));
  if (resp.status === 429 && Number.isFinite(retryAfter) && retryAfter > 0) err.retryAfter = retryAfter;
  if (isSessionExpired(err)) sessionExpiredListeners.forEach((fn) => fn());
  throw err;
}

export const get = <T>(path: string) => api<T>("GET", path);
export const post = <T>(path: string, body?: unknown) => api<T>("POST", path, body);
export const put = <T>(path: string, body?: unknown) => api<T>("PUT", path, body);
export const patch = <T>(path: string, body?: unknown) => api<T>("PATCH", path, body);
export const del = <T>(path: string) => api<T>("DELETE", path);

/**
 * An id as one URL path segment. Ids come from headscale; encoded, one can
 * never name another path or carry a query string.
 */
export const seg = (id: string | number | undefined) => encodeURIComponent(String(id ?? ""));
