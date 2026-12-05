package user

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/id"
	"todoapp/internal/password"
)

// SeedAdminID is the fixed id of the seeded admin (see DB-Specs/model.sql).
const SeedAdminID = "00000000-0000-0000-0000-000000000001"

const (
	defaultListLimit = 25
	maxListLimit     = 100
	maxUserNameLen   = 64
)

var (
	errBadCredentials  = apperr.New(apperr.KindUnauthorized, "INVALID_CREDENTIALS", "invalid user name or password")
	errEmailUnverified = apperr.New(apperr.KindUnauthorized, "EMAIL_NOT_VERIFIED",
		"the provider did not confirm a verified email address")
	errAdminOAuth = apperr.New(apperr.KindForbidden, "ADMIN_OAUTH_FORBIDDEN",
		"admin accounts sign in with their password, not OAuth")
)

// Service implements sign-in and user lookups.
type Service struct {
	store Store
	now   func() time.Time
	// dummyHash is checked when the user name is unknown, so a wrong user
	// name takes as long as a wrong password.
	dummyHash func() string
}

// NewService returns a Service backed by store.
func NewService(store Store) *Service {
	return &Service{
		store: store,
		now:   func() time.Time { return time.Now().UTC().Truncate(time.Millisecond) },
		dummyHash: sync.OnceValue(func() string {
			h, _ := password.Hash(rand.Text())
			return h
		}),
	}
}

// Get returns the user with the given id.
func (s *Service) Get(ctx context.Context, userID string) (User, error) {
	if !id.Valid(userID) {
		return User{}, apperr.ErrNotFound
	}
	return s.store.Get(ctx, userID)
}

// Summaries returns the users with the given ids, keyed by id. Unknown ids
// are left out.
func (s *Service) Summaries(ctx context.Context, ids []string) (map[string]User, error) {
	out := make(map[string]User, len(ids))
	for _, uid := range ids {
		if _, done := out[uid]; done || uid == "" {
			continue
		}
		u, err := s.store.Get(ctx, uid)
		if errors.Is(err, apperr.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[uid] = u
	}
	return out, nil
}

// List returns a page of users. Only admins may list users.
func (s *Service) List(ctx context.Context, a Actor, p ListParams) (Page, error) {
	if !a.IsAdmin() {
		return Page{}, apperr.ErrForbidden
	}
	p.Query = strings.ToLower(strings.TrimSpace(p.Query))
	p.Limit = clampLimit(p.Limit)
	return s.store.List(ctx, p)
}

// AdminLogin checks the admin's user name and password.
func (s *Service) AdminLogin(ctx context.Context, userName, pw string) (User, error) {
	u, err := s.store.GetByUserName(ctx, userName)
	if err != nil && !errors.Is(err, apperr.ErrNotFound) {
		return User{}, err
	}
	if err != nil || u.Role != RoleAdmin || u.PasswordHash == "" {
		password.Verify(s.dummyHash(), pw) // same cost as a real check
		return User{}, errBadCredentials
	}
	if !password.Verify(u.PasswordHash, pw) {
		return User{}, errBadCredentials
	}
	return u, nil
}

// SeedAdmin creates the admin user if it does not exist yet.
func (s *Service) SeedAdmin(ctx context.Context, email, userName, passwordHash string) error {
	existing, err := s.store.GetByUserName(ctx, userName)
	switch {
	case err == nil:
		if existing.Role != RoleAdmin {
			return fmt.Errorf("user: seed admin %q exists but is not an admin", userName)
		}
		return nil
	case !errors.Is(err, apperr.ErrNotFound):
		return err
	}
	now := s.now().UTC()
	return s.store.Create(ctx, User{
		ID:           SeedAdminID,
		Email:        strings.ToLower(email),
		UserName:     userName,
		Role:         RoleAdmin,
		PasswordHash: passwordHash,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
}

// OAuthProfile is what an OAuth provider tells us about the person signing in.
type OAuthProfile struct {
	Provider      string
	Subject       string
	Email         string
	Name          string
	EmailVerified bool
}

// ResolveOAuth finds or creates the user for an OAuth sign-in.
//
//  1. A known provider identity signs in as its user.
//  2. Otherwise the identity is linked by email, but only if the provider
//     verified the email. Without that check, anyone could take over an
//     account by registering its email, unverified, with a provider.
//  3. Otherwise a new USER is created.
//
// Admin accounts are never reachable through OAuth.
func (s *Service) ResolveOAuth(ctx context.Context, p OAuthProfile) (User, error) {
	now := s.now().UTC()
	link := func(u User) (User, error) {
		if u.Role == RoleAdmin {
			return User{}, errAdminOAuth
		}
		err := s.store.LinkIdentity(ctx, Identity{
			Provider: p.Provider, Subject: p.Subject, UserID: u.ID, CreatedAt: now, LastLoginAt: now,
		})
		if err != nil {
			return User{}, err
		}
		return u, nil
	}

	u, err := s.store.GetByIdentity(ctx, p.Provider, p.Subject)
	if err == nil {
		return link(u)
	}
	if !errors.Is(err, apperr.ErrNotFound) {
		return User{}, err
	}

	email := strings.ToLower(strings.TrimSpace(p.Email))
	if email == "" || !p.EmailVerified {
		return User{}, errEmailUnverified
	}
	u, err = s.store.GetByEmail(ctx, email)
	switch {
	case err == nil:
		return link(u)
	case !errors.Is(err, apperr.ErrNotFound):
		return User{}, err
	}
	u, err = s.createOAuthUser(ctx, email, p.Name, now)
	if err != nil {
		return User{}, err
	}
	return link(u)
}

func (s *Service) createOAuthUser(ctx context.Context, email, name string, now time.Time) (User, error) {
	base := userNameBase(name, email)
	for attempt := range 5 {
		userName := base
		if attempt > 0 {
			userName = fmt.Sprintf("%s-%s", base, strings.ToLower(rand.Text()[:6]))
		}
		u := User{ID: id.New(), Email: email, UserName: userName, Role: RoleUser, CreatedAt: now, UpdatedAt: now}
		err := s.store.Create(ctx, u)
		if err == nil {
			return u, nil
		}
		if !errors.Is(err, ErrDuplicate) {
			return User{}, err
		}
		// A sign-in running at the same time may have created this email.
		if existing, err := s.store.GetByEmail(ctx, email); err == nil {
			return existing, nil
		}
	}
	return User{}, errors.New("user: could not pick a unique user name")
}

// userNameBase makes a user name from a display name or, failing that, the
// local part of the email.
func userNameBase(name, email string) string {
	src := strings.TrimSpace(name)
	if src == "" {
		src, _, _ = strings.Cut(email, "@")
	}
	var b strings.Builder
	for _, r := range strings.ToLower(src) {
		switch {
		case 'a' <= r && r <= 'z', '0' <= r && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if len(out) > maxUserNameLen-7 { // room for a "-xxxxxx" suffix
		out = out[:maxUserNameLen-7]
	}
	if out == "" {
		out = "user"
	}
	return out
}

func clampLimit(n int) int {
	if n <= 0 {
		return defaultListLimit
	}
	return min(n, maxListLimit)
}
