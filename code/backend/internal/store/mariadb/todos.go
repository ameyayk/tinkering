package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/store/cursor"
	"todoapp/internal/todo"
)

// Todos is a todo.Store backed by the todos table.
type Todos struct {
	db *sql.DB
}

// NewTodos returns a Todos store.
func NewTodos(db *sql.DB) *Todos { return &Todos{db: db} }

var _ todo.Store = (*Todos)(nil)

const todoCols = "id, title, summary, status, assignee_id, created_by, due_by, created_at, updated_at, version"

func scanTodo(row scanner) (todo.Todo, error) {
	var t todo.Todo
	var summary sql.NullString
	var due sql.NullTime
	var status string
	err := row.Scan(&t.ID, &t.Title, &summary, &status, &t.AssigneeID, &t.CreatedBy, &due, &t.CreatedAt, &t.UpdatedAt, &t.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return todo.Todo{}, apperr.ErrNotFound
	}
	if err != nil {
		return todo.Todo{}, err
	}
	t.Summary, t.Status = summary.String, todo.Status(status)
	if due.Valid {
		t.DueBy = due.Time
	}
	return t, nil
}

// scopeSQL turns a Scope into a WHERE fragment. ok is false for the zero
// Scope, which matches nothing: the caller returns without querying.
func scopeSQL(sc todo.Scope) (clause string, args []any, ok bool) {
	assignee, limited := sc.Assignee()
	switch {
	case !limited:
		return "", nil, true
	case assignee == "":
		return "", nil, false
	default:
		return " AND assignee_id = ?", []any{assignee}, true
	}
}

func (s *Todos) Create(ctx context.Context, t todo.Todo) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO todos (`+todoCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Title, nullString(t.Summary), string(t.Status), t.AssigneeID, t.CreatedBy,
		nullTime(t.DueBy), t.CreatedAt, t.UpdatedAt, t.Version)
	if isError(err, errNoReferenced) {
		return apperr.Invalid("assigneeId", "no such user")
	}
	return err
}

func (s *Todos) Get(ctx context.Context, sc todo.Scope, id string) (todo.Todo, error) {
	clause, args, ok := scopeSQL(sc)
	if !ok {
		return todo.Todo{}, apperr.ErrNotFound
	}
	return scanTodo(s.db.QueryRowContext(ctx,
		"SELECT "+todoCols+" FROM todos WHERE id = ?"+clause, append([]any{id}, args...)...))
}

func (s *Todos) Update(ctx context.Context, sc todo.Scope, t todo.Todo, expectedVersion int) error {
	clause, args, ok := scopeSQL(sc)
	if !ok {
		return apperr.ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE todos
		   SET title = ?, summary = ?, status = ?, assignee_id = ?, due_by = ?, updated_at = ?, version = ?
		 WHERE id = ? AND version = ?`+clause,
		append([]any{
			t.Title, nullString(t.Summary), string(t.Status), t.AssigneeID, nullTime(t.DueBy), t.UpdatedAt, t.Version,
			t.ID, expectedVersion,
		}, args...)...)
	if isError(err, errNoReferenced) {
		return apperr.Invalid("assigneeId", "no such user")
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	// Nothing matched: either the todo is missing (or out of scope), or its
	// version moved on.
	var v int
	err = s.db.QueryRowContext(ctx, "SELECT version FROM todos WHERE id = ?"+clause, append([]any{t.ID}, args...)...).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return apperr.ErrNotFound
	case err != nil:
		return err
	default:
		return todo.ErrVersionMismatch
	}
}

func (s *Todos) Delete(ctx context.Context, sc todo.Scope, id string) error {
	clause, args, ok := scopeSQL(sc)
	if !ok {
		return apperr.ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM todos WHERE id = ?"+clause, append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return apperr.ErrNotFound
	}
	return nil
}

// Sort keys. Todos without a due date sort last in both directions, so a
// NULL due_by is replaced by a sentinel at the far end of the order. The
// sentinels are inside the DATETIME range (1000-01-01 to 9999-12-31).
var (
	dueLast  = time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC)
	dueFirst = time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC)
)

type sortSpec struct {
	expr string // SQL sort key
	desc bool
	key  func(todo.Todo) time.Time // the same key in Go, for the next cursor
}

