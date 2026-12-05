import { ApiError, NetworkError } from "../api/client";

// Plain-language messages for the error codes in api.json. Codes not listed
// here fall back to the server's own message.
const MESSAGES: Record<string, string> = {
  INVALID_CREDENTIALS: "Incorrect user name or password.",
  OAUTH_LOGIN_FAILED: "Sign-in didn't complete. Please try again.",
  EMAIL_NOT_VERIFIED:
    "Your sign-in provider didn't confirm a verified email address. Verify your email with the provider, then try again.",
  ADMIN_OAUTH_FORBIDDEN: "Admin accounts sign in with their user name and password, not with Google or GitHub.",
  TOKEN_REVOKED: "An administrator ended your session. Please sign in again.",
  INVALID_TOKEN: "Your session has expired. Please sign in again.",
  UNAUTHENTICATED: "Please sign in.",
  REVOCATION_UNAVAILABLE: "The service can't check your session right now. Please try again in a moment.",
  FORBIDDEN_ROLE: "You don't have permission to do that.",
  ASSIGNEE_NOT_ALLOWED: "You can only work with todos assigned to you.",
  NOT_FOUND: "This item doesn't exist, or you don't have access to it.",
  STALE_VERSION: "Someone else changed this todo. The latest version is now shown. Please try again.",
};

/** A message for any error a request can throw. */
export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    const known = MESSAGES[err.code];
    if (known) return known;
    if (err.code === "VALIDATION_FAILED" || err.code === "INVALID_STATUS_TRANSITION") return capitalize(err.message);
    if (err.status >= 500) return "Something went wrong on our side. Please try again.";
    return capitalize(err.message);
  }
  if (err instanceof NetworkError) return err.message;
  return "Something went wrong. Please try again.";
}

/** A message for an error code on its own, e.g. from the OAuth callback. */
export function codeMessage(code: string): string {
  return MESSAGES[code] ?? MESSAGES.OAUTH_LOGIN_FAILED!;
}

/** The session-ending notice for a 401 code. */
export function signedOutNotice(code: string): string {
  return code === "TOKEN_REVOKED" ? MESSAGES.TOKEN_REVOKED! : MESSAGES.INVALID_TOKEN!;
}

function capitalize(s: string): string {
  return s ? s[0]!.toUpperCase() + s.slice(1) : s;
}
