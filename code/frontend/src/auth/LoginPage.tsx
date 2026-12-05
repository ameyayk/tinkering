import { useState, type FormEvent } from "react";
import { Navigate, useLocation, useNavigate } from "react-router";
import { api, oauthAuthorizeUrl } from "../api/endpoints";
import { ErrorMessage } from "../components/ErrorMessage";
import { codeMessage } from "../lib/errors";
import { useAuth } from "./AuthContext";
import { sessionFromToken } from "./session";

interface LocationState {
  from?: string;
  error?: string; // error code from the OAuth callback
}

export function LoginPage() {
  const { state, signIn } = useAuth();
  const navigate = useNavigate();
  const location = useLocation();
  const { from, error: callbackError } = (location.state ?? {}) as LocationState;

  const [userName, setUserName] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  if (state.status === "authenticated") return <Navigate to={from ?? "/"} replace />;

  const notice = state.status === "anonymous" ? state.notice : undefined;

  async function onAdminSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const tok = await api.adminLogin(userName, password);
      await signIn(sessionFromToken(tok.accessToken, tok.tokenId, tok.expiresIn));
      navigate(from ?? "/", { replace: true });
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  }

  return (
    <main className="login">
      <div className="login-card">
        <h1>Todos</h1>
        <p className="muted">Sign in to see and manage your todos.</p>

        {notice && (
          <p className="notice" role="status">
            {notice}
          </p>
        )}
        {callbackError && (
          <p className="error" role="alert">
            {codeMessage(callbackError)}
          </p>
        )}

        <div className="stack">
          <a className="button button-provider" href={oauthAuthorizeUrl("google")}>
            Continue with Google
          </a>
          <a className="button button-provider" href={oauthAuthorizeUrl("github")}>
            Continue with GitHub
          </a>
        </div>

        <details className="admin-login">
          <summary>Administrator sign-in</summary>
          <form onSubmit={onAdminSubmit} className="stack">
            <label>
              User name
              <input value={userName} onChange={(e) => setUserName(e.target.value)} autoComplete="username" required />
            </label>
            <label>
              Password
              <input
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="current-password"
                required
              />
            </label>
            <ErrorMessage error={error} />
            <button type="submit" className="button button-primary" disabled={busy}>
              {busy ? "Signing in…" : "Sign in"}
            </button>
          </form>
        </details>
      </div>
    </main>
  );
}
