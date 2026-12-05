import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { App } from "./App";
import { AuthProvider } from "./auth/AuthContext";
import { admin, alice, makeTodo, mockApi, storeSession } from "./test/mockApi";

function renderApp(path = "/") {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  );
}

beforeEach(() => sessionStorage.clear());

describe("App", () => {
  it("sends signed-out visitors to the login page", async () => {
    mockApi({});
    renderApp("/");
    expect(await screen.findByRole("link", { name: "Continue with Google" })).toHaveAttribute(
      "href",
      expect.stringContaining("/api/v1/auth/oauth/google/authorize?redirect_uri="),
    );
  });

  it("shows a user their todos and no admin links", async () => {
    storeSession();
    mockApi({
      "GET /users/me": { body: alice },
      "GET /todos": { body: { items: [makeTodo()], nextCursor: null } },
    });
    renderApp("/");
    expect(await screen.findByRole("link", { name: "Write the report" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "My todos" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Reports" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Sessions" })).not.toBeInTheDocument();
  });

  it("does not render admin pages for a user", async () => {
    storeSession();
    const calls = mockApi({ "GET /users/me": { body: alice } });
    renderApp("/admin/sessions");
    expect(await screen.findByRole("heading", { name: "No access" })).toBeInTheDocument();
    expect(calls.some((c) => c.path.startsWith("/admin"))).toBe(false);
  });

  it("shows admin links to an admin", async () => {
    storeSession();
    mockApi({
      "GET /users/me": { body: admin },
      "GET /todos": { body: { items: [], nextCursor: null } },
    });
    renderApp("/");
    expect(await screen.findByRole("link", { name: "Reports" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sessions" })).toBeInTheDocument();
  });

  it("sends status filters and the time zone with dueBy", async () => {
    storeSession();
    const calls = mockApi({
      "GET /users/me": { body: alice },
      "GET /todos": { body: { items: [], nextCursor: null } },
    });
    renderApp("/?status=BLOCKED&status=DONE&dueBy=2026-12-31");
    await screen.findByText("No todos match these filters.");
    const list = calls.filter((c) => c.path === "/todos").at(-1)!;
    expect(list.query.getAll("status")).toEqual(["BLOCKED", "DONE"]);
    expect(list.query.get("dueBy")).toBe("2026-12-31");
    expect(list.query.get("tz")).toBeTruthy();
    expect(list.query.has("assigneeId")).toBe(false);
  });

  it("creates a todo for a user without an assignee", async () => {
    storeSession();
    const calls = mockApi({
      "GET /users/me": { body: alice },
      "GET /todos": { body: { items: [], nextCursor: null } },
      "POST /todos": { status: 201, body: makeTodo({ title: "Buy milk" }) },
    });
    renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "New todo" }));
    expect(screen.queryByText("Assign to")).not.toBeInTheDocument();
    await user.type(screen.getByLabelText("Title"), "Buy milk");
    await user.click(screen.getByRole("button", { name: "Create todo" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ title: "Buy milk" });
  });

  it("signs out with a message when the session is revoked", async () => {
    storeSession();
    mockApi({
      "GET /users/me": { body: alice },
      "GET /todos": { status: 401, body: { code: "TOKEN_REVOKED", message: "token revoked" } },
    });
    renderApp("/");
    expect(await screen.findByText("An administrator ended your session. Please sign in again.")).toBeInTheDocument();
    expect(sessionStorage.getItem("todo.session")).toBeNull();
  });
});

describe("todo detail", () => {
  it("offers only allowed transitions and sends If-Match", async () => {
    storeSession();
    const todo = makeTodo({ status: "BLOCKED" });
    const calls = mockApi({
      "GET /users/me": { body: alice },
      [`GET /todos/${todo.id}`]: { body: todo, headers: { ETag: '"3"' } },
      [`PUT /todos/${todo.id}/status`]: { body: { ...todo, status: "IN_PROGRESS" }, headers: { ETag: '"4"' } },
    });
    renderApp(`/todos/${todo.id}`);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unblock" }));
    expect(screen.queryByRole("button", { name: "Mark blocked" })).toBeInTheDocument(); // now IN_PROGRESS
    const put = calls.find((c) => c.method === "PUT")!;
    expect(put.headers.get("If-Match")).toBe('"3"');
    expect(put.body).toEqual({ status: "IN_PROGRESS" });
    expect(screen.queryByRole("heading", { name: "Reassign" })).not.toBeInTheDocument();
  });

  it("reloads and explains when someone else changed the todo", async () => {
    storeSession();
    const todo = makeTodo();
    let version = 1;
    mockApi({
      "GET /users/me": { body: alice },
      [`GET /todos/${todo.id}`]: () => ({ body: { ...todo, title: version > 1 ? "Changed elsewhere" : todo.title }, headers: { ETag: `"${version}"` } }),
      [`PUT /todos/${todo.id}/status`]: () => {
        version = 2;
        return { status: 412, body: { code: "STALE_VERSION", message: "stale" } };
      },
    });
    renderApp(`/todos/${todo.id}`);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Mark done" }));
    expect(await screen.findByRole("heading", { name: "Changed elsewhere" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Someone else changed this todo");
  });

  it("shows not found for another user's todo", async () => {
    storeSession();
    mockApi({ "GET /users/me": { body: alice } });
    renderApp("/todos/99999999-9999-4999-8999-999999999999");
    expect(await screen.findByRole("heading", { name: "Todo not found" })).toBeInTheDocument();
  });
});
