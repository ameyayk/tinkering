// Package user holds users, their roles and the rules for signing in.
package user

import (
	"context"
	"errors"
	"time"
)

// Role is a user's role.
type Role string

const (
	RoleUser  Role = "USER"
	RoleAdmin Role = "ADMIN"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r == RoleUser || r == RoleAdmin }

// User is a person who can sign in.
type User struct {
	ID       string
	Email    string // always lowercase
	UserName string
	Role     Role
	// PasswordHash is set only for the seeded admin. OAuth users have none.
	PasswordHash string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Actor is the authenticated caller of an operation. Every service method
// that reads or changes data takes one and checks it.
type Actor struct {
	ID   string
	Role Role
}

// IsAdmin reports whether the actor has the ADMIN role.
func (a Actor) IsAdmin() bool { return a.Role == RoleAdmin }

// Identity links an OAuth provider account to a user.
type Identity struct {
	Provider    string // "google", "github"
	Subject     string // the provider's stable user id
	UserID      string
	CreatedAt   time.Time
	LastLoginAt time.Time
}

// ErrDuplicate is returned by Store.Create when the email or user name is taken.
var ErrDuplicate = errors.New("user: email or user name already taken")

// ListParams selects a page of users.
type ListParams struct {
	Query  string // case-insensitive prefix of email or user name
	Limit  int
	Cursor string
}

// Page is one page of users.
type Page struct {
	Items      []User
	NextCursor string
}

// Store persists users and identities. Lookups of a missing user return
// apperr.ErrNotFound.
type Store interface {
	Get(ctx context.Context, id string) (User, error)
	GetByEmail(ctx context.Context, email string) (User, error)
	GetByUserName(ctx context.Context, userName string) (User, error)
	GetByIdentity(ctx context.Context, provider, subject string) (User, error)
	// Create inserts u, or returns ErrDuplicate.
	Create(ctx context.Context, u User) error
	// LinkIdentity inserts the identity, or updates LastLoginAt if it exists.
	LinkIdentity(ctx context.Context, ident Identity) error
	List(ctx context.Context, p ListParams) (Page, error)
}
