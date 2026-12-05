import { useEffect, useRef } from "react";
import { useNavigate } from "react-router";
import { useAuth } from "./AuthContext";
import { parseCallbackFragment } from "./session";

/** The API redirects here after an OAuth sign-in, with the token (or an
 *  error code) in the URL fragment. */
export function OAuthCallback() {
  const { signIn } = useAuth();
  const navigate = useNavigate();
  const handled = useRef(false);

  useEffect(() => {
    if (handled.current) return; // StrictMode runs effects twice in development
    handled.current = true;

    const result = parseCallbackFragment(window.location.hash);
    // Remove the token from the address bar and browser history right away.
    window.history.replaceState(null, "", window.location.pathname);

    if ("error" in result) {
      navigate("/login", { replace: true, state: { error: result.error } });
      return;
    }
    signIn(result.session)
      .then(() => navigate("/", { replace: true }))
      .catch(() => navigate("/login", { replace: true }));
  }, [navigate, signIn]);

  return (
    <main className="login">
      <p className="muted" role="status">
        Signing you in…
      </p>
    </main>
  );
}