var sortSpecs = map[todo.Sort]sortSpec{
	todo.SortCreatedDesc: {"created_at", true, func(t todo.Todo) time.Time { return t.CreatedAt }},
	todo.SortCreatedAsc:  {"created_at", false, func(t todo.Todo) time.Time { return t.CreatedAt }},
	todo.SortUpdatedDesc: {"updated_at", true, func(t todo.Todo) time.Time { return t.UpdatedAt }},
	todo.SortUpdatedAsc:  {"updated_at", false, func(t todo.Todo) time.Time { return t.UpdatedAt }},
	todo.SortDueAsc: {"COALESCE(due_by, CAST('9999-12-31 23:59:59.999' AS DATETIME(3)))", false,
		func(t todo.Todo) time.Time { return orIfZero(t.DueBy, dueLast) }},
	todo.SortDueDesc: {"COALESCE(due_by, CAST('1000-01-01 00:00:00.000' AS DATETIME(3)))", true,
		func(t todo.Todo) time.Time { return orIfZero(t.DueBy, dueFirst) }},
}

func orIfZero(t, def time.Time) time.Time {
	if t.IsZero() {
		return def
	}
	return t
}

// listCursor is the keyset position after the last todo of a page.
type listCursor struct {
	Sort todo.Sort `json:"s"`
	Key  time.Time `json:"k"`
	ID   string    `json:"i"`
}

// List returns one page in todo.Compare order: the sort key, then id
// ascending. Pages use keyset pagination, so rows added between pages do
// not shift later pages.
func (s *Todos) List(ctx context.Context, f todo.Filter) (todo.Page, error) {
	clause, args, ok := scopeSQL(f.Scope)
	if !ok {
		return todo.Page{Items: []todo.Todo{}}, nil
	}
	spec, known := sortSpecs[f.Sort]
	if !known {
		return todo.Page{}, apperr.Invalid("sort", "unknown sort")
	}

	var q strings.Builder
	q.WriteString("SELECT " + todoCols + " FROM todos WHERE 1 = 1" + clause)
	if f.AssigneeID != "" {
		q.WriteString(" AND assignee_id = ?")
		args = append(args, f.AssigneeID)
	}
	if len(f.Statuses) > 0 {
		q.WriteString(" AND status IN (" + placeholders(len(f.Statuses)) + ")")
		for _, st := range f.Statuses {
			args = append(args, string(st))
		}
	}
	if !f.DueBefore.IsZero() {
		q.WriteString(" AND due_by IS NOT NULL AND due_by < ?")
		args = append(args, f.DueBefore.UTC())
	}
	if f.Cursor != "" {
		var c listCursor
		if err := cursor.Decode(f.Cursor, &c); err != nil {
			return todo.Page{}, err
		}
		if c.Sort != f.Sort {
			return todo.Page{}, cursor.ErrBad
		}
		cmpOp := ">"
		if spec.desc {
			cmpOp = "<"
		}
		q.WriteString(" AND (" + spec.expr + " " + cmpOp + " ? OR (" + spec.expr + " = ? AND id > ?))")
		args = append(args, c.Key, c.Key, c.ID)
	}
	dir := "ASC"
	if spec.desc {
		dir = "DESC"
	}
	q.WriteString(" ORDER BY " + spec.expr + " " + dir + ", id ASC LIMIT ?")
	args = append(args, f.Limit+1)

	rows, err := s.db.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return todo.Page{}, err
	}
	defer rows.Close()
	items := []todo.Todo{}
	for rows.Next() {
		t, err := scanTodo(rows)
		if err != nil {
			return todo.Page{}, err
		}
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return todo.Page{}, err
	}
	page := todo.Page{Items: items}
	if len(items) > f.Limit {
		page.Items = items[:f.Limit]
		last := page.Items[f.Limit-1]
		page.NextCursor = cursor.Encode(listCursor{Sort: f.Sort, Key: spec.key(last), ID: last.ID})
	}
	return page, nil
}

// AgingCounts groups open todos by age in one query. The bucket bounds are
// turned into created_at cut-offs in Go (age < max  ⇔  created_at > now - max),
// so the comparison can use the (assignee_id, status, created_at) index.
func (s *Todos) AgingCounts(ctx context.Context, assigneeID string, now time.Time) ([]int, error) {
	var q strings.Builder
	var args []any
	q.WriteString("SELECT CASE")
	for i, b := range todo.AgingBuckets {
		if b.Max == 0 {
			continue
		}
		q.WriteString(" WHEN created_at > ? THEN ")
		q.WriteString(strconv.Itoa(i))
		args = append(args, now.Add(-b.Max).UTC())
	}
	q.WriteString(" ELSE " + strconv.Itoa(len(todo.AgingBuckets)-1) + " END AS bucket, COUNT(*)")
	q.WriteString(" FROM todos WHERE assignee_id = ? AND status <> 'DONE' GROUP BY bucket")
	args = append(args, assigneeID)

	rows, err := s.db.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make([]int, len(todo.AgingBuckets))
	for rows.Next() {
		var bucket, n int
		if err := rows.Scan(&bucket, &n); err != nil {
			return nil, err
		}
		counts[bucket] = n
	}
	return counts, rows.Err()
}
