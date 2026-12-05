package mariadb

import (
	"strings"
	"testing"

	"todoapp/internal/todo"
)

// These run without a database.

func TestSchemaSplitsIntoStatements(t *testing.T) {
	var tables []string
	for _, stmt := range strings.Split(schema, ";") {
		if !hasSQL(stmt) {
			continue
		}
		if !strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS") {
			t.Errorf("statement is not an idempotent CREATE TABLE:\n%s", stmt)
		}
		fields := strings.Fields(stmt[strings.Index(stmt, "EXISTS"):])
		tables = append(tables, fields[1])
	}
	want := "users,user_identities,todos,todo_events,admin_audit"
	if got := strings.Join(tables, ","); got != want {
		t.Fatalf("tables = %s, want %s", got, want)
	}
}

func TestEscapeLike(t *testing.T) {
	if got := escapeLike(`50%_off\`); got != `50\%\_off\\` {
		t.Fatalf("escapeLike = %q", got)
	}
}

func TestScopeSQL(t *testing.T) {
	if _, _, ok := scopeSQL(todo.Scope{}); ok {
		t.Fatal("zero Scope must not produce a query")
	}
	if clause, args, ok := scopeSQL(todo.AllTodos()); !ok || clause != "" || args != nil {
		t.Fatalf("AllTodos = %q %v %v", clause, args, ok)
	}
	if clause, args, ok := scopeSQL(todo.AssignedTo("u1")); !ok || clause != " AND assignee_id = ?" || args[0] != "u1" {
		t.Fatalf("AssignedTo = %q %v %v", clause, args, ok)
	}
}

func TestSortSpecsCoverEverySort(t *testing.T) {
	for _, s := range []todo.Sort{todo.SortCreatedDesc, todo.SortCreatedAsc, todo.SortDueAsc, todo.SortDueDesc, todo.SortUpdatedAsc, todo.SortUpdatedDesc} {
		if _, ok := sortSpecs[s]; !ok {
			t.Errorf("no sort spec for %s", s)
		}
	}
	// The SQL sentinels must match the Go ones used for cursors.
	if !strings.Contains(sortSpecs[todo.SortDueAsc].expr, dueLast.Format("2006-01-02 15:04:05.000")) ||
		!strings.Contains(sortSpecs[todo.SortDueDesc].expr, dueFirst.Format("2006-01-02 15:04:05.000")) {
		t.Fatal("SQL and Go due-date sentinels differ")
	}
}
