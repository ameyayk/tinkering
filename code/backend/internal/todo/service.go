package todo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"todoapp/internal/apperr"
	"todoapp/internal/audit"
	"todoapp/internal/id"
	"todoapp/internal/user"
)

const (
	DefaultLimit = 25
	MaxLimit     = 100

	maxTitleLen   = 200
	maxSummaryLen = 5000
	maxRetries    = 3
)

var (
	errAssigneeNotAllowed = apperr.New(apperr.KindForbidden, "ASSIGNEE_NOT_ALLOWED",
		"you can only work with todos assigned to yourself")
	errUnchanged = errors.New("todo: unchanged")
)

// UserGetter looks up users. *user.Service satisfies it.
type UserGetter interface {
	Get(ctx context.Context, id string) (user.User, error)
}

// Service applies the todo rules: who may see, create and change what.
type Service struct {
	store Store
	users UserGetter
	audit audit.Log
	now   func() time.Time
}

// NewService returns a Service.
func NewService(store Store, users UserGetter, log audit.Log) *Service {
	return &Service{store: store, users: users, audit: log, now: Now}
}

// Now returns the current UTC time at millisecond precision, the precision
// every store keeps. Times a service returns then match what a later read
// returns.
func Now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// scopeFor is the only place a Scope is built from an actor.
func scopeFor(a user.Actor) Scope {
	if a.IsAdmin() {
		return AllTodos()
	}
	return AssignedTo(a.ID)
}

// CreateInput is the data for a new todo.
type CreateInput struct {
	Title      string
	Summary    string
	DueBy      time.Time
	AssigneeID string // empty means the caller
}

// Create adds a todo with status CREATED. A USER can only assign it to
// themselves; an ADMIN can assign it to anyone.
func (s *Service) Create(ctx context.Context, a user.Actor, in CreateInput) (Todo, error) {
	title, err := cleanTitle(in.Title)
	if err != nil {
		return Todo{}, err
	}
	if err := checkSummary(in.Summary); err != nil {
		return Todo{}, err
	}
	assignee := cmp.Or(in.AssigneeID, a.ID)
	if assignee != a.ID {
		if !a.IsAdmin() {
			return Todo{}, errAssigneeNotAllowed
		}
		if err := s.userExists(ctx, assignee); err != nil {
			return Todo{}, err
		}
	}
	now := s.now().UTC()
	t := Todo{
		ID:         id.New(),
		Title:      title,
		Summary:    in.Summary,
		Status:     StatusCreated,
		AssigneeID: assignee,
		CreatedBy:  a.ID,
		DueBy:      utcOrZero(in.DueBy),
		CreatedAt:  now,
		UpdatedAt:  now,
		Version:    1,
	}
	if err := s.store.Create(ctx, t); err != nil {
		return Todo{}, err
	}
	return t, nil
}

// Get returns one todo. A USER gets apperr.ErrNotFound for a todo that is
// not theirs.
func (s *Service) Get(ctx context.Context, a user.Actor, todoID string) (Todo, error) {
	if !id.Valid(todoID) {
		return Todo{}, apperr.ErrNotFound
	}
	return s.store.Get(ctx, scopeFor(a), todoID)
}

// ListInput selects todos.
type ListInput struct {
	Statuses   []Status
	DueBefore  time.Time
	AssigneeID string // admin: narrow to one user; USER: must be empty or themselves
	Sort       Sort
	Limit      int
	Cursor     string
}

// List returns a page of todos. A USER only ever sees their own todos and
// gets 403 for asking about anyone else's.
func (s *Service) List(ctx context.Context, a user.Actor, in ListInput) (Page, error) {
	f := Filter{
		Statuses:  in.Statuses,
		DueBefore: in.DueBefore,
		Sort:      cmp.Or(in.Sort, SortCreatedDesc),
		Limit:     clampLimit(in.Limit),
		Cursor:    in.Cursor,
		Scope:     scopeFor(a),
	}
	if a.IsAdmin() {
		f.AssigneeID = in.AssigneeID
	} else if in.AssigneeID != "" && in.AssigneeID != a.ID {
		return Page{}, errAssigneeNotAllowed
	}
	return s.store.List(ctx, f)
}

// Patch holds the fields to change. A nil pointer means "leave as is".
type Patch struct {
	Title      *string
	Summary    *string // "" clears it
	DueBy      *time.Time
	ClearDueBy bool
}

// Update changes a todo's details. ifMatch is the version the client last
// read, or 0 to skip the check.
func (s *Service) Update(ctx context.Context, a user.Actor, todoID string, ifMatch int, p Patch) (Todo, error) {
	var title string
	if p.Title != nil {
		var err error
		if title, err = cleanTitle(*p.Title); err != nil {
			return Todo{}, err
		}
	}
	if p.Summary != nil {
		if err := checkSummary(*p.Summary); err != nil {
			return Todo{}, err
		}
	}
	return s.mutate(ctx, scopeFor(a), todoID, ifMatch, func(t *Todo) error {
		if p.Title != nil {
			t.Title = title
		}
		if p.Summary != nil {
			t.Summary = *p.Summary
		}
		switch {
		case p.ClearDueBy:
			t.DueBy = time.Time{}
		case p.DueBy != nil:
			t.DueBy = utcOrZero(*p.DueBy)
		}
		return nil
	})
}

