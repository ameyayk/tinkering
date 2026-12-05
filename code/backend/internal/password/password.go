// Package password hashes and verifies passwords with PBKDF2-HMAC-SHA256.
//
// Encoded form: pbkdf2-sha256$<iterations>$<base64 salt>$<base64 key>
package password

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// DefaultIterations follows the OWASP recommendation for PBKDF2-HMAC-SHA256.
const DefaultIterations = 600_000

const (
	scheme        = "pbkdf2-sha256"
	saltLen       = 16
	keyLen        = 32
	maxIterations = 10_000_000 // stops a crafted hash from tying up the CPU
)

var b64 = base64.RawStdEncoding

// Hash returns the encoded hash of pw using DefaultIterations.
func Hash(pw string) (string, error) {
	return HashWithIterations(pw, DefaultIterations)
}

// HashWithIterations is Hash with an explicit cost. Tests use a low cost.
func HashWithIterations(pw string, iterations int) (string, error) {
	if iterations < 1 || iterations > maxIterations {
		return "", fmt.Errorf("password: iterations %d out of range", iterations)
	}
	salt := make([]byte, saltLen)
	_, _ = rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, pw, salt, iterations, keyLen)
	if err != nil {
		return "", fmt.Errorf("password: %w", err)
	}
	return fmt.Sprintf("%s$%d$%s$%s", scheme, iterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether pw matches the encoded hash. It returns false for a
// hash it cannot parse.
func Verify(encoded, pw string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != scheme {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > maxIterations {
		return false
	}
	salt, err := b64.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := b64.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iterations, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}
