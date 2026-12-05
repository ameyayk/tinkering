import { useState, type ReactNode } from "react";
import { NavLink, Navigate, Outlet, useLocation } from "react-router";
import { useAuth, useCurrentUser } from "../auth/AuthContext";

/** Sends signed-out visitors to the login page. */
export function RequireAuth({ children }: { children: ReactNode }) {
  const { state } = useAuth();
  const location = useLocation();
  if (state.status === "loading") {
    return (
      <p className="page muted" role="status">
        Loading…
      </p>
    );
  }
  if (state.status === "anonymous") {
    return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />;
  }
  return <>{children}</>;
}

/** Shows admin pages to admins only. This is for the user's benefit: the
 *  API refuses every admin call from a normal user anyway. */
export function RequireAdmin() {
  const { isAdmin } = useCurrentUser();
  if (!isAdmin) {
    return (
      <section className="page">
        <h1>No access</h1>
        <p>This page is for administrators.</p>
      </section>
    );
  }
  return <Outlet />;
}

export function Layout() {
  const { user, session, isAdmin } = useCurrentUser();
  const { signOut } = useAuth();
  const [copied, setCopied] = useState(false);

  async function copySessionId() {
    try {
      await navigator.clipboard.writeText(session.tokenId);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      // clipboard not available; the id is still visible to select
    }
  }

  return (
    <>
      <header className="topbar">
        <nav className="nav" aria-label="Main">
          <span className="brand">Todos</span>
          <NavLink to="/" end>
            My todos
          </NavLink>
          {isAdmin && <NavLink to="/admin/reports">Reports</NavLink>}
          {isAdmin && <NavLink to="/admin/sessions">Sessions</NavLink>}
        </nav>
        <details className="account">
          <summary>
            {user.userName} {isAdmin && <span className="badge badge-admin">Admin</span>}
          </summary>
          <div className="account-menu">
            <p className="muted">{user.email}</p>
            <p className="session-id">
              <span className="field-label">Session ID</span>
              <code>{session.tokenId}</code>
              <button type="button" className="button button-small" onClick={copySessionId}>
                {copied ? "Copied" : "Copy"}
              </button>
            </p>
            <p className="muted small">An administrator can use this ID to end this session.</p>
            <button type="button" className="button" onClick={() => signOut()}>
              Sign out
            </button>
          </div>
        </details>
      </header>
      <Outlet />
    </>
  );
}