// ChangeStatus moves a todo through its lifecycle. Setting the current status
// again changes nothing and succeeds.
func (s *Service) ChangeStatus(ctx context.Context, a user.Actor, todoID string, ifMatch int, to Status) (Todo, error) {
	return s.mutate(ctx, scopeFor(a), todoID, ifMatch, func(t *Todo) error {
		if t.Status == to {
			return errUnchanged
		}
		if !CanTransition(t.Status, to) {
			return apperr.New(apperr.KindConflict, "INVALID_STATUS_TRANSITION",
				fmt.Sprintf("cannot move a todo from %s to %s", t.Status, to))
		}
		t.Status = to
		return nil
	})
}

// Reassign moves a todo to another user. Admin only.
func (s *Service) Reassign(ctx context.Context, a user.Actor, todoID string, ifMatch int, assigneeID string) (Todo, error) {
	if !a.IsAdmin() {
		return Todo{}, apperr.ErrForbidden
	}
	if err := s.userExists(ctx, assigneeID); err != nil {
		return Todo{}, err
	}
	var from string
	t, err := s.mutate(ctx, AllTodos(), todoID, ifMatch, func(t *Todo) error {
		from = t.AssigneeID
		if from == assigneeID {
			return errUnchanged
		}
		t.AssigneeID = assigneeID
		return nil
	})
	if err != nil || from == assigneeID {
		return t, err
	}
	err = s.audit.Record(ctx, audit.Entry{
		ActorID:  a.ID,
		Action:   audit.TodoReassigned,
		TargetID: todoID,
		Reason:   fmt.Sprintf("from %s to %s", from, assigneeID),
		At:       t.UpdatedAt,
	})
	if err != nil {
		return Todo{}, fmt.Errorf("todo: reassigned but audit failed: %w", err)
	}
	return t, nil
}

// Delete removes a todo. A USER can only delete their own.
func (s *Service) Delete(ctx context.Context, a user.Actor, todoID string) error {
	if !id.Valid(todoID) {
		return apperr.ErrNotFound
	}
	return s.store.Delete(ctx, scopeFor(a), todoID)
}

// AgingReport counts a user's open todos by age. Admin only.
type AgingReport struct {
	User        user.User
	GeneratedAt time.Time
	TotalOpen   int
	Counts      []int // one per AgingBuckets entry
}

// AgingReport builds the aging report for one user. Admin only.
func (s *Service) AgingReport(ctx context.Context, a user.Actor, userID string) (AgingReport, error) {
	if !a.IsAdmin() {
		return AgingReport{}, apperr.ErrForbidden
	}
	if !id.Valid(userID) {
		return AgingReport{}, apperr.Invalid("userId", "must be a UUID")
	}
	u, err := s.users.Get(ctx, userID)
	if err != nil {
		return AgingReport{}, err
	}
	now := s.now().UTC()
	counts, err := s.store.AgingCounts(ctx, userID, now)
	if err != nil {
		return AgingReport{}, err
	}
	total := 0
	for _, c := range counts {
		total += c
	}
	return AgingReport{User: u, GeneratedAt: now, TotalOpen: total, Counts: counts}, nil
}

// mutate reads the todo, applies fn and writes it back under optimistic
// locking. With an If-Match version a clash returns apperr.ErrStale.
// Without one, the change is retried a few times. If fn returns
// errUnchanged, nothing is written and the current todo is returned.
func (s *Service) mutate(ctx context.Context, scope Scope, todoID string, ifMatch int, fn func(*Todo) error) (Todo, error) {
	if !id.Valid(todoID) {
		return Todo{}, apperr.ErrNotFound
	}
	for attempt := 1; ; attempt++ {
		cur, err := s.store.Get(ctx, scope, todoID)
		if err != nil {
			return Todo{}, err
		}
		if ifMatch != 0 && cur.Version != ifMatch {
			return Todo{}, apperr.ErrStale
		}
		next := cur
		if err := fn(&next); errors.Is(err, errUnchanged) {
			return cur, nil
		} else if err != nil {
			return Todo{}, err
		}
		next.Version = cur.Version + 1
		next.UpdatedAt = s.now().UTC()
		err = s.store.Update(ctx, scope, next, cur.Version)
		switch {
		case err == nil:
			return next, nil
		case !errors.Is(err, ErrVersionMismatch):
			return Todo{}, err
		case ifMatch != 0 || attempt == maxRetries:
			return Todo{}, apperr.ErrStale
		}
	}
}

func (s *Service) userExists(ctx context.Context, userID string) error {
	if !id.Valid(userID) {
		return apperr.Invalid("assigneeId", "must be a UUID")
	}
	_, err := s.users.Get(ctx, userID)
	if errors.Is(err, apperr.ErrNotFound) {
		return apperr.Invalid("assigneeId", "no such user")
	}
	return err
}

func cleanTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	switch n := utf8.RuneCountInString(title); {
	case n == 0:
		return "", apperr.Invalid("title", "must not be empty")
	case n > maxTitleLen:
		return "", apperr.Invalid("title", fmt.Sprintf("must be at most %d characters", maxTitleLen))
	}
	return title, nil
}

func checkSummary(summary string) error {
	if utf8.RuneCountInString(summary) > maxSummaryLen {
		return apperr.Invalid("summary", fmt.Sprintf("must be at most %d characters", maxSummaryLen))
	}
	return nil
}

func utcOrZero(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC()
}

func clampLimit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	return min(n, MaxLimit)
}
