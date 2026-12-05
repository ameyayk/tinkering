// Package audit records admin actions in a permanent log.
//
// Blacklist entries expire, so this log is the lasting record of who revoked
// or reassigned what, and when. Stores must only ever append to it.
package audit

import (
	"context"
	"time"
)

// Action is the kind of admin action recorded.
type Action string

const (
	TokenRevoked   Action = "TOKEN_REVOKED"
	TokenRestored  Action = "TOKEN_RESTORED"
	UserRevoked    Action = "USER_REVOKED"
	UserRestored   Action = "USER_RESTORED"
	TodoReassigned Action = "TODO_REASSIGNED"
)

// Entry is one audit record.
type Entry struct {
	ActorID  string
	Action   Action
	TargetID string // jti, user id or todo id
	Reason   string
	At       time.Time
}

// Log appends entries to the audit log.
type Log interface {
	Record(ctx context.Context, e Entry) error
}
