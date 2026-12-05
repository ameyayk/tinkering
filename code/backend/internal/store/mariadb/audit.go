package mariadb

import (
	"context"
	"database/sql"

	"todoapp/internal/audit"
)

// Audit appends to the admin_audit table. The app's database account should
// only have SELECT and INSERT on it (see DB-Specs/model.sql).
type Audit struct {
	db *sql.DB
}

// NewAudit returns an Audit log.
func NewAudit(db *sql.DB) *Audit { return &Audit{db: db} }

var _ audit.Log = (*Audit)(nil)

func (a *Audit) Record(ctx context.Context, e audit.Entry) error {
	_, err := a.db.ExecContext(ctx, `
		INSERT INTO admin_audit (actor_id, action, target_id, reason, occurred_at)
		VALUES (?, ?, ?, ?, ?)`,
		e.ActorID, string(e.Action), e.TargetID, nullString(e.Reason), e.At.UTC())
	return err
}
