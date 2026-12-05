// Package storetest holds contract tests that every store implementation
// must pass: the in-memory stores, MariaDB and the Aerospike blacklist.
// Running the same suite against each keeps them interchangeable.
package storetest

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/id"
	"todoapp/internal/revocation"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

// now is a fixed, millisecond-precise reference time for the tests.
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// Users runs the user.Store contract. newStore must return an empty store.
func Users(t *testing.T, newStore func(t *testing.T) user.Store) {
	t.Run("create and get", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		u := user.User{ID: id.New(), Email: "jane@example.com", UserName: "jane", Role: user.RoleUser, CreatedAt: now(), UpdatedAt: now()}
		must(t, s.Create(ctx, u))
		for name, get := range map[string]func() (user.User, error){
			"by id":        func() (user.User, error) { return s.Get(ctx, u.ID) },
			"by email":     func() (user.User, error) { return s.GetByEmail(ctx, u.Email) },
			"by user name": func() (user.User, error) { return s.GetByUserName(ctx, u.UserName) },
		} {
			got, err := get()
			if err != nil || !sameUser(got, u) {
				t.Errorf("%s: got %+v, %v; want %+v", name, got, err, u)
			}
		}
		if _, err := s.Get(ctx, id.New()); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("missing user: err = %v, want ErrNotFound", err)
		}
	})

	t.Run("admin keeps password hash", func(t *testing.T) {
		s := newStore(t)
		u := user.User{ID: id.New(), Email: "a@x.com", UserName: "root", Role: user.RoleAdmin, PasswordHash: "pbkdf2-sha256$1$x$y", CreatedAt: now(), UpdatedAt: now()}
		must(t, s.Create(t.Context(), u))
		got, err := s.Get(t.Context(), u.ID)
		if err != nil || got.PasswordHash != u.PasswordHash {
			t.Fatalf("got %+v, %v", got, err)
		}
	})

	t.Run("duplicates", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		must(t, s.Create(ctx, user.User{ID: id.New(), Email: "a@x.com", UserName: "a", Role: user.RoleUser, CreatedAt: now(), UpdatedAt: now()}))
		for name, u := range map[string]user.User{
			"same email":     {ID: id.New(), Email: "a@x.com", UserName: "b", Role: user.RoleUser, CreatedAt: now(), UpdatedAt: now()},
			"same user name": {ID: id.New(), Email: "b@x.com", UserName: "a", Role: user.RoleUser, CreatedAt: now(), UpdatedAt: now()},
		} {
			if err := s.Create(ctx, u); !errors.Is(err, user.ErrDuplicate) {
				t.Errorf("%s: err = %v, want ErrDuplicate", name, err)
			}
		}
	})

	t.Run("identities", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		u := user.User{ID: id.New(), Email: "a@x.com", UserName: "a", Role: user.RoleUser, CreatedAt: now(), UpdatedAt: now()}
		must(t, s.Create(ctx, u))
		ident := user.Identity{Provider: "google", Subject: "sub-1", UserID: u.ID, CreatedAt: now(), LastLoginAt: now()}
		must(t, s.LinkIdentity(ctx, ident))
		ident.LastLoginAt = ident.LastLoginAt.Add(time.Hour)
		must(t, s.LinkIdentity(ctx, ident)) // a second sign-in updates, not fails
		got, err := s.GetByIdentity(ctx, "google", "sub-1")
		if err != nil || got.ID != u.ID {
			t.Fatalf("GetByIdentity = %+v, %v", got, err)
		}
		if _, err := s.GetByIdentity(ctx, "github", "sub-1"); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("other provider: err = %v, want ErrNotFound", err)
		}
		err = s.LinkIdentity(ctx, user.Identity{Provider: "github", Subject: "x", UserID: id.New(), CreatedAt: now(), LastLoginAt: now()})
		if !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("unknown user: err = %v, want ErrNotFound", err)
		}
	})

	t.Run("list", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		for _, n := range []string{"carol", "alice", "bob", "alex", "dave"} {
			must(t, s.Create(ctx, user.User{ID: id.New(), Email: n + "@x.com", UserName: n, Role: user.RoleUser, CreatedAt: now(), UpdatedAt: now()}))
		}
		var names []string
		c := ""
		for {
			p, err := s.List(ctx, user.ListParams{Limit: 2, Cursor: c})
			must(t, err)
			for _, u := range p.Items {
				names = append(names, u.UserName)
			}
			if p.NextCursor == "" {
				break
			}
			c = p.NextCursor
		}
		if fmt.Sprint(names) != "[alex alice bob carol dave]" {
			t.Errorf("paged list = %v", names)
		}
		p, err := s.List(ctx, user.ListParams{Query: "al", Limit: 10})
		must(t, err)
		if len(p.Items) != 2 {
			t.Errorf("query al: %d users, want 2", len(p.Items))
		}
		if _, err := s.List(ctx, user.ListParams{Limit: 2, Cursor: "!!"}); err == nil {
			t.Error("malformed cursor accepted")
		}
	})
}

