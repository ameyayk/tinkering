// Package apperr defines errors that are safe to show to API clients.
//
// Packages return these (or wrap them) for conditions a client can act on.
// Any other error is treated as internal: it is logged and the client sees a
// generic 500.
package apperr

// Kind classifies an error. The HTTP layer maps each kind to a status code.
type Kind int

const (
	KindInvalid      Kind = iota + 1 // 400
	KindUnauthorized                 // 401
	KindForbidden                    // 403
	KindNotFound                     // 404
	KindConflict                     // 409
	KindPrecondition                 // 412
	KindUnavailable                  // 503
)

// Error is an error with a stable, machine-readable code.
type Error struct {
	Kind    Kind
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// New returns an Error.
func New(kind Kind, code, message string) *Error {
	return &Error{Kind: kind, Code: code, Message: message}
}

// Invalid reports a request field that failed validation.
func Invalid(field, message string) *Error {
	return New(KindInvalid, "VALIDATION_FAILED", field+": "+message)
}

// Shared errors. Compare with errors.Is.
var (
	ErrNotFound        = New(KindNotFound, "NOT_FOUND", "not found")
	ErrForbidden       = New(KindForbidden, "FORBIDDEN_ROLE", "your role does not allow this action")
	ErrUnauthenticated = New(KindUnauthorized, "UNAUTHENTICATED", "missing or invalid credentials")
	ErrStale           = New(KindPrecondition, "STALE_VERSION", "the resource changed since you read it")
)
