// The access token is kept in sessionStorage: it survives a reload but not
// closing the tab, and it is not shared across tabs. The API has no refresh
// tokens, so a session ends when the token expires (15 minutes).

const KEY = "todo.session";

export interface Session {
  accessToken: string;
  tokenId: string; // the jti, which an admin needs to revoke this session
  expiresAt: number; // epoch ms
}

export function loadSession(now = Date.now()): Session | null {
  try {
    const raw = sessionStorage.getItem(KEY);
    if (!raw) return null;
    const s = JSON.parse(raw) as Session;
    if (typeof s.accessToken !== "string" || typeof s.expiresAt !== "number" || s.expiresAt <= now) {
      sessionStorage.removeItem(KEY);
      return null;
    }
    return s;
  } catch {
    return null;
  }
}

export function saveSession(s: Session): void {
  sessionStorage.setItem(KEY, JSON.stringify(s));
}

export function clearSession(): void {
  sessionStorage.removeItem(KEY);
}

export function sessionFromToken(accessToken: string, tokenId: string, expiresInSeconds: number, now = Date.now()): Session {
  return { accessToken, tokenId, expiresAt: now + expiresInSeconds * 1000 };
}

export type CallbackResult = { session: Session } | { error: string };

/** Reads the result the API put in the URL fragment after an OAuth sign-in. */
export function parseCallbackFragment(hash: string, now = Date.now()): CallbackResult {
  const params = new URLSearchParams(hash.startsWith("#") ? hash.slice(1) : hash);
  const error = params.get("error");
  if (error) return { error };
  const token = params.get("access_token");
  const tokenId = params.get("token_id");
  const expiresIn = Number(params.get("expires_in"));
  if (!token || !tokenId || !Number.isFinite(expiresIn) || expiresIn <= 0) {
    return { error: "OAUTH_LOGIN_FAILED" };
  }
  return { session: sessionFromToken(token, tokenId, expiresIn, now) };
}
