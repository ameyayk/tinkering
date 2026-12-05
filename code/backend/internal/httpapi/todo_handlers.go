package httpapi

import (
	"cmp"
	"encoding/json"
	"net/http"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/id"
	"todoapp/internal/todo"
)

func (s *server) createTodo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title      string     `json:"title"`
		Summary    string     `json:"summary"`
		DueBy      *time.Time `json:"dueBy"`
		AssigneeID string     `json:"assigneeId"`
	}
	if err := decodeJSON(w, r, &body, false); err != nil {
		s.writeError(w, r, err)
		return
	}
	in := todo.CreateInput{Title: body.Title, Summary: body.Summary, AssigneeID: body.AssigneeID}
	if body.DueBy != nil {
		in.DueBy = *body.DueBy
	}
	t, err := s.Todos.Create(r.Context(), actorFrom(r.Context()), in)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Location", Prefix+"/todos/"+t.ID)
	s.writeTodo(w, r, http.StatusCreated, t)
}

func (s *server) listTodos(w http.ResponseWriter, r *http.Request) {
	in, err := parseListInput(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	page, err := s.Todos.List(r.Context(), actorFrom(r.Context()), in)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	items, err := s.renderTodos(r.Context(), page.Items)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(items, page.NextCursor))
}

func parseListInput(r *http.Request) (todo.ListInput, error) {
	q := r.URL.Query()
	var in todo.ListInput
	for _, v := range q["status"] {
		st, err := todo.ParseStatus(v)
		if err != nil {
			return in, err
		}
		in.Statuses = append(in.Statuses, st)
	}
	if v := q.Get("dueBy"); v != "" {
		loc, err := time.LoadLocation(cmp.Or(q.Get("tz"), "UTC"))
		if err != nil {
			return in, apperr.Invalid("tz", "unknown time zone")
		}
		day, err := time.ParseInLocation(time.DateOnly, v, loc)
		if err != nil {
			return in, apperr.Invalid("dueBy", "must be a date (YYYY-MM-DD)")
		}
		// "Due by this day" means before the next day starts in that zone.
		in.DueBefore = day.AddDate(0, 0, 1)
	}
	if v := q.Get("assigneeId"); v != "" {
		if !id.Valid(v) {
			return in, apperr.Invalid("assigneeId", "must be a UUID")
		}
		in.AssigneeID = v
	}
	var err error
	if in.Sort, err = todo.ParseSort(q.Get("sort")); err != nil {
		return in, err
	}
	if in.Limit, err = queryLimit(r); err != nil {
		return in, err
	}
	in.Cursor = q.Get("cursor")
	return in, nil
}

func (s *server) getTodo(w http.ResponseWriter, r *http.Request) {
	t, err := s.Todos.Get(r.Context(), actorFrom(r.Context()), r.PathValue("todoId"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeTodo(w, r, http.StatusOK, t)
}

func (s *server) updateTodo(w http.ResponseWriter, r *http.Request) {
	version, err := ifMatch(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	patch, err := decodePatch(w, r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	t, err := s.Todos.Update(r.Context(), actorFrom(r.Context()), r.PathValue("todoId"), version, patch)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeTodo(w, r, http.StatusOK, t)
}

// decodePatch reads a JSON merge-style patch. It tells a missing field
// (leave as is) apart from null (clear it).
func decodePatch(w http.ResponseWriter, r *http.Request) (todo.Patch, error) {
	var raw map[string]json.RawMessage
	if err := decodeJSON(w, r, &raw, false); err != nil {
		return todo.Patch{}, err
	}
	if len(raw) == 0 {
		return todo.Patch{}, apperr.Invalid("body", "must change at least one field")
	}
	var p todo.Patch
	for k, v := range raw {
		isNull := string(v) == "null"
		switch k {
		case "title":
			if isNull {
				return p, apperr.Invalid("title", "cannot be null")
			}
			p.Title = new(string)
			if err := json.Unmarshal(v, p.Title); err != nil {
				return p, apperr.Invalid("title", "must be a string")
			}
		case "summary":
			p.Summary = new(string)
			if !isNull {
				if err := json.Unmarshal(v, p.Summary); err != nil {
					return p, apperr.Invalid("summary", "must be a string or null")
				}
			}
		case "dueBy":
			if isNull {
				p.ClearDueBy = true
				continue
			}
			p.DueBy = new(time.Time)
			if err := json.Unmarshal(v, p.DueBy); err != nil {
				return p, apperr.Invalid("dueBy", "must be an RFC 3339 timestamp or null")
			}
		default:
			return p, apperr.Invalid(k, "unknown field")
		}
	}
	return p, nil
}

func (s *server) changeStatus(w http.ResponseWriter, r *http.Request) {
	version, err := ifMatch(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(w, r, &body, false); err != nil {
		s.writeError(w, r, err)
		return
	}
	st, err := todo.ParseStatus(body.Status)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	t, err := s.Todos.ChangeStatus(r.Context(), actorFrom(r.Context()), r.PathValue("todoId"), version, st)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.writeTodo(w, r, http.StatusOK, t)
}

func (s *server) deleteTodo(w http.ResponseWriter, r *http.Request) {
	if err := s.Todos.Delete(r.Context(), actorFrom(r.Context()), r.PathValue("todoId")); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) writeTodo(w http.ResponseWriter, r *http.Request, status int, t todo.Todo) {
	out, err := s.renderTodos(r.Context(), []todo.Todo{t})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(t.Version))
	writeJSON(w, status, out[0])
}
