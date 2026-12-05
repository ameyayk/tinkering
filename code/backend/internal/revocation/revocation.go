// Package revocation is the token blacklist: admins revoke tokens before they
// expire, and every request is checked against the list.
//
// Storage access is split in two, matching two database credentials:
//   - Reader is used on every request (Aerospike user svc_app, read-only).
//   - Writer is used only by the admin Service (Aerospike user svc_revoker).
package revocation

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"todoapp/internal/apperr"
	"todoapp/internal/audit"
	"todoapp/internal/id"
	"todoapp/internal/user"
)

// TokenEntry revokes a single token.
type TokenEntry struct {
	TokenID   string // the JWT jti
	UserID    string // optional
	Reason    string
	RevokedBy string
	RevokedAt time.Time
	ExpiresAt time.Time // the store drops the entry after this (record TTL)
}

// UserEntry revokes every token issued to a user up to RevokedBefore.
type UserEntry struct {
	UserID        string
	RevokedBefore time.Time // whole seconds, like the JWT iat
	Reason        string
	RevokedBy     string
	RevokedAt     time.Time
	ExpiresAt     time.Time
}

// Status is what the blacklist says about one request's token.
type Status struct {
	TokenRevoked      bool
	UserRevokedBefore time.Time // zero if the user has no revocation
}

// Revokes reports whether a token issued at issuedAt is revoked.
func (s Status) Revokes(issuedAt time.Time) bool {
	return s.TokenRevoked || (!s.UserRevokedBefore.IsZero() && !issuedAt.After(s.UserRevokedBefore))
}

// UserMark is a user revocation inside a Snapshot.
type UserMark struct {
	RevokedBefore time.Time
	ExpiresAt     time.Time
}

// Snapshot is a full copy of the blacklist.
type Snapshot struct {
	Tokens map[string]time.Time // token id -> entry expiry
	Users  map[string]UserMark
}

// status answers a lookup from the copy, ignoring expired entries.
func (s Snapshot) status(tokenID, userID string, now time.Time) Status {
	var st Status
	if exp, ok := s.Tokens[tokenID]; ok && now.Before(exp) {
		st.TokenRevoked = true
	}
	if m, ok := s.Users[userID]; ok && now.Before(m.ExpiresAt) {
		st.UserRevokedBefore = m.RevokedBefore
	}
	return st
}

// Reader is the read-only access used on every request.
type Reader interface {
	// Lookup reads both blacklist entries for one request in a single round trip.
	Lookup(ctx context.Context, tokenID, userID string) (Status, error)
	// Snapshot reads the whole blacklist.
	Snapshot(ctx context.Context) (Snapshot, error)
}

// Writer is the write access used only by admin endpoints. Getting a
// missing or expired entry returns apperr.ErrNotFound.
type Writer interface {
	RevokeToken(ctx context.Context, e TokenEntry) error
	RestoreToken(ctx context.Context, tokenID string) error
	GetToken(ctx context.Context, tokenID string) (TokenEntry, error)
	ListTokens(ctx context.Context, userID string, limit int, cursor string) ([]TokenEntry, string, error)

	RevokeUser(ctx context.Context, e UserEntry) error
	RestoreUser(ctx context.Context, userID string) error
	GetUser(ctx context.Context, userID string) (UserEntry, error)
	ListUsers(ctx context.Context, limit int, cursor string) ([]UserEntry, string, error)
}

// UserGetter looks up users. *user.Service satisfies it.
type UserGetter interface {
	Get(ctx context.Context, id string) (user.User, error)
}

const (
	maxReasonLen = 500
	defaultLimit = 25
	maxLimit     = 100
)

// Service is the admin API for the blacklist. Every method checks that the
// actor is an admin, and every change is recorded in the audit log.
type Service struct {
	store Writer
	users UserGetter
	audit audit.Log
	ttl   time.Duration
	now   func() time.Time
}

// NewService returns a Service. ttl is how long an entry lives; it must be
// at least the longest a token can live, including allowed clock skew.
func NewService(store Writer, users UserGetter, log audit.Log, ttl time.Duration) *Service {
	return &Service{store: store, users: users, audit: log, ttl: ttl, now: func() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }}
}

// RevokeToken blacklists one token. created is false if it was already revoked.
func (s *Service) RevokeToken(ctx context.Context, a user.Actor, tokenID, reason string) (e TokenEntry, created bool, err error) {
	if err := checkAdminAndReason(a, reason); err != nil {
		return TokenEntry{}, false, err
	}
	if !id.Valid(tokenID) {
		return TokenEntry{}, false, apperr.Invalid("tokenId", "must be a UUID")
	}
	existing, err := s.store.GetToken(ctx, tokenID)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, apperr.ErrNotFound) {
		return TokenEntry{}, false, err
	}
	now := s.now().UTC()
	e = TokenEntry{TokenID: tokenID, Reason: reason, RevokedBy: a.ID, RevokedAt: now, ExpiresAt: now.Add(s.ttl)}
	if err := s.store.RevokeToken(ctx, e); err != nil {
		return TokenEntry{}, false, err
	}
	return e, true, s.record(ctx, a, audit.TokenRevoked, tokenID, reason, now)
}

