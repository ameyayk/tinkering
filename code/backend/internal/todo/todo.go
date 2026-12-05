// Package todo holds todos, their lifecycle and the rules for who may see
// and change them.
package todo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"todoapp/internal/apperr"
)

// Status is where a todo is in its lifecycle.
type Status string

const (
	StatusCreated    Status = "CREATED"
	StatusInProgress Status = "IN_PROGRESS"
	StatusBlocked    Status = "BLOCKED"
	StatusDone       Status = "DONE"
)

// ParseStatus converts s to a Status.
func ParseStatus(s string) (Status, error) {
	switch st := Status(s); st {
	case StatusCreated, StatusInProgress, StatusBlocked, StatusDone:
		return st, nil
	}
	return "", apperr.Invalid("status", fmt.Sprintf("unknown status %q", s))
}

// transitions lists the statuses each status may move to. Nothing moves back
// to CREATED.
var transitions = map[Status][]Status{
	StatusCreated:    {StatusInProgress, StatusBlocked, StatusDone},
	StatusInProgress: {StatusBlocked, StatusDone},
	StatusBlocked:    {StatusInProgress, StatusDone},
	StatusDone:       {StatusInProgress},
}

// CanTransition reports whether a todo may move from one status to another.
func CanTransition(from, to Status) bool {
	return slices.Contains(transitions[from], to)
}

// Todo is a unit of work assigned to one user.
type Todo struct {
	ID         string
	Title      string
	Summary    string // empty means none
	Status     Status
	AssigneeID string
	CreatedBy  string
	DueBy      time.Time // zero means no due date
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int // starts at 1, +1 on every change; sent to clients as the ETag
}

// Scope limits which todos a store operation may see or change. Every store
// method takes one, so ownership is enforced at the data layer as well as in
// the service. The zero Scope matches nothing: a forgotten scope fails safe.
type Scope struct {
	assigneeID string
	all        bool
}

// AllTodos is the scope of an admin.
func AllTodos() Scope { return Scope{all: true} }

// AssignedTo is the scope of a user: only the todos assigned to them.
func AssignedTo(userID string) Scope { return Scope{assigneeID: userID} }

// Allows reports whether t is inside the scope.
func (s Scope) Allows(t Todo) bool {
	return s.all || (s.assigneeID != "" && t.AssigneeID == s.assigneeID)
}

// Assignee returns the assignee the scope is limited to. ok is false for an
// unlimited (admin) scope. Store implementations use it to build queries.
func (s Scope) Assignee() (assigneeID string, ok bool) { return s.assigneeID, !s.all }

// Sort is a list order.
type Sort string

const (
	SortCreatedDesc Sort = "-createdAt"
	SortCreatedAsc  Sort = "createdAt"
	SortDueAsc      Sort = "dueBy"
	SortDueDesc     Sort = "-dueBy"
	SortUpdatedAsc  Sort = "updatedAt"
	SortUpdatedDesc Sort = "-updatedAt"
)

// ParseSort converts s to a Sort. The empty string means SortCreatedDesc.
func ParseSort(s string) (Sort, error) {
	switch st := Sort(s); st {
	case "":
		return SortCreatedDesc, nil
	case SortCreatedDesc, SortCreatedAsc, SortDueAsc, SortDueDesc, SortUpdatedAsc, SortUpdatedDesc:
		return st, nil
	}
	return "", apperr.Invalid("sort", fmt.Sprintf("unknown sort %q", s))
}

// Compare orders two todos for the given sort. Todos without a due date
// come last in both due-date orders. Equal keys are ordered by id
// ascending. Every store must return exactly this order, so that pages
// never skip or repeat a todo; internal/store/storetest checks it.
func Compare(s Sort, a, b Todo) int {
	return cmp.Or(compareKey(s, a, b), strings.Compare(a.ID, b.ID))
}

func compareKey(s Sort, a, b Todo) int {
	switch s {
	case SortCreatedAsc:
		return a.CreatedAt.Compare(b.CreatedAt)
	case SortUpdatedAsc:
		return a.UpdatedAt.Compare(b.UpdatedAt)
	case SortUpdatedDesc:
		return b.UpdatedAt.Compare(a.UpdatedAt)
	case SortDueAsc, SortDueDesc:
		if a.DueBy.IsZero() || b.DueBy.IsZero() {
			return cmp.Compare(boolInt(a.DueBy.IsZero()), boolInt(b.DueBy.IsZero()))
		}
		if s == SortDueDesc {
			return b.DueBy.Compare(a.DueBy)
		}
		return a.DueBy.Compare(b.DueBy)
	default: // SortCreatedDesc
		return b.CreatedAt.Compare(a.CreatedAt)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Filter selects todos for a list.
type Filter struct {
	Scope      Scope
	AssigneeID string    // optional narrowing inside the scope (admin)
	Statuses   []Status  // empty means any
	DueBefore  time.Time // zero means any; otherwise DueBy < DueBefore, and todos with no due date are left out
	Sort       Sort
	Limit      int
	Cursor     string
}

// Page is one page of todos.
type Page struct {
	Items      []Todo
	NextCursor string
}

// ErrVersionMismatch is returned by Store.Update when the stored version is
// not the expected one.
var ErrVersionMismatch = errors.New("todo: version mismatch")

// Store persists todos. A todo outside the given scope is reported as
// apperr.ErrNotFound, exactly as if it did not exist.
type Store interface {
	Create(ctx context.Context, t Todo) error
	Get(ctx context.Context, scope Scope, id string) (Todo, error)
	// Update replaces the todo if its stored version is expectedVersion.
	Update(ctx context.Context, scope Scope, t Todo, expectedVersion int) error
	Delete(ctx context.Context, scope Scope, id string) error
	List(ctx context.Context, f Filter) (Page, error)
	// AgingCounts counts the assignee's todos that are not DONE, one count
	// per entry of AgingBuckets, measuring age at now.
	AgingCounts(ctx context.Context, assigneeID string, now time.Time) ([]int, error)
}

const day = 24 * time.Hour

// Bucket is one aging range: Min <= age < Max. Max 0 means no upper bound.
type Bucket struct {
	Label    string
	Min, Max time.Duration
}

// AgingBuckets are the ranges of the admin aging report, in order.
var AgingBuckets = []Bucket{
	{"0-1d", 0, day},
	{"1-3d", day, 3 * day},
	{"3-7d", 3 * day, 7 * day},
	{"7-14d", 7 * day, 14 * day},
	{"14-30d", 14 * day, 30 * day},
	{"30d+", 30 * day, 0},
}

// BucketIndex returns the index in AgingBuckets for a todo of the given age.
// A negative age (clock skew) counts as the first bucket.
func BucketIndex(age time.Duration) int {
	for i, b := range AgingBuckets {
		if b.Max == 0 || age < b.Max {
			return i
		}
	}
	return len(AgingBuckets) - 1
}