func sameUser(a, b user.User) bool {
	return a.ID == b.ID && a.Email == b.Email && a.UserName == b.UserName && a.Role == b.Role &&
		a.PasswordHash == b.PasswordHash && a.CreatedAt.Equal(b.CreatedAt)
}

// Todos runs the todo.Store contract. newStore returns an empty store plus
// a function that creates a user, for stores with foreign keys.
func Todos(t *testing.T, newStore func(t *testing.T) (todo.Store, func(t *testing.T) string)) {
	mk := func(assignee string, mod func(*todo.Todo)) todo.Todo {
		td := todo.Todo{
			ID: id.New(), Title: "t", Status: todo.StatusCreated, AssigneeID: assignee, CreatedBy: assignee,
			CreatedAt: now(), UpdatedAt: now(), Version: 1,
		}
		if mod != nil {
			mod(&td)
		}
		return td
	}

	t.Run("create, get and scope", func(t *testing.T) {
		s, newUser := newStore(t)
		ctx := t.Context()
		alice, bob := newUser(t), newUser(t)
		td := mk(alice, func(td *todo.Todo) {
			td.Summary = "details"
			td.DueBy = now().Add(48 * time.Hour)
		})
		must(t, s.Create(ctx, td))

		for name, sc := range map[string]todo.Scope{"assignee": todo.AssignedTo(alice), "admin": todo.AllTodos()} {
			got, err := s.Get(ctx, sc, td.ID)
			if err != nil || !sameTodo(got, td) {
				t.Errorf("%s: got %+v, %v; want %+v", name, got, err, td)
			}
		}
		for name, sc := range map[string]todo.Scope{"other user": todo.AssignedTo(bob), "zero scope": {}} {
			if _, err := s.Get(ctx, sc, td.ID); !errors.Is(err, apperr.ErrNotFound) {
				t.Errorf("%s: err = %v, want ErrNotFound", name, err)
			}
		}
		// Empty summary and no due date survive a round trip.
		bare := mk(alice, nil)
		must(t, s.Create(ctx, bare))
		got, err := s.Get(ctx, todo.AllTodos(), bare.ID)
		if err != nil || got.Summary != "" || !got.DueBy.IsZero() {
			t.Errorf("bare todo = %+v, %v", got, err)
		}
	})

	t.Run("update and delete", func(t *testing.T) {
		s, newUser := newStore(t)
		ctx := t.Context()
		alice, bob := newUser(t), newUser(t)
		td := mk(alice, nil)
		must(t, s.Create(ctx, td))

		next := td
		next.Title, next.Status, next.Version, next.UpdatedAt = "new", todo.StatusBlocked, 2, now().Add(time.Second)
		if err := s.Update(ctx, todo.AssignedTo(bob), next, 1); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("out of scope: err = %v, want ErrNotFound", err)
		}
		if err := s.Update(ctx, todo.AssignedTo(alice), next, 7); !errors.Is(err, todo.ErrVersionMismatch) {
			t.Errorf("stale version: err = %v, want ErrVersionMismatch", err)
		}
		must(t, s.Update(ctx, todo.AssignedTo(alice), next, 1))
		got, _ := s.Get(ctx, todo.AllTodos(), td.ID)
		if !sameTodo(got, next) {
			t.Errorf("after update: %+v, want %+v", got, next)
		}

		// Reassignment: the scope is checked against the stored assignee.
		moved := next
		moved.AssigneeID, moved.Version = bob, 3
		must(t, s.Update(ctx, todo.AllTodos(), moved, 2))
		if _, err := s.Get(ctx, todo.AssignedTo(alice), td.ID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("old assignee still sees it: %v", err)
		}

		missing := mk(alice, nil)
		if err := s.Update(ctx, todo.AllTodos(), missing, 1); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("missing: err = %v, want ErrNotFound", err)
		}
		if err := s.Delete(ctx, todo.AssignedTo(alice), td.ID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("delete out of scope: err = %v", err)
		}
		must(t, s.Delete(ctx, todo.AssignedTo(bob), td.ID))
		if _, err := s.Get(ctx, todo.AllTodos(), td.ID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("after delete: err = %v", err)
		}
	})

	t.Run("list order, filters and pages", func(t *testing.T) {
		s, newUser := newStore(t)
		ctx := t.Context()
		alice, bob := newUser(t), newUser(t)
		base := now().Add(-time.Hour)
		var mine []todo.Todo
		statuses := []todo.Status{todo.StatusCreated, todo.StatusInProgress, todo.StatusBlocked, todo.StatusDone}
		for i := range 9 {
			td := mk(alice, func(td *todo.Todo) {
				td.Status = statuses[i%4]
				td.CreatedAt = base.Add(time.Duration(i%3) * time.Minute) // repeated keys test the id tie-break
				td.UpdatedAt = base.Add(time.Duration(9-i) * time.Minute)
				if i%3 != 0 { // a third have no due date
					td.DueBy = base.Add(time.Duration(i%4) * 24 * time.Hour)
				}
			})
			must(t, s.Create(ctx, td))
			mine = append(mine, td)
		}
		must(t, s.Create(ctx, mk(bob, nil)))

		sorts := []todo.Sort{todo.SortCreatedDesc, todo.SortCreatedAsc, todo.SortDueAsc, todo.SortDueDesc, todo.SortUpdatedAsc, todo.SortUpdatedDesc}
		for _, sort := range sorts {
			want := slices.Clone(mine)
			slices.SortFunc(want, func(a, b todo.Todo) int { return todo.Compare(sort, a, b) })
			got := listAll(t, s, todo.Filter{Scope: todo.AssignedTo(alice), Sort: sort, Limit: 2})
			if !slices.Equal(ids(got), ids(want)) {
				t.Errorf("sort %s:\n got %v\nwant %v", sort, ids(got), ids(want))
			}
		}

		count := func(f todo.Filter) int {
			f.Sort, f.Limit = todo.SortCreatedDesc, 100
			return len(listAll(t, s, f))
		}
		cutoff := base.Add(48 * time.Hour)
		wantDue := 0
		for _, td := range mine {
			if !td.DueBy.IsZero() && td.DueBy.Before(cutoff) {
				wantDue++
			}
		}
		checks := []struct {
			name string
			f    todo.Filter
			want int
		}{
			{"zero scope", todo.Filter{}, 0},
			{"admin sees all", todo.Filter{Scope: todo.AllTodos()}, 10},
			{"admin narrows", todo.Filter{Scope: todo.AllTodos(), AssigneeID: bob}, 1},
			{"one status", todo.Filter{Scope: todo.AssignedTo(alice), Statuses: []todo.Status{todo.StatusBlocked}}, 2},
			{"two statuses", todo.Filter{Scope: todo.AssignedTo(alice), Statuses: []todo.Status{todo.StatusCreated, todo.StatusDone}}, 5},
			{"due before", todo.Filter{Scope: todo.AssignedTo(alice), DueBefore: cutoff}, wantDue},
		}
		for _, c := range checks {
			if got := count(c.f); got != c.want {
				t.Errorf("%s: %d todos, want %d", c.name, got, c.want)
			}
		}
		if _, err := s.List(ctx, todo.Filter{Scope: todo.AllTodos(), Sort: todo.SortCreatedDesc, Limit: 2, Cursor: "!!"}); err == nil {
			t.Error("malformed cursor accepted")
		}
	})

	t.Run("aging counts", func(t *testing.T) {
		s, newUser := newStore(t)
		ctx := t.Context()
		alice, bob := newUser(t), newUser(t)
		ref := now()
		day := 24 * time.Hour
		add := func(owner string, age time.Duration, st todo.Status) {
			must(t, s.Create(ctx, mk(owner, func(td *todo.Todo) { td.CreatedAt, td.Status = ref.Add(-age), st })))
		}
		add(alice, time.Hour, todo.StatusCreated)
		add(alice, day-time.Second, todo.StatusBlocked)
		add(alice, day, todo.StatusInProgress) // exactly 1 day: second bucket
		add(alice, 10*day, todo.StatusCreated)
		add(alice, 31*day, todo.StatusCreated)
		add(alice, 31*day, todo.StatusDone) // not counted
		add(bob, 2*day, todo.StatusCreated) // someone else's
		got, err := s.AgingCounts(ctx, alice, ref)
		must(t, err)
		if want := []int{2, 1, 0, 1, 0, 1}; !slices.Equal(got, want) {
			t.Errorf("counts = %v, want %v", got, want)
		}
	})
}

