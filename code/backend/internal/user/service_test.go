package user_test

import (
	"errors"
	"testing"

	"todoapp/internal/apperr"
	"todoapp/internal/password"
	"todoapp/internal/store/memory"
	"todoapp/internal/user"
)

func newService(t *testing.T) (*user.Service, *memory.Users) {
	t.Helper()
	store := memory.NewUsers()
	svc := user.NewService(store)
	hash, err := password.HashWithIterations("admin-pw", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SeedAdmin(t.Context(), "Admin@Todo.local", "admin", hash); err != nil {
		t.Fatal(err)
	}
	return svc, store
}

func TestResolveOAuth(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	google := user.OAuthProfile{Provider: "google", Subject: "g-1", Email: "Jane@Example.com", Name: "Jane Doe", EmailVerified: true}

	u, err := svc.ResolveOAuth(ctx, google)
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != user.RoleUser || u.Email != "jane@example.com" || u.UserName != "jane-doe" {
		t.Fatalf("new user = %+v", u)
	}

	// The same identity signs in as the same user.
	again, err := svc.ResolveOAuth(ctx, google)
	if err != nil || again.ID != u.ID {
		t.Fatalf("second sign-in = %+v, %v", again, err)
	}

	// Another provider with the same verified email links to the same user.
	gh, err := svc.ResolveOAuth(ctx, user.OAuthProfile{Provider: "github", Subject: "42", Email: "jane@example.com", EmailVerified: true})
	if err != nil || gh.ID != u.ID {
		t.Fatalf("github sign-in = %+v, %v", gh, err)
	}
}

func TestResolveOAuthSecurity(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	victim, err := svc.ResolveOAuth(ctx, user.OAuthProfile{Provider: "google", Subject: "g-1", Email: "victim@example.com", EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}

	// An unverified email must not link to (take over) an existing account.
	_, err = svc.ResolveOAuth(ctx, user.OAuthProfile{Provider: "github", Subject: "evil", Email: "victim@example.com", EmailVerified: false})
	if code := apperrCode(err); code != "EMAIL_NOT_VERIFIED" {
		t.Fatalf("unverified email: err = %v", err)
	}

	// OAuth can never sign in as the admin, even with the admin's verified email.
	_, err = svc.ResolveOAuth(ctx, user.OAuthProfile{Provider: "github", Subject: "x", Email: "admin@todo.local", EmailVerified: true})
	if code := apperrCode(err); code != "ADMIN_OAUTH_FORBIDDEN" {
		t.Fatalf("admin email: err = %v", err)
	}
	_ = victim
}

func TestUserNameCollision(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	a, err := svc.ResolveOAuth(ctx, user.OAuthProfile{Provider: "google", Subject: "1", Email: "a@x.com", Name: "Sam", EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.ResolveOAuth(ctx, user.OAuthProfile{Provider: "google", Subject: "2", Email: "b@x.com", Name: "Sam", EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if a.UserName == b.UserName {
		t.Fatalf("both users got user name %q", a.UserName)
	}
}

func TestAdminLogin(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	if _, err := svc.AdminLogin(ctx, "admin", "admin-pw"); err != nil {
		t.Fatalf("right password: %v", err)
	}
	if _, err := svc.AdminLogin(ctx, "admin", "nope"); apperrCode(err) != "INVALID_CREDENTIALS" {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := svc.AdminLogin(ctx, "ghost", "admin-pw"); apperrCode(err) != "INVALID_CREDENTIALS" {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestListIsAdminOnly(t *testing.T) {
	svc, _ := newService(t)
	_, err := svc.List(t.Context(), user.Actor{ID: "u", Role: user.RoleUser}, user.ListParams{})
	if !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func apperrCode(err error) string {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}
