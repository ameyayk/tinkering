package mariadb_test

import (
	"context"
	"time"

	"todoapp/internal/audit"
)

func contextWithTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

func auditEntry(actorID string, at time.Time) audit.Entry {
	return audit.Entry{ActorID: actorID, Action: audit.TokenRevoked, TargetID: "jti", Reason: "test", At: at}
}
