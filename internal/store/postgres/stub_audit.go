package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the audit log's two reads. Every method in this file answers ErrNotBuilt. A
// port takes its methods off, and deletes the file with its test.

func (s *Store) AuditHead(_ context.Context) (int64, error) {
	return 0, notBuilt("AuditHead")
}

func (s *Store) RecentAudit(_ context.Context, _ int) ([]store.AuditEntry, error) {
	return nil, notBuilt("RecentAudit")
}
