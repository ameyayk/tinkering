// Package aerospike stores the token blacklist in Aerospike (namespace
// "auth" by default), as described in DB-Specs/aerospike-model.md.
//
// Run two Blacklist values over two clients with different credentials: the
// request path uses one only as a revocation.Reader (Aerospike user svc_app,
// read-only on the namespace), and the admin revocation service uses the
// other as a revocation.Writer (svc_revoker). Aerospike users and roles need
// Enterprise Edition. On Community Edition, leave the users empty.
package aerospike

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	as "github.com/aerospike/aerospike-client-go/v8"

	"todoapp/internal/apperr"
	"todoapp/internal/revocation"
	"todoapp/internal/store/cursor"
)

// Set names.
const (
	SetTokens = "revoked_tokens"
	SetUsers  = "revoked_users"
)

// Bin names. Aerospike limits bin names to 15 characters.
const (
	binTokenID       = "tokenId"
	binUserID        = "userId"
	binReason        = "reason"
	binRevokedBy     = "revokedBy"
	binRevokedAt     = "revokedAt"     // epoch ms
	binExpiresAt     = "expiresAt"     // epoch ms, mirrors the record TTL
	binRevokedBefore = "revokedBefore" // epoch seconds, like the JWT iat
)

const (
	defaultOpTimeout   = time.Second
	defaultScanTimeout = 5 * time.Second
)

// ClientConfig says how to reach the cluster.
type ClientConfig struct {
	Hosts    string // "host:port,host:port"
	User     string // empty on Community Edition
	Password string
}

// Connect returns a client for the cluster. It does not fail if the cluster
// is down: the service must start during an outage and fail closed until
// the first blacklist sync succeeds.
func Connect(cfg ClientConfig) (*as.Client, error) {
	hosts, err := parseHosts(cfg.Hosts)
	if err != nil {
		return nil, err
	}
	policy := as.NewClientPolicy()
	policy.User, policy.Password = cfg.User, cfg.Password
	policy.Timeout = 5 * time.Second
	policy.FailIfNotConnected = false
	// With FailIfNotConnected off, an unreachable cluster still returns a
	// usable client plus an error. The client keeps trying in the
	// background, and callers can see the state with IsConnected.
	client, aerr := as.NewClientWithPolicyAndHost(policy, hosts...)
	if client == nil {
		return nil, fmt.Errorf("aerospike: connect: %w", aerr)
	}
	return client, nil
}

func parseHosts(s string) ([]*as.Host, error) {
	var hosts []*as.Host
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		h, p, err := net.SplitHostPort(part)
		if err != nil {
			return nil, fmt.Errorf("aerospike: host %q: %w", part, err)
		}
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("aerospike: host %q: bad port", part)
		}
		hosts = append(hosts, as.NewHost(h, port))
	}
	if len(hosts) == 0 {
		return nil, errors.New("aerospike: no hosts given")
	}
	return hosts, nil
}

// Blacklist is a revocation.Reader and revocation.Writer on Aerospike.
type Blacklist struct {
	client *as.Client
	ns     string
	now    func() time.Time
}

// New returns a Blacklist using the given namespace.
func New(client *as.Client, namespace string) *Blacklist {
	return &Blacklist{client: client, ns: namespace, now: time.Now}
}

var (
	_ revocation.Reader = (*Blacklist)(nil)
	_ revocation.Writer = (*Blacklist)(nil)
)

// The client takes no context, so the context's deadline becomes the
// command's TotalTimeout.
func timeout(ctx context.Context, def time.Duration) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if dl, ok := ctx.Deadline(); ok {
		return max(time.Until(dl), time.Millisecond), nil
	}
	return def, nil
}

func (b *Blacklist) key(set, id string) (*as.Key, error) {
	k, err := as.NewKey(b.ns, set, id)
	if err != nil {
		return nil, err
	}
	return k, nil
}

// Lookup reads both entries for one request in a single batch round trip.
func (b *Blacklist) Lookup(ctx context.Context, tokenID, userID string) (revocation.Status, error) {
	d, err := timeout(ctx, defaultOpTimeout)
	if err != nil {
		return revocation.Status{}, err
	}
	tk, err := b.key(SetTokens, tokenID)
	if err != nil {
		return revocation.Status{}, err
	}
	uk, err := b.key(SetUsers, userID)
	if err != nil {
		return revocation.Status{}, err
	}
	policy := as.NewBatchPolicy()
	policy.TotalTimeout = d
	recs, aerr := b.client.BatchGet(policy, []*as.Key{tk, uk}, binExpiresAt, binRevokedBefore)
	if aerr != nil {
		return revocation.Status{}, aerr
	}
	now := b.now()
	var st revocation.Status
	// The server hides expired records. The expiresAt check covers the
	// moment between TTL expiry and the read.
	if r := recs[0]; r != nil && live(r.Bins, now) {
		st.TokenRevoked = true
	}
	if r := recs[1]; r != nil && live(r.Bins, now) {
		st.UserRevokedBefore = time.Unix(intBin(r.Bins, binRevokedBefore), 0).UTC()
	}
	return st, nil
}

