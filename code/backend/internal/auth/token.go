// Package auth issues and verifies access tokens and runs the OAuth sign-in
// flow. It uses only the standard library.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/id"
)

// MinKeyLen is the shortest signing key accepted (256 bits, the HMAC-SHA256 size).
const MinKeyLen = 32

// ErrInvalidToken covers every way a token can fail verification. The
// reason is not given to clients.
var ErrInvalidToken = apperr.New(apperr.KindUnauthorized, "INVALID_TOKEN", "the access token is invalid or expired")

// Claims are the JWT claims this service issues.
type Claims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"` // user id
	Role      string `json:"role"`
	ID        string `json:"jti"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// The only header this service writes or accepts.
const jwtHeader = `{"alg":"HS256","typ":"JWT"}`

var (
	b64url        = base64.RawURLEncoding
	encodedHeader = b64url.EncodeToString([]byte(jwtHeader))
)

// Signer issues and verifies HS256 JWTs.
type Signer struct {
	key    []byte
	issuer string
	ttl    time.Duration
	skew   time.Duration
	now    func() time.Time
}

// NewSigner returns a Signer. ttl is the token lifetime and skew the clock
// drift allowed when checking iat and exp.
func NewSigner(key []byte, issuer string, ttl, skew time.Duration) (*Signer, error) {
	if len(key) < MinKeyLen {
		return nil, errors.New("auth: signing key must be at least 32 bytes")
	}
	if ttl <= 0 {
		return nil, errors.New("auth: token TTL must be positive")
	}
	return &Signer{key: key, issuer: issuer, ttl: ttl, skew: skew, now: time.Now}, nil
}

// TTL returns the token lifetime.
func (s *Signer) TTL() time.Duration { return s.ttl }

// Issue returns a signed token for the user and its claims.
func (s *Signer) Issue(userID, role string) (string, Claims, error) {
	now := s.now()
	c := Claims{
		Issuer:    s.issuer,
		Subject:   userID,
		Role:      role,
		ID:        id.New(),
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(s.ttl).Unix(),
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", Claims{}, err
	}
	signingInput := encodedHeader + "." + b64url.EncodeToString(payload)
	return signingInput + "." + b64url.EncodeToString(s.mac(signingInput)), c, nil
}

// Verify checks the token's signature and time claims and returns its claims.
func (s *Signer) Verify(token string) (Claims, error) {
	header, payload, sig, ok := split3(token)
	if !ok {
		return Claims{}, ErrInvalidToken
	}
	// Accept only our exact header. This rules out "alg":"none" and every
	// other algorithm.
	rawHeader, err := b64url.DecodeString(header)
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var h struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(rawHeader, &h) != nil || h.Alg != "HS256" {
		return Claims{}, ErrInvalidToken
	}
	gotSig, err := b64url.DecodeString(sig)
	if err != nil || !hmac.Equal(gotSig, s.mac(header+"."+payload)) {
		return Claims{}, ErrInvalidToken
	}
	rawPayload, err := b64url.DecodeString(payload)
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(rawPayload, &c); err != nil {
		return Claims{}, ErrInvalidToken
	}
	now := s.now()
	switch {
	case c.Issuer != s.issuer,
		c.Subject == "", c.ID == "",
		now.After(time.Unix(c.ExpiresAt, 0).Add(s.skew)),
		now.Add(s.skew).Before(time.Unix(c.IssuedAt, 0)):
		return Claims{}, ErrInvalidToken
	}
	return c, nil
}

func (s *Signer) mac(signingInput string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(signingInput))
	return m.Sum(nil)
}

func split3(token string) (a, b, c string, ok bool) {
	a, rest, ok1 := strings.Cut(token, ".")
	b, c, ok2 := strings.Cut(rest, ".")
	if !ok1 || !ok2 || strings.Contains(c, ".") || a == "" || b == "" || c == "" {
		return "", "", "", false
	}
	return a, b, c, true
}
