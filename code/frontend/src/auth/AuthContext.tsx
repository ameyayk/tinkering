import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { configureClient } from "../api/client";
import { api } from "../api/endpoints";
import type { User } from "../api/types";
import { errorMessage, signedOutNotice } from "../lib/errors";
import { clearSession, loadSession, saveSession, type Session } from "./session";

export type AuthState =
  | { status: "loading" }
  | { status: "anonymous"; notice?: string }
  | { status: "authenticated"; user: User; session: Session };

interface AuthContextValue {
  state: AuthState;
  /** Stores a new session and loads the user it belongs to. */
  signIn: (session: Session) => Promise<void>;
  /** Forgets the session. The token itself stays valid on the server until
   *  it expires; an admin can revoke it sooner. */
  signOut: (notice?: string) => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AuthState>({ status: "loading" });
  const sessionRef = useRef<Session | null>(null);

  const signOut = useCallback((notice?: string) => {
    sessionRef.current = null;
    clearSession();
    setState({ status: "anonymous", notice });
  }, []);

  // Every API call reads the token from here, and any 401 on a signed-in
  // call ends the session (expired, invalid or revoked by an admin).
  useEffect(() => {
    configureClient({
      getToken: () => sessionRef.current?.accessToken ?? null,
      onUnauthorized: (code) => signOut(signedOutNotice(code)),
    });
  }, [signOut]);

  const signIn = useCallback(
    async (session: Session) => {
      sessionRef.current = session;
      saveSession(session);
      try {
        const user = await api.me();
        setState({ status: "authenticated", user, session });
      } catch (err) {
        // A 401 has already signed us out through onUnauthorized.
        if (sessionRef.current === session) signOut(errorMessage(err));
        throw err;
      }
    },
    [signOut],
  );

  // On load, resume a stored session if the server still accepts it.
  useEffect(() => {
    const stored = loadSession();
    if (!stored) {
      setState({ status: "anonymous" });
      return;
    }
    signIn(stored).catch(() => {});
  }, [signIn]);

  // Sign out when the token expires: there are no refresh tokens.
  const expiresAt = state.status === "authenticated" ? state.session.expiresAt : null;
  useEffect(() => {
    if (expiresAt === null) return;
    const timer = setTimeout(
      () => signOut("Your session has expired. Please sign in again."),
      Math.max(expiresAt - Date.now(), 0),
    );
    return () => clearTimeout(timer);
  }, [expiresAt, signOut]);

  const value = useMemo(() => ({ state, signIn, signOut }), [state, signIn, signOut]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}

/** The signed-in user. Only for components under RequireAuth. */
export function useCurrentUser(): { user: User; session: Session; isAdmin: boolean } {
  const { state } = useAuth();
  if (state.status !== "authenticated") throw new Error("useCurrentUser used outside RequireAuth");
  return { user: state.user, session: state.session, isAdmin: state.user.role === "ADMIN" };
}
