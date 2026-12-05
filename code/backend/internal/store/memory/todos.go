package memory

import (
	"context"
	"slices"
	"sync"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/store/cursor"
	"todoapp/internal/todo"
)

// Todos is an in-memory todo.Store.
type Todos struct {
	mu   sync.RWMutex
	byID map[string]todo.Todo
}

// NewTodos returns an empty store.
func NewTodos() *Todos { return &Todos{byID: map[string]todo.Todo{}} }

var _ todo.Store = (*Todos)(nil)

func (s *Todos) Create(_ context.Context, t todo.Todo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[t.ID] = t
	return nil
}

func (s *Todos) Get(_ context.Context, scope todo.Scope, id string) (todo.Todo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.byID[id]
	if !ok || !scope.Allows(t) {
		return todo.Todo{}, apperr.ErrNotFound
	}
	return t, nil
}

func (s *Todos) Update(_ context.Context, scope todo.Scope, t todo.Todo, expectedVersion int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.byID[t.ID]
	if !ok || !scope.Allows(cur) {
		return apperr.ErrNotFound
	}
	if cur.Version != expectedVersion {
		return todo.ErrVersionMismatch
	}
	s.byID[t.ID] = t
	return nil
}

func (s *Todos) Delete(_ context.Context, scope todo.Scope, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.byID[id]
	if !ok || !scope.Allows(t) {
		return apperr.ErrNotFound
	}
	delete(s.byID, id)
	return nil
}

func (s *Todos) List(_ context.Context, f todo.Filter) (todo.Page, error) {
	s.mu.RLock()
	var items []todo.Todo
	for _, t := range s.byID {
		if matches(t, f) {
			items = append(items, t)
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(items, func(a, b todo.Todo) int { return todo.Compare(f.Sort, a, b) })
	out, next, err := cursor.Offset(items, f.Cursor, f.Limit)
	return todo.Page{Items: out, NextCursor: next}, err
}

func matches(t todo.Todo, f todo.Filter) bool {
	switch {
	case !f.Scope.Allows(t):
		return false
	case f.AssigneeID != "" && t.AssigneeID != f.AssigneeID:
		return false
	case len(f.Statuses) > 0 && !slices.Contains(f.Statuses, t.Status):
		return false
	case !f.DueBefore.IsZero() && (t.DueBy.IsZero() || !t.DueBy.Before(f.DueBefore)):
		return false
	}
	return true
}

func (s *Todos) AgingCounts(_ context.Context, assigneeID string, now time.Time) ([]int, error) {
	counts := make([]int, len(todo.AgingBuckets))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.byID {
		if t.AssigneeID == assigneeID && t.Status != todo.StatusDone {
			counts[todo.BucketIndex(now.Sub(t.CreatedAt))]++
		}
	}
	return counts, nil
}
