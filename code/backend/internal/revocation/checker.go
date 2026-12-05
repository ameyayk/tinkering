package revocation

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"todoapp/internal/apperr"
)

var (
	// ErrRevoked means the token is on the blacklist.
	ErrRevoked = apperr.New(apperr.KindUnauthorized, "TOKEN_REVOKED", "the token has been revoked")
	// ErrUnavailable means the blacklist cannot be checked, so the request
	// is refused (fail closed).
	ErrUnavailable = apperr.New(apperr.KindUnavailable, "REVOCATION_UNAVAILABLE",
		"the token blacklist cannot be checked; try again shortly")
)

// Mode says what to do when the live blacklist cannot be read.
type Mode int

const (
	// AllowFallback checks against the in-memory copy if it is fresh enough.
	AllowFallback Mode = iota
	// Strict refuses the request. Used for every /admin route.
	Strict
)

// CheckerConfig tunes a Checker.
type CheckerConfig struct {
	// SyncInterval is how often the full copy is refreshed.
	SyncInterval time.Duration
	// MaxStaleness is the oldest the copy may be and still be used. Set it to
	// the access-token TTL: by then every token issued before the outage has
	// expired anyway.
	MaxStaleness time.Duration
	// LookupTimeout bounds the live read on each request.
	LookupTimeout time.Duration
}

// Checker decides whether a token is revoked.
//
// When the store is up, every request reads it live, so a revocation applies
// to the next request. Each instance also keeps a full copy of the blacklist,
// refreshed every SyncInterval. When the live read fails, AllowFallback
// requests are checked against that copy. While the store is down no new
// revocations can be written, so only revocations made in the last
// SyncInterval before the outage are missed. Requests fail closed when the
// mode is Strict, when the instance has never synced, or when the copy is
// older than MaxStaleness.
type Checker struct {
	r    Reader
	cfg  CheckerConfig
	log  *slog.Logger
	now  func() time.Time
	copy atomic.Pointer[syncedCopy]

	fallbacks   atomic.Int64
	unavailable atomic.Int64
}

type syncedCopy struct {
	snap Snapshot
	at   time.Time
}

// NewChecker returns a Checker. Call Run to start refreshing its copy.
func NewChecker(r Reader, cfg CheckerConfig, log *slog.Logger) *Checker {
	return &Checker{r: r, cfg: cfg, log: log, now: time.Now}
}

// Check returns nil if the token may be used, ErrRevoked if it is
// blacklisted, or ErrUnavailable if the blacklist cannot be checked.
func (c *Checker) Check(ctx context.Context, tokenID, userID string, issuedAt time.Time, mode Mode) error {
	lctx, cancel := context.WithTimeout(ctx, c.cfg.LookupTimeout)
	st, err := c.r.Lookup(lctx, tokenID, userID)
	cancel()
	if err == nil {
		return verdict(st, issuedAt)
	}
	if ctx.Err() != nil {
		return ctx.Err() // the client went away; not a store failure
	}

	now := c.now()
	cp := c.copy.Load()
	switch {
	case mode == Strict:
		c.refuse(ctx, err, "strict route")
		return ErrUnavailable
	case cp == nil:
		c.refuse(ctx, err, "never synced")
		return ErrUnavailable
	case now.Sub(cp.at) > c.cfg.MaxStaleness:
		c.refuse(ctx, err, "copy too old")
		return ErrUnavailable
	}
	c.fallbacks.Add(1)
	c.log.WarnContext(ctx, "blacklist lookup failed; using in-memory copy",
		"err", err, "copyAge", now.Sub(cp.at).Round(time.Second))
	return verdict(cp.snap.status(tokenID, userID, now), issuedAt)
}

func (c *Checker) refuse(ctx context.Context, err error, why string) {
	c.unavailable.Add(1)
	c.log.ErrorContext(ctx, "blacklist lookup failed; refusing request", "err", err, "why", why)
}

func verdict(st Status, issuedAt time.Time) error {
	if st.Revokes(issuedAt) {
		return ErrRevoked
	}
	return nil
}

// Run refreshes the copy every SyncInterval until ctx is done.
func (c *Checker) Run(ctx context.Context) {
	c.Sync(ctx)
	t := time.NewTicker(c.cfg.SyncInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.Sync(ctx)
		}
	}
}

// Sync refreshes the copy once. On failure the previous copy is kept.
func (c *Checker) Sync(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, c.cfg.SyncInterval)
	defer cancel()
	snap, err := c.r.Snapshot(sctx)
	if err != nil {
		c.log.WarnContext(ctx, "blacklist sync failed; keeping previous copy", "err", err)
		return
	}
	c.copy.Store(&syncedCopy{snap: snap, at: c.now()})
}

// Stats describes the checker for monitoring.
type Stats struct {
	Synced         bool    `json:"synced"`
	SyncAgeSeconds float64 `json:"syncAgeSeconds"`
	Fallbacks      int64   `json:"fallbacks"`   // requests checked against the copy
	Unavailable    int64   `json:"unavailable"` // requests refused because nothing usable was available
}

// Stats returns current monitoring values.
func (c *Checker) Stats() Stats {
	st := Stats{Fallbacks: c.fallbacks.Load(), Unavailable: c.unavailable.Load()}
	if cp := c.copy.Load(); cp != nil {
		st.Synced = true
		st.SyncAgeSeconds = c.now().Sub(cp.at).Seconds()
	}
	return st
}
