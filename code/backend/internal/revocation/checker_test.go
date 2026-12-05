package revocation

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// fakeReader is a blacklist that can be switched off to simulate an outage.
type fakeReader struct {
	mu     sync.Mutex
	down   bool
	tokens map[string]bool
	users  map[string]time.Time
}

func newFakeReader() *fakeReader {
	return &fakeReader{tokens: map[string]bool{}, users: map[string]time.Time{}}
}

var errDown = errors.New("aerospike: connection refused")

func (f *fakeReader) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func (f *fakeReader) Lookup(_ context.Context, tokenID, userID string) (Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return Status{}, errDown
	}
	return Status{TokenRevoked: f.tokens[tokenID], UserRevokedBefore: f.users[userID]}, nil
}

func (f *fakeReader) Snapshot(context.Context) (Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return Snapshot{}, errDown
	}
	far := time.Now().Add(time.Hour)
	s := Snapshot{Tokens: map[string]time.Time{}, Users: map[string]UserMark{}}
	for k := range f.tokens {
		s.Tokens[k] = far
	}
	for k, v := range f.users {
		s.Users[k] = UserMark{RevokedBefore: v, ExpiresAt: far}
	}
	return s, nil
}

type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

func newTestChecker(r Reader) (*Checker, *testClock) {
	clock := &testClock{t: time.Now()}
	c := NewChecker(r, CheckerConfig{
		SyncInterval:  5 * time.Second,
		MaxStaleness:  15 * time.Minute,
		LookupTimeout: 20 * time.Millisecond,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.now = clock.now
	return c, clock
}

func TestCheckLive(t *testing.T) {
	r := newFakeReader()
	r.tokens["revoked-jti"] = true
	cutoff := time.Unix(1_800_000_000, 0)
	r.users["user-r"] = cutoff
	c, _ := newTestChecker(r)
	ctx := t.Context()

	if err := c.Check(ctx, "revoked-jti", "user-x", cutoff, AllowFallback); !errors.Is(err, ErrRevoked) {
		t.Errorf("revoked jti: err = %v, want ErrRevoked", err)
	}
	if err := c.Check(ctx, "ok-jti", "user-r", cutoff, AllowFallback); !errors.Is(err, ErrRevoked) {
		t.Errorf("token issued at revokedBefore: err = %v, want ErrRevoked", err)
	}
	if err := c.Check(ctx, "ok-jti", "user-r", cutoff.Add(time.Second), AllowFallback); err != nil {
		t.Errorf("token issued after revokedBefore: err = %v, want nil", err)
	}
	if err := c.Check(ctx, "ok-jti", "user-x", cutoff, Strict); err != nil {
		t.Errorf("clean token: err = %v, want nil", err)
	}
}

func TestCheckOutage(t *testing.T) {
	ctx := t.Context()
	iat := time.Now()

	t.Run("fresh copy serves normal and blocks revoked", func(t *testing.T) {
		r := newFakeReader()
		r.tokens["revoked-jti"] = true
		c, _ := newTestChecker(r)
		c.Sync(ctx)
		r.setDown(true)

		if err := c.Check(ctx, "ok-jti", "u", iat, AllowFallback); err != nil {
			t.Errorf("normal request during outage: err = %v, want nil", err)
		}
		if err := c.Check(ctx, "revoked-jti", "u", iat, AllowFallback); !errors.Is(err, ErrRevoked) {
			t.Errorf("revoked token during outage: err = %v, want ErrRevoked", err)
		}
		if got := c.Stats().Fallbacks; got != 2 {
			t.Errorf("Fallbacks = %d, want 2", got)
		}
	})

	t.Run("strict routes fail closed", func(t *testing.T) {
		r := newFakeReader()
		c, _ := newTestChecker(r)
		c.Sync(ctx)
		r.setDown(true)
		if err := c.Check(ctx, "ok-jti", "u", iat, Strict); !errors.Is(err, ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", err)
		}
	})

	t.Run("never synced fails closed", func(t *testing.T) {
		r := newFakeReader()
		r.setDown(true)
		c, _ := newTestChecker(r)
		c.Sync(ctx) // fails
		if err := c.Check(ctx, "ok-jti", "u", iat, AllowFallback); !errors.Is(err, ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", err)
		}
	})

	t.Run("stale copy fails closed", func(t *testing.T) {
		r := newFakeReader()
		c, clock := newTestChecker(r)
		c.Sync(ctx)
		r.setDown(true)
		clock.t = clock.t.Add(14 * time.Minute)
		if err := c.Check(ctx, "ok-jti", "u", iat, AllowFallback); err != nil {
			t.Errorf("14 min into outage: err = %v, want nil", err)
		}
		clock.t = clock.t.Add(2 * time.Minute)
		if err := c.Check(ctx, "ok-jti", "u", iat, AllowFallback); !errors.Is(err, ErrUnavailable) {
			t.Errorf("16 min into outage: err = %v, want ErrUnavailable", err)
		}
	})

	t.Run("failed sync keeps previous copy", func(t *testing.T) {
		r := newFakeReader()
		r.tokens["revoked-jti"] = true
		c, _ := newTestChecker(r)
		c.Sync(ctx)
		r.setDown(true)
		c.Sync(ctx) // fails, must not wipe the copy
		if err := c.Check(ctx, "revoked-jti", "u", iat, AllowFallback); !errors.Is(err, ErrRevoked) {
			t.Errorf("err = %v, want ErrRevoked", err)
		}
	})

	// The accepted gap: a revocation written after the last sync and before
	// the outage is not in the copy.
	t.Run("revocation after last sync is missed", func(t *testing.T) {
		r := newFakeReader()
		c, _ := newTestChecker(r)
		c.Sync(ctx)
		r.mu.Lock()
		r.tokens["late-jti"] = true
		r.mu.Unlock()
		r.setDown(true)
		if err := c.Check(ctx, "late-jti", "u", iat, AllowFallback); err != nil {
			t.Errorf("err = %v, want nil (documented gap of one sync interval)", err)
		}
	})
}

func TestCheckClientGone(t *testing.T) {
	r := newFakeReader()
	r.setDown(true)
	c, _ := newTestChecker(r)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Check(ctx, "j", "u", time.Now(), AllowFallback); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if c.Stats().Unavailable != 0 {
		t.Fatal("a cancelled request must not count as a blacklist outage")
	}
}
