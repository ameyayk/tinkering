package memory

import (
	"context"
	"slices"
	"sync"

	"todoapp/internal/audit"
)

// Audit is an in-memory, append-only audit.Log.
type Audit struct {
	mu      sync.Mutex
	entries []audit.Entry
}

var _ audit.Log = (*Audit)(nil)

func (a *Audit) Record(_ context.Context, e audit.Entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}

// Entries returns a copy of everything recorded, oldest first.
func (a *Audit) Entries() []audit.Entry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.entries)
}
