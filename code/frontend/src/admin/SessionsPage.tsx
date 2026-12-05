import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "../api/endpoints";
import type { TokenRevocation, UserRevocation, UserSummary } from "../api/types";
import { ErrorMessage } from "../components/ErrorMessage";
import { UserPicker } from "../components/UserPicker";
import { formatDateTime, formatRelative } from "../lib/time";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** Ends sessions before they expire, through the token blacklist. */
export function SessionsPage() {
  const [tokens, setTokens] = useState<TokenRevocation[]>([]);
  const [users, setUsers] = useState<UserRevocation[]>([]);
  const [error, setError] = useState<unknown>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    try {
      const [t, u] = await Promise.all([api.listTokenRevocations(), api.listUserRevocations()]);
      setTokens(t.items);
      setUsers(u.items);
      setError(null);
    } catch (err) {
      setError(err);
    }
  }, []);

  useEffect(() => {
    refresh();
  }, [refresh]);

  /** Runs an admin action. The action may return its own message. */
  async function run(action: () => Promise<string | void>, done: string) {
    setError(null);
    setNotice(null);
    try {
      setNotice((await action()) || done);
      await refresh();
    } catch (err) {
      setError(err);
    }
  }

  return (
    <main className="page">
      <h1>Sessions</h1>
      <p className="muted">
        Ending a session takes effect on its next request. Entries leave this list on their own once the sessions they
        block would have expired anyway (about 16 minutes).
      </p>

      <div className="grid-2">
        <RevokeUserForm
          onSubmit={(user, reason) =>
            run(async () => void (await api.revokeUser(user.id, reason)), `Signed ${user.userName} out everywhere.`)
          }
        />
        <RevokeTokenForm
          onSubmit={(tokenId, reason) =>
            run(async () => {
              const { created } = await api.revokeToken(tokenId, reason);
              return created ? undefined : "That session had already been ended.";
            }, "Session ended.")
          }
        />
      </div>

      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <ErrorMessage error={error} />

      <section className="card">
        <div className="page-head">
          <h2>Users signed out everywhere</h2>
          <button type="button" className="button button-small" onClick={refresh}>
            Refresh
          </button>
        </div>
        {users.length === 0 ? (
          <p className="muted">None right now.</p>
        ) : (
          <table className="table">
            <thead>
              <tr>
                <th scope="col">User</th>
                <th scope="col">Sessions started before</th>
                <th scope="col">Reason</th>
                <th scope="col">By</th>
                <th scope="col">Expires</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {users.map((u) => (
                <tr key={u.user.id}>
                  <td>{u.user.userName || u.user.id}</td>
                  <td>{formatDateTime(u.revokedBefore)}</td>
                  <td>{u.reason ?? <span className="muted">—</span>}</td>
                  <td>{u.revokedBy.userName}</td>
                  <td title={formatDateTime(u.expiresAt)}>{formatRelative(u.expiresAt)}</td>
                  <td>
                    <button
                      type="button"
                      className="button button-small"
                      onClick={() =>
                        run(async () => void (await api.restoreUser(u.user.id)), `Lifted the sign-out for ${u.user.userName}.`)
                      }
                    >
                      Lift
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>

      <section className="card">
        <h2>Ended sessions</h2>
        {tokens.length === 0 ? (
          <p className="muted">None right now.</p>
        ) : (
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Session ID</th>
                <th scope="col">Reason</th>
                <th scope="col">By</th>
                <th scope="col">Ended</th>
                <th scope="col">Expires</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {tokens.map((t) => (
                <tr key={t.tokenId}>
                  <td>
                    <code title={t.tokenId}>{t.tokenId.slice(0, 8)}…</code>
                  </td>
                  <td>{t.reason ?? <span className="muted">—</span>}</td>
                  <td>{t.revokedBy.userName}</td>
                  <td>{formatDateTime(t.revokedAt)}</td>
                  <td title={formatDateTime(t.expiresAt)}>{formatRelative(t.expiresAt)}</td>
                  <td>
                    <button
                      type="button"
                      className="button button-small"
                      onClick={() => run(async () => void (await api.restoreToken(t.tokenId)), "Session restored.")}
                    >
                      Restore
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </main>
  );
}

function RevokeUserForm({ onSubmit }: { onSubmit: (user: UserSummary, reason: string) => Promise<void> }) {
  const [user, setUser] = useState<UserSummary | null>(null);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!user) return;
    if (!window.confirm(`Sign ${user.userName} out of every session?`)) return;
    setBusy(true);
    await onSubmit(user, reason.trim());
    setBusy(false);
    setUser(null);
    setReason("");
  }

  return (
    <form className="card stack" onSubmit={submit} aria-label="Sign a user out everywhere">
      <h2>Sign a user out everywhere</h2>
      <p className="muted small">Ends every session the user has now. They can sign in again.</p>
      <UserPicker label="User" value={user} onChange={setUser} />
      <label>
        Reason <span className="muted">(optional)</span>
        <input value={reason} onChange={(e) => setReason(e.target.value)} maxLength={500} />
      </label>
      <div>
        <button type="submit" className="button button-danger" disabled={busy || !user}>
          Sign out everywhere
        </button>
      </div>
    </form>
  );
}

function RevokeTokenForm({ onSubmit }: { onSubmit: (tokenId: string, reason: string) => Promise<void> }) {
  const [tokenId, setTokenId] = useState("");
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const valid = UUID.test(tokenId.trim());

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    await onSubmit(tokenId.trim().toLowerCase(), reason.trim());
    setBusy(false);
    setTokenId("");
    setReason("");
  }

  return (
    <form className="card stack" onSubmit={submit} aria-label="End one session">
      <h2>End one session</h2>
      <p className="muted small">The user can find their session ID in their account menu.</p>
      <label>
        Session ID
        <input
          value={tokenId}
          onChange={(e) => setTokenId(e.target.value)}
          placeholder="xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx"
          aria-invalid={tokenId !== "" && !valid}
          spellCheck={false}
        />
      </label>
      <label>
        Reason <span className="muted">(optional)</span>
        <input value={reason} onChange={(e) => setReason(e.target.value)} maxLength={500} />
      </label>
      <div>
        <button type="submit" className="button button-danger" disabled={busy || !valid}>
          End session
        </button>
      </div>
    </form>
  );
}
