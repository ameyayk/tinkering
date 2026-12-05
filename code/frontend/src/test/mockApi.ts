import { vi } from "vitest";
import type { Todo, User } from "../api/types";

export interface RecordedRequest {
  method: string;
  path: string; // without /api/v1
  query: URLSearchParams;
  headers: Headers;
  body: unknown;
}

export interface MockReply {
  status?: number;
  body?: unknown;
  headers?: Record<string, string>;
}

type Route = MockReply | ((req: RecordedRequest) => MockReply);

/** Replaces fetch with a fake API. Keys are "METHOD /path". Returns the
 *  list of requests made, for assertions. Unknown routes answer 404. */
export function mockApi(routes: Record<string, Route>): RecordedRequest[] {
  const calls: RecordedRequest[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = new URL(input, "http://localhost");
      const req: RecordedRequest = {
        method: init.method ?? "GET",
        path: url.pathname.replace(/^\/api\/v1/, ""),
        query: url.searchParams,
        headers: new Headers(init.headers),
        body: typeof init.body === "string" ? JSON.parse(init.body) : undefined,
      };
      calls.push(req);
      const route = routes[`${req.method} ${req.path}`];
      const reply: MockReply = !route
        ? { status: 404, body: { code: "NOT_FOUND", message: `no mock for ${req.method} ${req.path}` } }
        : typeof route === "function"
          ? route(req)
          : route;
      const status = reply.status ?? 200;
      return new Response(status === 204 ? null : JSON.stringify(reply.body ?? {}), {
        status,
        headers: { "Content-Type": "application/json", ...reply.headers },
      });
    }),
  );
  return calls;
}

export const alice: User = {
  id: "11111111-1111-4111-8111-111111111111",
  email: "alice@example.com",
  userName: "alice",
  role: "USER",
  createdAt: "2026-12-01T10:00:00Z",
};

export const admin: User = {
  id: "00000000-0000-0000-0000-000000000001",
  email: "admin@todo.local",
  userName: "admin",
  role: "ADMIN",
  createdAt: "2026-12-01T10:00:00Z",
};

export function makeTodo(over: Partial<Todo> = {}): Todo {
  const who = { id: alice.id, userName: alice.userName, email: alice.email };
  return {
    id: "22222222-2222-4222-8222-222222222222",
    title: "Write the report",
    summary: "Quarterly numbers",
    status: "CREATED",
    assignee: who,
    createdBy: who,
    dueBy: null,
    createdAt: "2026-12-04T09:00:00Z",
    updatedAt: "2026-12-04T09:00:00Z",
    ...over,
  };
}

/** Puts a signed-in session in sessionStorage, as after a real sign-in. */
export function storeSession(token = "tok-1", tokenId = "33333333-3333-4333-8333-333333333333") {
  sessionStorage.setItem("todo.session", JSON.stringify({ accessToken: token, tokenId, expiresAt: Date.now() + 600_000 }));
}