// Snapshot scans both sets.
func (b *Blacklist) Snapshot(ctx context.Context) (revocation.Snapshot, error) {
	snap := revocation.Snapshot{Tokens: map[string]time.Time{}, Users: map[string]revocation.UserMark{}}
	now := b.now()
	err := b.scan(ctx, SetTokens, func(bins as.BinMap) {
		if live(bins, now) {
			snap.Tokens[strBin(bins, binTokenID)] = msTime(intBin(bins, binExpiresAt))
		}
	}, binTokenID, binExpiresAt)
	if err != nil {
		return revocation.Snapshot{}, err
	}
	err = b.scan(ctx, SetUsers, func(bins as.BinMap) {
		if live(bins, now) {
			snap.Users[strBin(bins, binUserID)] = revocation.UserMark{
				RevokedBefore: time.Unix(intBin(bins, binRevokedBefore), 0).UTC(),
				ExpiresAt:     msTime(intBin(bins, binExpiresAt)),
			}
		}
	}, binUserID, binRevokedBefore, binExpiresAt)
	if err != nil {
		return revocation.Snapshot{}, err
	}
	return snap, nil
}

func (b *Blacklist) scan(ctx context.Context, set string, fn func(as.BinMap), bins ...string) error {
	d, err := timeout(ctx, defaultScanTimeout)
	if err != nil {
		return err
	}
	policy := as.NewScanPolicy()
	policy.TotalTimeout = d
	rs, aerr := b.client.ScanAll(policy, b.ns, set, bins...)
	if aerr != nil {
		return aerr
	}
	defer rs.Close()
	results := rs.Results()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case res, ok := <-results:
			if !ok {
				return nil
			}
			if res.Err != nil {
				return res.Err
			}
			fn(res.Record.Bins)
		}
	}
}

func (b *Blacklist) writePolicy(ctx context.Context, expiresAt time.Time) (*as.WritePolicy, error) {
	d, err := timeout(ctx, defaultOpTimeout)
	if err != nil {
		return nil, err
	}
	p := as.NewWritePolicy(0, ttlSeconds(expiresAt, b.now()))
	p.TotalTimeout = d
	p.SendKey = true // keep the user key with the record, for operators
	return p, nil
}

func (b *Blacklist) RevokeToken(ctx context.Context, e revocation.TokenEntry) error {
	k, err := b.key(SetTokens, e.TokenID)
	if err != nil {
		return err
	}
	p, err := b.writePolicy(ctx, e.ExpiresAt)
	if err != nil {
		return err
	}
	if aerr := b.client.Put(p, k, tokenBins(e)); aerr != nil {
		return aerr
	}
	return nil
}

func (b *Blacklist) RevokeUser(ctx context.Context, e revocation.UserEntry) error {
	k, err := b.key(SetUsers, e.UserID)
	if err != nil {
		return err
	}
	p, err := b.writePolicy(ctx, e.ExpiresAt)
	if err != nil {
		return err
	}
	if aerr := b.client.Put(p, k, userBins(e)); aerr != nil {
		return aerr
	}
	return nil
}

func (b *Blacklist) RestoreToken(ctx context.Context, tokenID string) error {
	return b.delete(ctx, SetTokens, tokenID)
}

func (b *Blacklist) RestoreUser(ctx context.Context, userID string) error {
	return b.delete(ctx, SetUsers, userID)
}

func (b *Blacklist) delete(ctx context.Context, set, id string) error {
	k, err := b.key(set, id)
	if err != nil {
		return err
	}
	d, err := timeout(ctx, defaultOpTimeout)
	if err != nil {
		return err
	}
	p := as.NewWritePolicy(0, 0)
	p.TotalTimeout = d
	existed, aerr := b.client.Delete(p, k)
	if aerr != nil {
		return aerr
	}
	if !existed {
		return apperr.ErrNotFound
	}
	return nil
}

func (b *Blacklist) get(ctx context.Context, set, id string) (as.BinMap, error) {
	k, err := b.key(set, id)
	if err != nil {
		return nil, err
	}
	d, err := timeout(ctx, defaultOpTimeout)
	if err != nil {
		return nil, err
	}
	p := as.NewPolicy()
	p.TotalTimeout = d
	rec, aerr := b.client.Get(p, k)
	if errors.Is(aerr, as.ErrKeyNotFound) {
		return nil, apperr.ErrNotFound
	}
	if aerr != nil {
		return nil, aerr
	}
	if !live(rec.Bins, b.now()) {
		return nil, apperr.ErrNotFound
	}
	return rec.Bins, nil
}

func (b *Blacklist) GetToken(ctx context.Context, tokenID string) (revocation.TokenEntry, error) {
	bins, err := b.get(ctx, SetTokens, tokenID)
	if err != nil {
		return revocation.TokenEntry{}, err
	}
	return tokenFromBins(bins), nil
}

