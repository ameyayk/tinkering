// One function per operation in API-Specs/api.json.
import { API_BASE, request } from "./client";
import type {
  AgingReport,
  AuthToken,
  CreateTodoRequest,
  Todo,
  TodoPage,
  TodoSort,
  TodoStatus,
  TokenRevocation,
  TokenRevocationPage,
  UpdateTodoRequest,
  User,
  UserPage,
  UserRevocation,
  UserRevocationPage,
} from "./types";

const seg = encodeURIComponent;

export type OAuthProvider = "google" | "github";

/** Where the browser goes to start an OAuth sign-in. The API sends it back
 *  to /auth/callback with the token in the URL fragment. */
export function oauthAuthorizeUrl(provider: OAuthProvider): string {
  const redirect = `${window.location.origin}/auth/callback`;
  return `${API_BASE}/auth/oauth/${provider}/authorize?redirect_uri=${encodeURIComponent(redirect)}`;
}

export interface TodoQuery {
  statuses?: TodoStatus[];
  dueBy?: string; // YYYY-MM-DD
  tz?: string;
  assigneeId?: string;
  sort?: TodoSort;
  limit?: number;
  cursor?: string;
}

export const api = {
  // --- auth and users ---
  adminLogin: (userName: string, password: string) =>
    request<AuthToken>("POST", "/auth/admin/login", { body: { userName, password }, auth: false }).then((r) => r.data),

  me: () => request<User>("GET", "/users/me").then((r) => r.data),

  listUsers: (q: string, limit = 10, cursor?: string, signal?: AbortSignal) =>
    request<UserPage>("GET", "/admin/users", { query: { q, limit, cursor }, signal }).then((r) => r.data),

  // --- todos ---
  listTodos: (q: TodoQuery, signal?: AbortSignal) =>
    request<TodoPage>("GET", "/todos", {
      query: {
        status: q.statuses,
        dueBy: q.dueBy,
        tz: q.dueBy ? q.tz : undefined,
        assigneeId: q.assigneeId,
        sort: q.sort,
        limit: q.limit,
        cursor: q.cursor,
      },
      signal,
    }).then((r) => r.data),

  /** Returns the todo and its ETag, which the edit calls send back. */
  getTodo: (id: string) => request<Todo>("GET", `/todos/${seg(id)}`),

  createTodo: (body: CreateTodoRequest) => request<Todo>("POST", "/todos", { body }).then((r) => r.data),

  updateTodo: (id: string, patch: UpdateTodoRequest, etag: string | null) =>
    request<Todo>("PATCH", `/todos/${seg(id)}`, { body: patch, ifMatch: etag }),

  changeStatus: (id: string, status: TodoStatus, etag: string | null) =>
    request<Todo>("PUT", `/todos/${seg(id)}/status`, { body: { status }, ifMatch: etag }),

  deleteTodo: (id: string) => request<void>("DELETE", `/todos/${seg(id)}`),

  reassignTodo: (id: string, assigneeId: string, etag: string | null) =>
    request<Todo>("PUT", `/admin/todos/${seg(id)}/assignee`, { body: { assigneeId }, ifMatch: etag }),

  // --- reports ---
  agingReport: (userId: string) =>
    request<AgingReport>("GET", "/admin/reports/todo-aging", { query: { userId } }).then((r) => r.data),

  // --- token revocation ---
  revokeToken: (tokenId: string, reason: string) =>
    request<TokenRevocation>("POST", "/admin/revocations/tokens", {
      body: reason ? { tokenId, reason } : { tokenId },
    }).then((r) => ({ entry: r.data, created: r.status === 201 })),

  listTokenRevocations: (cursor?: string) =>
    request<TokenRevocationPage>("GET", "/admin/revocations/tokens", { query: { limit: 100, cursor } }).then((r) => r.data),

  restoreToken: (tokenId: string) => request<void>("DELETE", `/admin/revocations/tokens/${seg(tokenId)}`),

  revokeUser: (userId: string, reason: string) =>
    request<UserRevocation>("PUT", `/admin/revocations/users/${seg(userId)}`, {
      body: reason ? { reason } : undefined,
    }).then((r) => r.data),

  listUserRevocations: (cursor?: string) =>
    request<UserRevocationPage>("GET", "/admin/revocations/users", { query: { limit: 100, cursor } }).then((r) => r.data),

  restoreUser: (userId: string) => request<void>("DELETE", `/admin/revocations/users/${seg(userId)}`),
};