func listAll(t *testing.T, s todo.Store, f todo.Filter) []todo.Todo {
	t.Helper()
	var out []todo.Todo
	for range 100 {
		p, err := s.List(t.Context(), f)
		must(t, err)
		out = append(out, p.Items...)
		if p.NextCursor == "" {
			return out
		}
		f.Cursor = p.NextCursor
	}
	t.Fatal("pagination did not end")
	return nil
}

func ids(ts []todo.Todo) []string {
	out := make([]string, len(ts))
	for i, td := range ts {
		out[i] = td.ID
	}
	return out
}

func sameTodo(a, b todo.Todo) bool {
	return a.ID == b.ID && a.Title == b.Title && a.Summary == b.Summary && a.Status == b.Status &&
		a.AssigneeID == b.AssigneeID && a.CreatedBy == b.CreatedBy && a.DueBy.Equal(b.DueBy) &&
		a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt) && a.Version == b.Version
}

// Blacklist is a store that is both a revocation.Reader and a revocation.Writer.
type Blacklist interface {
	revocation.Reader
	revocation.Writer
}

// Revocations runs the blacklist contract. newStore must return an empty store.
func Revocations(t *testing.T, newStore func(t *testing.T) Blacklist) {
	t.Run("token", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		ref := now()
		e := revocation.TokenEntry{TokenID: id.New(), UserID: id.New(), Reason: "stolen", RevokedBy: id.New(), RevokedAt: ref, ExpiresAt: ref.Add(time.Hour)}
		must(t, s.RevokeToken(ctx, e))

		st, err := s.Lookup(ctx, e.TokenID, id.New())
		if err != nil || !st.TokenRevoked || !st.UserRevokedBefore.IsZero() {
			t.Errorf("Lookup = %+v, %v", st, err)
		}
		st, err = s.Lookup(ctx, id.New(), id.New())
		if err != nil || st.TokenRevoked {
			t.Errorf("clean Lookup = %+v, %v", st, err)
		}
		got, err := s.GetToken(ctx, e.TokenID)
		if err != nil || got.TokenID != e.TokenID || got.UserID != e.UserID || got.Reason != e.Reason ||
			got.RevokedBy != e.RevokedBy || !got.RevokedAt.Equal(e.RevokedAt) || !got.ExpiresAt.Equal(e.ExpiresAt) {
			t.Errorf("GetToken = %+v, %v; want %+v", got, err, e)
		}
		snap, err := s.Snapshot(ctx)
		if err != nil || !snap.Tokens[e.TokenID].Equal(e.ExpiresAt) {
			t.Errorf("Snapshot = %+v, %v", snap, err)
		}

		must(t, s.RestoreToken(ctx, e.TokenID))
		if err := s.RestoreToken(ctx, e.TokenID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("second restore: err = %v, want ErrNotFound", err)
		}
		if _, err := s.GetToken(ctx, e.TokenID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("GetToken after restore: err = %v", err)
		}
	})

	t.Run("user", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		ref := now()
		e := revocation.UserEntry{UserID: id.New(), RevokedBefore: ref.Truncate(time.Second), RevokedBy: id.New(), RevokedAt: ref, ExpiresAt: ref.Add(time.Hour)}
		must(t, s.RevokeUser(ctx, e))
		st, err := s.Lookup(ctx, id.New(), e.UserID)
		if err != nil || st.TokenRevoked || !st.UserRevokedBefore.Equal(e.RevokedBefore) {
			t.Errorf("Lookup = %+v, %v", st, err)
		}
		got, err := s.GetUser(ctx, e.UserID)
		if err != nil || !got.RevokedBefore.Equal(e.RevokedBefore) || got.Reason != "" {
			t.Errorf("GetUser = %+v, %v", got, err)
		}
		snap, err := s.Snapshot(ctx)
		if err != nil || !snap.Users[e.UserID].RevokedBefore.Equal(e.RevokedBefore) {
			t.Errorf("Snapshot = %+v, %v", snap, err)
		}
		must(t, s.RestoreUser(ctx, e.UserID))
		if err := s.RestoreUser(ctx, e.UserID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("second restore: err = %v", err)
		}
	})

	t.Run("list", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		owner := id.New()
		ref := now()
		var want []string
		for i := range 5 {
			e := revocation.TokenEntry{TokenID: id.New(), RevokedBy: id.New(), RevokedAt: ref.Add(time.Duration(i) * time.Second), ExpiresAt: ref.Add(time.Hour)}
			if i%2 == 0 {
				e.UserID = owner
				want = append(want, e.TokenID)
			}
			must(t, s.RevokeToken(ctx, e))
		}
		var got []string
		c := ""
		for {
			items, next, err := s.ListTokens(ctx, owner, 2, c)
			must(t, err)
			for _, e := range items {
				got = append(got, e.TokenID)
			}
			if next == "" {
				break
			}
			c = next
		}
		slices.Reverse(want) // newest first
		if !slices.Equal(got, want) {
			t.Errorf("ListTokens = %v, want %v", got, want)
		}
		all, _, err := s.ListTokens(ctx, "", 100, "")
		if err != nil || len(all) != 5 {
			t.Errorf("all tokens: %d, %v", len(all), err)
		}
		must(t, s.RevokeUser(ctx, revocation.UserEntry{UserID: owner, RevokedBefore: ref.Truncate(time.Second), RevokedBy: id.New(), RevokedAt: ref, ExpiresAt: ref.Add(time.Hour)}))
		users, _, err := s.ListUsers(ctx, 10, "")
		if err != nil || len(users) != 1 || users[0].UserID != owner {
			t.Errorf("ListUsers = %+v, %v", users, err)
		}
	})

	t.Run("expiry", func(t *testing.T) {
		s := newStore(t)
		ctx := t.Context()
		ref := now()
		tok := revocation.TokenEntry{TokenID: id.New(), RevokedBy: id.New(), RevokedAt: ref, ExpiresAt: ref.Add(time.Second)}
		usr := revocation.UserEntry{UserID: id.New(), RevokedBefore: ref.Truncate(time.Second), RevokedBy: id.New(), RevokedAt: ref, ExpiresAt: ref.Add(time.Second)}
		must(t, s.RevokeToken(ctx, tok))
		must(t, s.RevokeUser(ctx, usr))
		// Aerospike TTLs have one-second granularity, so allow a few seconds.
		deadline := time.Now().Add(5 * time.Second)
		for {
			st, err := s.Lookup(ctx, tok.TokenID, usr.UserID)
			must(t, err)
			if !st.TokenRevoked && st.UserRevokedBefore.IsZero() {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("entries did not expire: %+v", st)
			}
			time.Sleep(200 * time.Millisecond)
		}
		snap, err := s.Snapshot(ctx)
		must(t, err)
		if _, ok := snap.Tokens[tok.TokenID]; ok {
			t.Error("expired token in snapshot")
		}
		if _, err := s.GetToken(ctx, tok.TokenID); !errors.Is(err, apperr.ErrNotFound) {
			t.Errorf("GetToken after expiry: err = %v", err)
		}
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
