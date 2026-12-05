// Package cursor encodes the opaque pagination cursors the stores hand out.
// Clients must treat a cursor as an opaque string.
package cursor

import (
	"encoding/base64"
	"encoding/json"
	"strconv"

	"todoapp/internal/apperr"
)

// ErrBad is returned for a cursor that cannot be decoded.
var ErrBad = apperr.Invalid("cursor", "malformed or expired cursor")

var enc = base64.RawURLEncoding

// Encode returns v as a cursor. Database stores use it for keyset cursors.
func Encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic("cursor: " + err.Error()) // only called with plain structs
	}
	return enc.EncodeToString(b)
}

// Decode reads a cursor made by Encode into v.
func Decode(c string, v any) error {
	b, err := enc.DecodeString(c)
	if err != nil || json.Unmarshal(b, v) != nil {
		return ErrBad
	}
	return nil
}

// Offset pages through an in-memory slice. Stores that sort small result
// sets in memory (the in-memory stores, the Aerospike blacklist) use it.
func Offset[T any](items []T, c string, limit int) ([]T, string, error) {
	off := 0
	if c != "" {
		b, err := enc.DecodeString(c)
		if err != nil {
			return nil, "", ErrBad
		}
		if off, err = strconv.Atoi(string(b)); err != nil || off < 0 {
			return nil, "", ErrBad
		}
	}
	if off >= len(items) {
		return []T{}, "", nil
	}
	end := min(off+limit, len(items))
	next := ""
	if end < len(items) {
		next = enc.EncodeToString([]byte(strconv.Itoa(end)))
	}
	return items[off:end], next, nil
}
