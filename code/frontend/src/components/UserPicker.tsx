import { useEffect, useId, useState } from "react";
import { api } from "../api/endpoints";
import type { UserSummary } from "../api/types";
import { ErrorMessage } from "./ErrorMessage";

interface Props {
  label: string;
  value: UserSummary | null;
  onChange: (user: UserSummary | null) => void;
  placeholder?: string;
}

/** Search users by name or email and pick one. Admin only: it calls
 *  GET /admin/users. */
export function UserPicker({ label, value, onChange, placeholder = "Search by name or email" }: Props) {
  const id = useId();
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<UserSummary[]>([]);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    if (!open) return;
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      api
        .listUsers(query.trim(), 8, undefined, ctrl.signal)
        .then((page) => {
          setResults(page.items.map(({ id, userName, email }) => ({ id, userName, email })));
          setError(null);
        })
        .catch((err) => {
          if (!ctrl.signal.aborted) setError(err);
        });
    }, 200);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [query, open]);

  if (value) {
    return (
      <div className="field">
        <span className="field-label">{label}</span>
        <div className="picked">
          <span>
            <strong>{value.userName}</strong> <span className="muted">{value.email}</span>
          </span>
          <button type="button" className="button button-small" onClick={() => onChange(null)}>
            Change
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="field picker">
      <label htmlFor={id} className="field-label">
        {label}
      </label>
      <input
        id={id}
        value={query}
        placeholder={placeholder}
        onChange={(e) => setQuery(e.target.value)}
        onFocus={() => setOpen(true)}
        autoComplete="off"
        role="combobox"
        aria-expanded={open && results.length > 0}
        aria-controls={`${id}-list`}
      />
      {open && results.length > 0 && (
        <ul id={`${id}-list`} className="picker-list" role="listbox">
          {results.map((u) => (
            <li key={u.id} role="option" aria-selected={false}>
              <button
                type="button"
                onClick={() => {
                  onChange(u);
                  setOpen(false);
                  setQuery("");
                }}
              >
                <strong>{u.userName}</strong> <span className="muted">{u.email}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      <ErrorMessage error={error} />
    </div>
  );
}
