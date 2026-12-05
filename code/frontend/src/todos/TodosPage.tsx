import { useCallback, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { api } from "../api/endpoints";
import type { Todo, TodoSort, TodoStatus, UserSummary } from "../api/types";
import { useCurrentUser } from "../auth/AuthContext";
import { ErrorMessage } from "../components/ErrorMessage";
import { StatusBadge } from "../components/StatusBadge";
import { UserPicker } from "../components/UserPicker";
import { STATUSES, STATUS_LABEL } from "../lib/lifecycle";
import { browserTimeZone, formatDate, formatDateTime, isOverdue } from "../lib/time";
import { CreateTodoForm } from "./CreateTodoForm";

const SORTS: { value: TodoSort; label: string }[] = [
  { value: "-createdAt", label: "Newest first" },
  { value: "createdAt", label: "Oldest first" },
  { value: "dueBy", label: "Due soonest" },
  { value: "-dueBy", label: "Due latest" },
  { value: "-updatedAt", label: "Recently updated" },
];

const PAGE_SIZE = 25;

/** Filters live in the URL, so a filtered view can be bookmarked or shared. */
function useFilters() {
  const [params, setParams] = useSearchParams();
  const statuses = params.getAll("status").filter((s): s is TodoStatus => STATUSES.includes(s as TodoStatus));
  const dueBy = params.get("dueBy") ?? "";
  const sort = (params.get("sort") as TodoSort | null) ?? "-createdAt";
  const assigneeId = params.get("assignee") ?? "";

  const update = (change: (p: URLSearchParams) => void) => {
    const next = new URLSearchParams(params);
    change(next);
    setParams(next, { replace: true });
  };
  return {
    statuses,
    dueBy,
    sort,
    assigneeId,
    toggleStatus: (s: TodoStatus) =>
      update((p) => {
        const current = p.getAll("status");
        p.delete("status");
        const next = current.includes(s) ? current.filter((x) => x !== s) : [...current, s];
        next.forEach((x) => p.append("status", x));
      }),
    setDueBy: (v: string) => update((p) => (v ? p.set("dueBy", v) : p.delete("dueBy"))),
    setSort: (v: TodoSort) => update((p) => p.set("sort", v)),
    setAssignee: (v: string) => update((p) => (v ? p.set("assignee", v) : p.delete("assignee"))),
    clear: () => setParams(new URLSearchParams(), { replace: true }),
    active: statuses.length > 0 || !!dueBy || !!assigneeId,
  };
}

export function TodosPage() {
  const { isAdmin } = useCurrentUser();
  const f = useFilters();
  const [assignee, setAssignee] = useState<UserSummary | null>(null);
  const [items, setItems] = useState<Todo[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [showCreate, setShowCreate] = useState(false);

  const statusKey = f.statuses.join(",");
  const query = useCallback(
    (c?: string) => ({
      statuses: statusKey ? (statusKey.split(",") as TodoStatus[]) : undefined,
      dueBy: f.dueBy || undefined,
      tz: browserTimeZone(),
      assigneeId: isAdmin ? f.assigneeId || undefined : undefined,
      sort: f.sort,
      limit: PAGE_SIZE,
      cursor: c,
    }),
    [statusKey, f.dueBy, f.assigneeId, f.sort, isAdmin],
  );

  useEffect(() => {
    const ctrl = new AbortController();
    setLoading(true);
    setError(null);
    api
      .listTodos(query(), ctrl.signal)
      .then((page) => {
        setItems(page.items);
        setCursor(page.nextCursor ?? null);
      })
      .catch((err) => {
        if (!ctrl.signal.aborted) setError(err);
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false);
      });
    return () => ctrl.abort();
  }, [query, reloadKey]);

  async function loadMore() {
    if (!cursor) return;
    setLoading(true);
    try {
      const page = await api.listTodos(query(cursor));
      setItems((prev) => [...prev, ...page.items]);
      setCursor(page.nextCursor ?? null);
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }

  return (
    <main className="page">
      <div className="page-head">
        <h1>{isAdmin ? "All todos" : "My todos"}</h1>
        <button type="button" className="button button-primary" onClick={() => setShowCreate((v) => !v)}>
          {showCreate ? "Close" : "New todo"}
        </button>
      </div>

      {showCreate && (
        <CreateTodoForm
          onCreated={() => {
            setShowCreate(false);
            setReloadKey((k) => k + 1);
          }}
        />
      )}

      <section className="filters" aria-label="Filters">
        <div className="field">
          <span className="field-label">Status</span>
          <div className="chips">
            {STATUSES.map((s) => (
              <button
                key={s}
                type="button"
                className={`chip ${f.statuses.includes(s) ? "chip-on" : ""}`}
                aria-pressed={f.statuses.includes(s)}
                onClick={() => f.toggleStatus(s)}
              >
                {STATUS_LABEL[s]}
              </button>
            ))}
          </div>
        </div>
        <label className="field">
          <span className="field-label">Due by</span>
          <input type="date" value={f.dueBy} onChange={(e) => f.setDueBy(e.target.value)} />
        </label>
        <label className="field">
          <span className="field-label">Sort</span>
          <select value={f.sort} onChange={(e) => f.setSort(e.target.value as TodoSort)}>
            {SORTS.map((s) => (
              <option key={s.value} value={s.value}>
                {s.label}
              </option>
            ))}
          </select>
        </label>
        {isAdmin && (
          <div className="filter-assignee">
            {f.assigneeId && !assignee ? (
              <div className="field">
                <span className="field-label">Assignee</span>
                <div className="picked">
                  <code>{f.assigneeId.slice(0, 8)}…</code>
                  <button type="button" className="button button-small" onClick={() => f.setAssignee("")}>
                    Clear
                  </button>
                </div>
              </div>
            ) : (
              <UserPicker
                label="Assignee"
                value={assignee}
                placeholder="Anyone"
                onChange={(u) => {
                  setAssignee(u);
                  f.setAssignee(u?.id ?? "");
                }}
              />
            )}
          </div>
        )}
        {f.active && (
          <button
            type="button"
            className="button button-link"
            onClick={() => {
              setAssignee(null);
              f.clear();
            }}
          >
            Clear filters
          </button>
        )}
      </section>

      <ErrorMessage error={error} />

      {!loading && !error && items.length === 0 && (
        <p className="empty">{f.active ? "No todos match these filters." : "No todos yet. Create your first one."}</p>
      )}

      {items.length > 0 && (
        <ul className="todo-list">
          {items.map((t) => (
            <li key={t.id} className="todo-row">
              <div className="todo-main">
                <Link to={`/todos/${t.id}`} className="todo-title">
                  {t.title}
                </Link>
                {t.summary && <p className="todo-summary">{t.summary}</p>}
              </div>
              <div className="todo-meta">
                <StatusBadge status={t.status} />
                {t.dueBy && (
                  <span
                    className={isOverdue(t.dueBy, t.status === "DONE") ? "due overdue" : "due"}
                    title={formatDateTime(t.dueBy)}
                  >
                    {isOverdue(t.dueBy, t.status === "DONE") ? "Overdue · " : "Due "}
                    {formatDate(t.dueBy)}
                  </span>
                )}
                {isAdmin && <span className="muted">{t.assignee.userName}</span>}
              </div>
            </li>
          ))}
        </ul>
      )}

      {loading && (
        <p className="muted" role="status">
          Loading…
        </p>
      )}
      {cursor && !loading && (
        <button type="button" className="button load-more" onClick={loadMore}>
          Load more
        </button>
      )}
    </main>
  );
}
