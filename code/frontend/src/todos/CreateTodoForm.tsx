import { useState, type FormEvent } from "react";
import { api } from "../api/endpoints";
import type { CreateTodoRequest, Todo, UserSummary } from "../api/types";
import { useCurrentUser } from "../auth/AuthContext";
import { ErrorMessage } from "../components/ErrorMessage";
import { UserPicker } from "../components/UserPicker";
import { fromLocalInput } from "../lib/time";

export function CreateTodoForm({ onCreated }: { onCreated: (t: Todo) => void }) {
  const { isAdmin } = useCurrentUser();
  const [title, setTitle] = useState("");
  const [summary, setSummary] = useState("");
  const [due, setDue] = useState("");
  const [assignee, setAssignee] = useState<UserSummary | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const body: CreateTodoRequest = { title: title.trim() };
    if (summary.trim()) body.summary = summary.trim();
    if (due) body.dueBy = fromLocalInput(due);
    // A normal user's todos are always assigned to themselves (the API
    // enforces it), so only admins see the assignee field.
    if (isAdmin && assignee) body.assigneeId = assignee.id;
    try {
      onCreated(await api.createTodo(body));
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="card stack" onSubmit={onSubmit} aria-label="New todo">
      <label>
        Title
        <input value={title} onChange={(e) => setTitle(e.target.value)} maxLength={200} required autoFocus />
      </label>
      <label>
        Summary <span className="muted">(optional)</span>
        <textarea value={summary} onChange={(e) => setSummary(e.target.value)} maxLength={5000} rows={3} />
      </label>
      <div className="row">
        <label>
          Due <span className="muted">(optional)</span>
          <input type="datetime-local" value={due} onChange={(e) => setDue(e.target.value)} />
        </label>
        {isAdmin && (
          <UserPicker label="Assign to" value={assignee} onChange={setAssignee} placeholder="Me (default)" />
        )}
      </div>
      <ErrorMessage error={error} />
      <div>
        <button type="submit" className="button button-primary" disabled={busy || !title.trim()}>
          {busy ? "Creating…" : "Create todo"}
        </button>
      </div>
    </form>
  );
}
