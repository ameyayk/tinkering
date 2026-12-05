import type { ErrorBody } from "./types";

export const API_BASE = "/api/v1";

/** An error response from the API, with its stable error code. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

/** The request could not reach the server at all. */
export class NetworkError extends Error {
  constructor() {
    super("Can't reach the server. Check your connection and try again.");
    this.name = "NetworkError";
  }
}

export function isApiError(err: unknown, code?: string): err is ApiError {
  return err instanceof ApiError && (code === undefined || err.code === code);
}

interface ClientHooks {
  /** Returns the current access token, if signed in. */
  getToken: () => string | null;
  /** Called when the API rejects the token (expired, revoked, invalid). */
  onUnauthorized: (code: string) => void;
}

let hooks: ClientHooks = { getToken: () => null, onUnauthorized: () => {} };

/** Connects the client to the session. Called once by AuthProvider. */
export function configureClient(h: ClientHooks): void {
  hooks = h;
}

type QueryValue = string | number | string[] | undefined | null;

export interface RequestOptions {
  body?: unknown;
  query?: Record<string, QueryValue>;
  /** ETag of the version being changed (optimistic locking). */
  ifMatch?: string | null;
  /** Send the bearer token. Default true. */
  auth?: boolean;
  signal?: AbortSignal;
}

export interface ApiResponse<T> {
  data: T;
  status: number;
  etag: string | null;
}

function buildQuery(query: Record<string, QueryValue> | undefined): string {
  if (!query) return "";
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === "") continue;
    for (const v of Array.isArray(value) ? value : [value]) params.append(key, String(v));
  }
  const qs = params.toString();
  return qs ? `?${qs}` : "";
}

export async function request<T>(method: string, path: string, opts: RequestOptions = {}): Promise<ApiResponse<T>> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  if (opts.ifMatch) headers["If-Match"] = opts.ifMatch;
  const token = opts.auth === false ? null : hooks.getToken();
  if (token) headers.Authorization = `Bearer ${token}`;

  let res: Response;
  try {
    res = await fetch(API_BASE + path + buildQuery(opts.query), {
      method,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      signal: opts.signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw new NetworkError();
  }

  if (!res.ok) {
    let body: Partial<ErrorBody> = {};
    try {
      body = (await res.json()) as ErrorBody;
    } catch {
      // not JSON: keep the defaults below
    }
    const err = new ApiError(res.status, body.code ?? `HTTP_${res.status}`, body.message ?? res.statusText);
    // A 401 on a signed-in request means the session is over.
    if (res.status === 401 && token) hooks.onUnauthorized(err.code);
    throw err;
  }

  const data = res.status === 204 ? undefined : await res.json();
  return { data: data as T, status: res.status, etag: res.headers.get("ETag") };
}
