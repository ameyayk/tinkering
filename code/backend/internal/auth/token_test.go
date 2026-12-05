package auth

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

func newTestSigner(t *testing.T, now time.Time) *Signer {
	t.Helper()
	s, err := NewSigner(testKey, "test", 15*time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
	return s
}

func TestIssueVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newTestSigner(t, now)
	tok, issued, err := s.Issue("user-1", "USER")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Verify(tok)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got != issued || got.Subject != "user-1" || got.Role != "USER" || got.ID == "" {
		t.Fatalf("claims = %+v, issued %+v", got, issued)
	}
}

func TestVerifyRejects(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newTestSigner(t, now)
	tok, _, _ := s.Issue("user-1", "USER")
	header, payload, sig, _ := split3(tok)

	forge := func(h, p string) string {
		in := b64url.EncodeToString([]byte(h)) + "." + b64url.EncodeToString([]byte(p))
		return in + "." + b64url.EncodeToString(s.mac(in))
	}
	adminPayload := func() string {
		raw, _ := b64url.DecodeString(payload)
		var c Claims
		_ = json.Unmarshal(raw, &c)
		c.Role = "ADMIN"
		out, _ := json.Marshal(c)
		return string(out)
	}()

	otherKey, _ := NewSigner([]byte(strings.Repeat("x", 32)), "test", time.Minute, 0)
	otherTok, _, _ := otherKey.Issue("user-1", "ADMIN")

	tests := map[string]string{
		"empty":                 "",
		"two parts":             header + "." + payload,
		"tampered payload":      header + "." + b64url.EncodeToString([]byte(adminPayload)) + "." + sig,
		"alg none":              b64url.EncodeToString([]byte(`{"alg":"none"}`)) + "." + payload + ".",
		"alg none with sig":     forge(`{"alg":"none","typ":"JWT"}`, adminPayload),
		"other alg":             forge(`{"alg":"HS512","typ":"JWT"}`, adminPayload),
		"signed with other key": otherTok,
		"four parts":            tok + ".x",
	}
	for name, token := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := s.Verify(token); err == nil {
				t.Fatal("Verify accepted a bad token")
			}
		})
	}
}

func TestVerifyTime(t *testing.T) {
	issuedAt := time.Unix(1_800_000_000, 0)
	tok, _, _ := newTestSigner(t, issuedAt).Issue("u", "USER")

	tests := []struct {
		name string
		now  time.Time
		ok   bool
	}{
		{"just issued", issuedAt, true},
		{"expired within skew", issuedAt.Add(15*time.Minute + 30*time.Second), true},
		{"expired past skew", issuedAt.Add(15*time.Minute + 2*time.Minute), false},
		{"issued in the future within skew", issuedAt.Add(-30 * time.Second), true},
		{"issued in the future past skew", issuedAt.Add(-2 * time.Minute), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newTestSigner(t, tt.now).Verify(tok)
			if (err == nil) != tt.ok {
				t.Fatalf("Verify err = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestVerifyWrongIssuer(t *testing.T) {
	now := time.Now()
	other, _ := NewSigner(testKey, "someone-else", time.Minute, 0)
	tok, _, _ := other.Issue("u", "ADMIN")
	if _, err := newTestSigner(t, now).Verify(tok); err == nil {
		t.Fatal("accepted a token from another issuer sharing the key")
	}
}

func TestStateSealer(t *testing.T) {
	s, err := NewStateSealer(testKey)
	if err != nil {
		t.Fatal(err)
	}
	in := LoginState{Provider: "google", State: "st", Verifier: "v", ExpiresAt: time.Now().Add(time.Minute).Unix()}
	sealed, err := s.Seal(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "st") && strings.Contains(sealed, "google") {
		t.Fatal("sealed state looks like plain text")
	}
	got, err := s.Open(sealed)
	if err != nil || got != in {
		t.Fatalf("Open = %+v, %v", got, err)
	}

	// Flip one byte: authentication must fail.
	raw, _ := b64url.DecodeString(sealed)
	raw[len(raw)-1] ^= 1
	if _, err := s.Open(b64url.EncodeToString(raw)); err == nil {
		t.Fatal("Open accepted a tampered state")
	}

	expired := in
	expired.ExpiresAt = time.Now().Add(-time.Second).Unix()
	sealed, _ = s.Seal(expired)
	if _, err := s.Open(sealed); err == nil {
		t.Fatal("Open accepted an expired state")
	}
}
