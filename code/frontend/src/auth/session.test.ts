import { describe, expect, it } from "vitest";
import { loadSession, parseCallbackFragment, saveSession } from "./session";

describe("parseCallbackFragment", () => {
  const now = 1_000_000;

  it("reads a successful sign-in", () => {
    const r = parseCallbackFragment("#access_token=abc&token_id=t1&token_type=Bearer&expires_in=900", now);
    expect(r).toEqual({ session: { accessToken: "abc", tokenId: "t1", expiresAt: now + 900_000 } });
  });

  it("reads an error code", () => {
    expect(parseCallbackFragment("#error=EMAIL_NOT_VERIFIED", now)).toEqual({ error: "EMAIL_NOT_VERIFIED" });
  });

  it.each(["", "#", "#access_token=abc", "#access_token=abc&token_id=t&expires_in=-5", "#token_id=t&expires_in=900"])(
    "treats %j as a failed sign-in",
    (hash) => {
      expect(parseCallbackFragment(hash, now)).toEqual({ error: "OAUTH_LOGIN_FAILED" });
    },
  );
});

describe("loadSession", () => {
  it("drops an expired session", () => {
    saveSession({ accessToken: "a", tokenId: "t", expiresAt: 500 });
    expect(loadSession(1000)).toBeNull();
    expect(sessionStorage.getItem("todo.session")).toBeNull();
  });

  it("keeps a live one", () => {
    const s = { accessToken: "a", tokenId: "t", expiresAt: 5000 };
    saveSession(s);
    expect(loadSession(1000)).toEqual(s);
  });
});
