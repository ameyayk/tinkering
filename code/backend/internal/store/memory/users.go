package memory

import (
	"context"
	"slices"
	"strings"
	"sync"

	"todoapp/internal/apperr"
	"todoapp/internal/store/cursor"
	"todoapp/internal/user"
)

// Users is an in-memory user.Store.
type Users struct {
	mu         sync.RWMutex
	byID       map[string]user.User
	identities map[string]user.Identity // key: provider + ":" + subject
}

// NewUsers returns an empty store.
func NewUsers() *Users {
	return &Users{byID: map[string]user.User{}, identities: map[string]user.Identity{}}
}

var _ user.Store = (*Users)(nil)

func (s *Users) Get(_ context.Context, id string) (user.User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.byID[id]
	if !ok {
		return user.User{}, apperr.ErrNotFound
	}
	return u, nil
}

func (s *Users) GetByEmail(_ context.Context, email string) (user.User, error) {
	return s.find(func(u user.User) bool { return u.Email == strings.ToLower(email) })
}

func (s *Users) GetByUserName(_ context.Context, userName string) (user.User, error) {
	return s.find(func(u user.User) bool { return u.UserName == userName })
}

func (s *Users) GetByIdentity(ctx context.Context, provider, subject string) (user.User, error) {
	s.mu.RLock()
	ident, ok := s.identities[provider+":"+subject]
	s.mu.RUnlock()
	if !ok {
		return user.User{}, apperr.ErrNotFound
	}
	return s.Get(ctx, ident.UserID)
}

func (s *Users) find(match func(user.User) bool) (user.User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.byID {
		if match(u) {
			return u, nil
		}
	}
	return user.User{}, apperr.ErrNotFound
}

func (s *Users) Create(_ context.Context, u user.User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[u.ID]; ok {
		return user.ErrDuplicate
	}
	for _, other := range s.byID {
		if other.Email == u.Email || other.UserName == u.UserName {
			return user.ErrDuplicate
		}
	}
	s.byID[u.ID] = u
	return nil
}

func (s *Users) LinkIdentity(_ context.Context, ident user.Identity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[ident.UserID]; !ok {
		return apperr.ErrNotFound
	}
	key := ident.Provider + ":" + ident.Subject
	if old, ok := s.identities[key]; ok {
		old.LastLoginAt = ident.LastLoginAt
		s.identities[key] = old
		return nil
	}
	s.identities[key] = ident
	return nil
}

func (s *Users) List(_ context.Context, p user.ListParams) (user.Page, error) {
	s.mu.RLock()
	var items []user.User
	for _, u := range s.byID {
		if p.Query == "" || strings.HasPrefix(u.Email, p.Query) || strings.HasPrefix(strings.ToLower(u.UserName), p.Query) {
			items = append(items, u)
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(items, func(a, b user.User) int { return strings.Compare(a.UserName, b.UserName) })
	out, next, err := cursor.Offset(items, p.Cursor, p.Limit)
	return user.Page{Items: out, NextCursor: next}, err
}
