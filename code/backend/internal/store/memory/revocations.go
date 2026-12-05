package memory

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/revocation"
	"todoapp/internal/store/cursor"
)

// Revocations is an in-memory blacklist. Like Aerospike record TTLs, an entry
// is invisible once its ExpiresAt has passed.
type Revocations struct {
	mu     sync.RWMutex
	tokens map[string]revocation.TokenEntry
	users  map[string]revocation.UserEntry
	now    func() time.Time
}

// NewRevocations returns an empty blacklist.
func NewRevocations() *Revocations {
	return &Revocations{
		tokens: map[string]revocation.TokenEntry{},
		users:  map[string]revocation.UserEntry{},
		now:    time.Now,
	}
}

var (
	_ revocation.Reader = (*Revocations)(nil)
	_ revocation.Writer = (*Revocations)(nil)
)

func (s *Revocations) Lookup(_ context.Context, tokenID, userID string) (revocation.Status, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	var st revocation.Status
	if e, ok := s.tokens[tokenID]; ok && now.Before(e.ExpiresAt) {
		st.TokenRevoked = true
	}
	if e, ok := s.users[userID]; ok && now.Before(e.ExpiresAt) {
		st.UserRevokedBefore = e.RevokedBefore
	}
	return st, nil
}

func (s *Revocations) Snapshot(_ context.Context) (revocation.Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	snap := revocation.Snapshot{Tokens: map[string]time.Time{}, Users: map[string]revocation.UserMark{}}
	for k, e := range s.tokens {
		if now.Before(e.ExpiresAt) {
			snap.Tokens[k] = e.ExpiresAt
		}
	}
	for k, e := range s.users {
		if now.Before(e.ExpiresAt) {
			snap.Users[k] = revocation.UserMark{RevokedBefore: e.RevokedBefore, ExpiresAt: e.ExpiresAt}
		}
	}
	return snap, nil
}

func (s *Revocations) RevokeToken(_ context.Context, e revocation.TokenEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[e.TokenID] = e
	return nil
}

func (s *Revocations) RestoreToken(_ context.Context, tokenID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.tokens[tokenID]; !ok || !s.now().Before(e.ExpiresAt) {
		return apperr.ErrNotFound
	}
	delete(s.tokens, tokenID)
	return nil
}

func (s *Revocations) GetToken(_ context.Context, tokenID string) (revocation.TokenEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.tokens[tokenID]
	if !ok || !s.now().Before(e.ExpiresAt) {
		return revocation.TokenEntry{}, apperr.ErrNotFound
	}
	return e, nil
}

func (s *Revocations) ListTokens(_ context.Context, userID string, limit int, cur string) ([]revocation.TokenEntry, string, error) {
	s.mu.RLock()
	now := s.now()
	var items []revocation.TokenEntry
	for _, e := range s.tokens {
		if now.Before(e.ExpiresAt) && (userID == "" || e.UserID == userID) {
			items = append(items, e)
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(items, func(a, b revocation.TokenEntry) int {
		return cmp.Or(b.RevokedAt.Compare(a.RevokedAt), strings.Compare(a.TokenID, b.TokenID))
	})
	return cursor.Offset(items, cur, limit)
}

func (s *Revocations) RevokeUser(_ context.Context, e revocation.UserEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[e.UserID] = e
	return nil
}

func (s *Revocations) RestoreUser(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.users[userID]; !ok || !s.now().Before(e.ExpiresAt) {
		return apperr.ErrNotFound
	}
	delete(s.users, userID)
	return nil
}

func (s *Revocations) GetUser(_ context.Context, userID string) (revocation.UserEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.users[userID]
	if !ok || !s.now().Before(e.ExpiresAt) {
		return revocation.UserEntry{}, apperr.ErrNotFound
	}
	return e, nil
}

func (s *Revocations) ListUsers(_ context.Context, limit int, cur string) ([]revocation.UserEntry, string, error) {
	s.mu.RLock()
	now := s.now()
	var items []revocation.UserEntry
	for _, e := range s.users {
		if now.Before(e.ExpiresAt) {
			items = append(items, e)
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(items, func(a, b revocation.UserEntry) int {
		return cmp.Or(b.RevokedAt.Compare(a.RevokedAt), strings.Compare(a.UserID, b.UserID))
	})
	return cursor.Offset(items, cur, limit)
}