func (b *Blacklist) GetUser(ctx context.Context, userID string) (revocation.UserEntry, error) {
	bins, err := b.get(ctx, SetUsers, userID)
	if err != nil {
		return revocation.UserEntry{}, err
	}
	return userFromBins(bins), nil
}

// ListTokens scans the set. Entries expire within about 16 minutes, so the
// set stays small enough to sort and page in memory.
func (b *Blacklist) ListTokens(ctx context.Context, userID string, limit int, cur string) ([]revocation.TokenEntry, string, error) {
	now := b.now()
	var items []revocation.TokenEntry
	err := b.scan(ctx, SetTokens, func(bins as.BinMap) {
		e := tokenFromBins(bins)
		if live(bins, now) && (userID == "" || e.UserID == userID) {
			items = append(items, e)
		}
	})
	if err != nil {
		return nil, "", err
	}
	slices.SortFunc(items, func(a, b revocation.TokenEntry) int {
		return cmp.Or(b.RevokedAt.Compare(a.RevokedAt), strings.Compare(a.TokenID, b.TokenID))
	})
	return cursor.Offset(items, cur, limit)
}

func (b *Blacklist) ListUsers(ctx context.Context, limit int, cur string) ([]revocation.UserEntry, string, error) {
	now := b.now()
	var items []revocation.UserEntry
	err := b.scan(ctx, SetUsers, func(bins as.BinMap) {
		if live(bins, now) {
			items = append(items, userFromBins(bins))
		}
	})
	if err != nil {
		return nil, "", err
	}
	slices.SortFunc(items, func(a, b revocation.UserEntry) int {
		return cmp.Or(b.RevokedAt.Compare(a.RevokedAt), strings.Compare(a.UserID, b.UserID))
	})
	return cursor.Offset(items, cur, limit)
}

// --- bin conversion ---

func tokenBins(e revocation.TokenEntry) as.BinMap {
	bins := as.BinMap{
		binTokenID:   e.TokenID,
		binRevokedBy: e.RevokedBy,
		binRevokedAt: e.RevokedAt.UnixMilli(),
		binExpiresAt: e.ExpiresAt.UnixMilli(),
	}
	putIfSet(bins, binUserID, e.UserID)
	putIfSet(bins, binReason, e.Reason)
	return bins
}

func tokenFromBins(bins as.BinMap) revocation.TokenEntry {
	return revocation.TokenEntry{
		TokenID:   strBin(bins, binTokenID),
		UserID:    strBin(bins, binUserID),
		Reason:    strBin(bins, binReason),
		RevokedBy: strBin(bins, binRevokedBy),
		RevokedAt: msTime(intBin(bins, binRevokedAt)),
		ExpiresAt: msTime(intBin(bins, binExpiresAt)),
	}
}

func userBins(e revocation.UserEntry) as.BinMap {
	bins := as.BinMap{
		binUserID:        e.UserID,
		binRevokedBefore: e.RevokedBefore.Unix(),
		binRevokedBy:     e.RevokedBy,
		binRevokedAt:     e.RevokedAt.UnixMilli(),
		binExpiresAt:     e.ExpiresAt.UnixMilli(),
	}
	putIfSet(bins, binReason, e.Reason)
	return bins
}

func userFromBins(bins as.BinMap) revocation.UserEntry {
	return revocation.UserEntry{
		UserID:        strBin(bins, binUserID),
		RevokedBefore: time.Unix(intBin(bins, binRevokedBefore), 0).UTC(),
		Reason:        strBin(bins, binReason),
		RevokedBy:     strBin(bins, binRevokedBy),
		RevokedAt:     msTime(intBin(bins, binRevokedAt)),
		ExpiresAt:     msTime(intBin(bins, binExpiresAt)),
	}
}

// Aerospike has no empty bins: an empty value is simply not written.
func putIfSet(bins as.BinMap, name, v string) {
	if v != "" {
		bins[name] = v
	}
}

func strBin(bins as.BinMap, name string) string {
	s, _ := bins[name].(string)
	return s
}

// intBin reads an integer bin. The client returns int on 64-bit platforms.
func intBin(bins as.BinMap, name string) int64 {
	switch v := bins[name].(type) {
	case int:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func msTime(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// live reports whether an entry has not passed its expiresAt yet.
func live(bins as.BinMap, now time.Time) bool {
	return now.Before(msTime(intBin(bins, binExpiresAt)))
}

// ttlSeconds is the record TTL for an entry expiring at expiresAt: rounded
// up to whole seconds, and at least one (zero would mean "namespace
// default", which is "never" in this namespace).
func ttlSeconds(expiresAt, now time.Time) uint32 {
	secs := math.Ceil(expiresAt.Sub(now).Seconds())
	return uint32(min(max(secs, 1), math.MaxUint32-2))
}
