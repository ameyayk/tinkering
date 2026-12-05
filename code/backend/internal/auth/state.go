package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"
)

// LoginState is kept in a cookie between the OAuth redirect and the callback.
type LoginState struct {
	Provider  string `json:"p"`
	State     string `json:"s"`
	Verifier  string `json:"v"` // PKCE code verifier
	Redirect  string `json:"r,omitempty"`
	ExpiresAt int64  `json:"e"`
}

var errBadState = errors.New("auth: invalid login state")

// StateSealer encrypts and authenticates LoginState with AES-256-GCM, so the
// PKCE verifier is neither readable nor changeable by the client.
type StateSealer struct {
	aead cipher.AEAD
	now  func() time.Time
}

// NewStateSealer derives its own key from secret, so the same secret can be
// shared with the token Signer without reusing the key for two purposes.
func NewStateSealer(secret []byte) (*StateSealer, error) {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("todoapp oauth login state v1"))
	block, err := aes.NewCipher(m.Sum(nil))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &StateSealer{aead: aead, now: time.Now}, nil
}

// Seal returns the encrypted state, URL-safe for a cookie value.
func (s *StateSealer) Seal(ls LoginState) (string, error) {
	plain, err := json.Marshal(ls)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return b64url.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil)), nil
}

// Open decrypts the state and checks it has not expired.
func (s *StateSealer) Open(sealed string) (LoginState, error) {
	raw, err := b64url.DecodeString(sealed)
	n := s.aead.NonceSize()
	if err != nil || len(raw) < n {
		return LoginState{}, errBadState
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return LoginState{}, errBadState
	}
	var ls LoginState
	if err := json.Unmarshal(plain, &ls); err != nil {
		return LoginState{}, errBadState
	}
	if s.now().Unix() > ls.ExpiresAt {
		return LoginState{}, errBadState
	}
	return ls, nil
}
