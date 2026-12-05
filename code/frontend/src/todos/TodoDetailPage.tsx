import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { isApiError, type ApiResponse } from "../api/client";
import { api } from "../api/endpoints";
import type { Todo, TodoStatus, UpdateTodoRequest, UserSummary } from "../api/types";
import { useCurrentUser } from "../auth/AuthContext";
import { ErrorMessage } from "../components/ErrorMessage";
import { StatusBadge } from "../components/StatusBadge";
import { UserPicker } from "../components/UserPicker";
import { TRANSITIONS, actionLabel } from "../lib/lifecycle";
import { formatDateTime, fromLocalInput, isOverdue, toLocalInput } from "../lib/time";

export function TodoDetailPage() {
  const { todoId = "" } = useParams();
  const { isAdmin } = useCurrentUser();
  const navigate = useNavigate();

  const [todo, setTodo] = useState<Todo | null>(null);
  const [etag, setEtag] = useState<string | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await api.getTodo(todoId);
      setTodo(res.data);
      setEtag(res.etag);
    } catch (err) {
      if (isApiError(err, "NOT_FOUND")) setNotFound(true);
      else setError(err);
    }
  }, [todoId]);

  useEffect(() => {
    load();
  }, [load]);

  /** Runs a change. If someone else changed the todo first (412), shows the
   *  latest version and explains why the change was not applied. */
  async function mutate(call: () => Promise<ApiResponse<Todo>>): Promise<boolean> {
    setBusy(true);
    setError(null);
    try {
      const res = await call();
      setTodo(res.data);
      setEtag(res.etag);
      return true;
    } catch (err) {
      if (isApiError(err, "NOT_FOUND")) setNotFound(true);
      else if (isApiError(err, "STALE_VERSION")) await load();
      setError(err);
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function onDelete() {
    if (!window.confirm("Delete this todo? This cannot be undone.")) return;
    setBusy(true);
    try {
      await api.deleteTodo(todoId);
      navigate("/", { replace: true });
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  }

  if (notFound) {
    return (
      <main className="page">
        <h1>Todo not found</h1>
        <p>It doesn't exist, or it isn't assigned to you.</p>
        <Link to="/">Back to todos</Link>
      </main>
    );
  }
  if (!todo) {
    return (
      <main className="page">
        <ErrorMessage error={error} />
        {!error && (
          <p className="muted" role="status">
            Loading…
          </p>
        )}
      </main>
    );
  }

  return (
    <main className="page">
      <Link to="/" className="back">
        ← Todos
      </Link>

      {editing ? (
        <EditForm
          todo={todo}
          busy={busy}
          onCancel={() => setEditing(false)}
          onSave={async (patch) => {
            if (await mutate(() => api.updateTodo(todo.id, patch, etag))) setEditing(false);
          }}
        />
      ) : (
        <article className="card detail">
          <div className="detail-head">
            <h1>{todo.title}</h1>
            <StatusBadge status={todo.status} />
          </div>
          {todo.summary ? <p className="detail-summary">{todo.summary}</p> : <p className="muted">No summary.</p>}
          <dl className="facts">
            <dt>Due</dt>
            <dd className={isOverdue(todo.dueBy, todo.status === "DONE") ? "overdue" : undefined}>
              {todo.dueBy ? formatDateTime(todo.dueBy) : "No due date"}
            </dd>
            <dt>Assignee</dt>
            <dd>
              {todo.assignee.userName} <span className="muted">{todo.assignee.email}</span>
            </dd>
            <dt>Created by</dt>
            <dd>{todo.createdBy.userName}</dd>
            <dt>Created</dt>
            <dd>{formatDateTime(todo.createdAt)}</dd>
            <dt>Updated</dt>
            <dd>{formatDateTime(todo.updatedAt)}</dd>
          </dl>
          <div className="actions">
            <button type="button" className="button" onClick={() => setEditing(true)} disabled={busy}>
              Edit
            </button>
            <button type="button" className="button button-danger" onClick={onDelete} disabled={busy}>
              Delete
            </button>
          </div>
        </article>
      )}

      <ErrorMessage error={error} />

      <section className="card">
        <h2>Status</h2>
        <div className="actions">
          {TRANSITIONS[todo.status].map((to: TodoStatus) => (
            <button
              key={to}
              type="button"
              className={to === "DONE" ? "button button-primary" : "button"}
              disabled={busy}
              onClick={() => mutate(() => api.changeStatus(todo.id, to, etag))}
            >
              {actionLabel(todo.status, to)}
            </button>
          ))}
        </div>
      </section>

      {isAdmin && <ReassignCard todo={todo} busy={busy} onReassign={(id) => mutate(() => api.reassignTodo(todo.id, id, etag))} />}
    </main>
  );
}

function EditForm(props: {
  todo: Todo;
  busy: boolean;
  onSave: (patch: UpdateTodoRequest) => void;
  onCancel: () => void;
}) {
  const { todo, busy } = props;
  const [title, setTitle] = useState(todo.title);
  const [summary, setSummary] = useState(todo.summary ?? "");
  const [due, setDue] = useState(toLocalInput(todo.dueBy));

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    // Send only what changed. An emptied field is sent as null to clear it.
    const patch: UpdateTodoRequest = {};
    if (title.trim() !== todo.title) patch.title = title.trim();
    if (summary.trim() !== (todo.summary ?? "")) patch.summary = summary.trim() || null;
    if (due !== toLocalInput(todo.dueBy)) patch.dueBy = due ? fromLocalInput(due) : null;
    if (Object.keys(patch).length === 0) {
      props.onCancel();
      return;
    }
    props.onSave(patch);
  }

  return (
    <form className="card stack" onSubmit={onSubmit} aria-label="Edit todo">
      <label>
        Title
        <input value={title} onChange={(e) => setTitle(e.target.value)} maxLength={200} required />
      </label>
      <label>
        Summary
        <textarea value={summary} onChange={(e) => setSummary(e.target.value)} maxLength={5000} rows={4} />
      </label>
      <label>
        Due
        <input type="datetime-local" value={due} onChange={(e) => setDue(e.target.value)} />
      </label>
      <div className="actions">
        <button type="submit" className="button button-primary" disabled={busy || !title.trim()}>
          Save
        </button>
        <button type="button" className="button" onClick={props.onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  );
}

function ReassignCard({ todo, busy, onReassign }: { todo: Todo; busy: boolean; onReassign: (id: string) => Promise<boolean> }) {
  const [target, setTarget] = useState<UserSummary | null>(null);
  return (
    <section className="card">
      <h2>Reassign</h2>
      <p className="muted">Currently assigned to {todo.assignee.userName}.</p>
      <div className="row">
        <UserPicker label="New assignee" value={target} onChange={setTarget} />
        <div>
          <button
            type="button"
            className="button button-primary"
            disabled={busy || !target || target.id === todo.assignee.id}
            onClick={async () => {
              if (target && (await onReassign(target.id))) setTarget(null);
            }}
          >
            Reassign
          </button>
        </div>
      </div>
    </section>
  );
}