// RestoreToken removes a token from the blacklist.
func (s *Service) RestoreToken(ctx context.Context, a user.Actor, tokenID string) error {
	if !a.IsAdmin() {
		return apperr.ErrForbidden
	}
	if !id.Valid(tokenID) {
		return apperr.ErrNotFound
	}
	if err := s.store.RestoreToken(ctx, tokenID); err != nil {
		return err
	}
	return s.record(ctx, a, audit.TokenRestored, tokenID, "", s.now().UTC())
}

// GetToken returns one token revocation.
func (s *Service) GetToken(ctx context.Context, a user.Actor, tokenID string) (TokenEntry, error) {
	if !a.IsAdmin() {
		return TokenEntry{}, apperr.ErrForbidden
	}
	if !id.Valid(tokenID) {
		return TokenEntry{}, apperr.ErrNotFound
	}
	return s.store.GetToken(ctx, tokenID)
}

// ListTokens lists active token revocations, optionally for one user.
func (s *Service) ListTokens(ctx context.Context, a user.Actor, userID string, limit int, cursor string) ([]TokenEntry, string, error) {
	if !a.IsAdmin() {
		return nil, "", apperr.ErrForbidden
	}
	return s.store.ListTokens(ctx, userID, clampLimit(limit), cursor)
}

// RevokeUser revokes every token issued to the user up to now. The user can
// sign in again and gets a new, valid token.
func (s *Service) RevokeUser(ctx context.Context, a user.Actor, userID, reason string) (UserEntry, error) {
	if err := checkAdminAndReason(a, reason); err != nil {
		return UserEntry{}, err
	}
	if err := s.userExists(ctx, userID); err != nil {
		return UserEntry{}, err
	}
	now := s.now().UTC()
	e := UserEntry{
		UserID: userID,
		// Truncated to whole seconds like iat, so a token issued in this
		// same second is also revoked. Signing in again a second later works.
		RevokedBefore: now.Truncate(time.Second),
		Reason:        reason,
		RevokedBy:     a.ID,
		RevokedAt:     now,
		ExpiresAt:     now.Add(s.ttl),
	}
	if err := s.store.RevokeUser(ctx, e); err != nil {
		return UserEntry{}, err
	}
	return e, s.record(ctx, a, audit.UserRevoked, userID, reason, now)
}

// RestoreUser lifts a user revocation.
func (s *Service) RestoreUser(ctx context.Context, a user.Actor, userID string) error {
	if !a.IsAdmin() {
		return apperr.ErrForbidden
	}
	if !id.Valid(userID) {
		return apperr.ErrNotFound
	}
	if err := s.store.RestoreUser(ctx, userID); err != nil {
		return err
	}
	return s.record(ctx, a, audit.UserRestored, userID, "", s.now().UTC())
}

// GetUser returns a user's active revocation.
func (s *Service) GetUser(ctx context.Context, a user.Actor, userID string) (UserEntry, error) {
	if !a.IsAdmin() {
		return UserEntry{}, apperr.ErrForbidden
	}
	if !id.Valid(userID) {
		return UserEntry{}, apperr.ErrNotFound
	}
	return s.store.GetUser(ctx, userID)
}

// ListUsers lists active user revocations.
func (s *Service) ListUsers(ctx context.Context, a user.Actor, limit int, cursor string) ([]UserEntry, string, error) {
	if !a.IsAdmin() {
		return nil, "", apperr.ErrForbidden
	}
	return s.store.ListUsers(ctx, clampLimit(limit), cursor)
}

func (s *Service) userExists(ctx context.Context, userID string) error {
	if !id.Valid(userID) {
		return apperr.ErrNotFound
	}
	_, err := s.users.Get(ctx, userID)
	return err
}

func (s *Service) record(ctx context.Context, a user.Actor, action audit.Action, target, reason string, at time.Time) error {
	err := s.audit.Record(ctx, audit.Entry{ActorID: a.ID, Action: action, TargetID: target, Reason: reason, At: at})
	if err != nil {
		return fmt.Errorf("revocation: %s applied but audit failed: %w", action, err)
	}
	return nil
}

func checkAdminAndReason(a user.Actor, reason string) error {
	if !a.IsAdmin() {
		return apperr.ErrForbidden
	}
	if utf8.RuneCountInString(reason) > maxReasonLen {
		return apperr.Invalid("reason", fmt.Sprintf("must be at most %d characters", maxReasonLen))
	}
	return nil
}

func clampLimit(n int) int {
	if n <= 0 {
		return defaultLimit
	}
	return min(n, maxLimit)
}
