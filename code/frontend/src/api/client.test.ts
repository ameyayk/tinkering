import { beforeEach, describe, expect, it, vi } from "vitest";
import { mockApi } from "../test/mockApi";
import { ApiError, NetworkError, configureClient, request } from "./client";

describe("request", () => {
  const onUnauthorized = vi.fn();

  beforeEach(() => {
    onUnauthorized.mockReset();
    configureClient({ getToken: () => "tok", onUnauthorized });
  });

  it("sends the bearer token, repeated query values and If-Match", async () => {
    const calls = mockApi({ "PUT /todos/x/status": { body: { ok: true }, headers: { ETag: '"4"' } } });
    const res = await request("PUT", "/todos/x/status", {
      body: { status: "DONE" },
      query: { status: ["A", "B"], empty: "", none: undefined },
      ifMatch: '"3"',
    });
    const req = calls[0]!;
    expect(req.headers.get("Authorization")).toBe("Bearer tok");
    expect(req.headers.get("If-Match")).toBe('"3"');
    expect(req.query.getAll("status")).toEqual(["A", "B"]);
    expect(req.query.has("empty")).toBe(false);
    expect(req.body).toEqual({ status: "DONE" });
    expect(res.etag).toBe('"4"');
  });

  it("turns error bodies into ApiError", async () => {
    mockApi({ "GET /todos": { status: 409, body: { code: "INVALID_STATUS_TRANSITION", message: "nope" } } });
    const err = await request("GET", "/todos").catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 409, code: "INVALID_STATUS_TRANSITION", message: "nope" });
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("ends the session on a 401 for a signed-in request", async () => {
    mockApi({ "GET /todos": { status: 401, body: { code: "TOKEN_REVOKED", message: "revoked" } } });
    await expect(request("GET", "/todos")).rejects.toBeInstanceOf(ApiError);
    expect(onUnauthorized).toHaveBeenCalledWith("TOKEN_REVOKED");
  });

  it("does not send the token or end the session for unauthenticated calls", async () => {
    const calls = mockApi({ "POST /auth/admin/login": { status: 401, body: { code: "INVALID_CREDENTIALS", message: "x" } } });
    await expect(request("POST", "/auth/admin/login", { body: {}, auth: false })).rejects.toMatchObject({
      code: "INVALID_CREDENTIALS",
    });
    expect(calls[0]!.headers.has("Authorization")).toBe(false);
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("reports an unreachable server as NetworkError", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    await expect(request("GET", "/todos")).rejects.toBeInstanceOf(NetworkError);
  });
});
