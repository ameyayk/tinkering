import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api } from "../api/endpoints";
import type { AgingReport, UserSummary } from "../api/types";
import { ErrorMessage } from "../components/ErrorMessage";
import { UserPicker } from "../components/UserPicker";
import { formatDateTime } from "../lib/time";

function bucketLabel(minDays: number, maxDays: number | null | undefined): string {
  if (maxDays == null) return `${minDays}+ days`;
  if (minDays === 0) return "Under 1 day";
  return `${minDays}–${maxDays} days`;
}

export function ReportsPage() {
  const [user, setUser] = useState<UserSummary | null>(null);
  const [report, setReport] = useState<AgingReport | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    setReport(null);
    setError(null);
    if (!user) return;
    let ignore = false;
    setLoading(true);
    api
      .agingReport(user.id)
      .then((r) => !ignore && setReport(r))
      .catch((err) => !ignore && setError(err))
      .finally(() => !ignore && setLoading(false));
    return () => {
      ignore = true;
    };
  }, [user]);

  const max = report ? Math.max(1, ...report.buckets.map((b) => b.count)) : 1;

  return (
    <main className="page">
      <h1>Reports</h1>
      <section className="card stack">
        <h2>Open todos by age</h2>
        <p className="muted">
          How long a user's open todos have existed, counted from when each was created. Todos marked Done are not
          included.
        </p>
        <UserPicker label="User" value={user} onChange={setUser} />
      </section>

      <ErrorMessage error={error} />
      {loading && (
        <p className="muted" role="status">
          Loading…
        </p>
      )}

      {report && (
        <section className="card" aria-live="polite">
          <div className="report-head">
            <div>
              <p className="stat">{report.totalOpen}</p>
              <p className="muted">open todos for {report.user.userName}</p>
            </div>
            <Link className="button button-small" to={`/?assignee=${report.user.id}`}>
              View their todos
            </Link>
          </div>
          <table className="aging">
            <caption className="visually-hidden">Open todos by age for {report.user.userName}</caption>
            <thead>
              <tr>
                <th scope="col">Age</th>
                <th scope="col">Todos</th>
                <th scope="col" aria-hidden="true" />
              </tr>
            </thead>
            <tbody>
              {report.buckets.map((b) => (
                <tr key={b.label}>
                  <th scope="row">{bucketLabel(b.minDays, b.maxDays)}</th>
                  <td className="num">{b.count}</td>
                  <td className="bar-cell" aria-hidden="true">
                    <span className="bar" style={{ width: `${(b.count / max) * 100}%` }} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="muted small">Generated {formatDateTime(report.generatedAt)}</p>
        </section>
      )}
    </main>
  );
}
