package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the audit log's two reads.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestAuditStubs(t *testing.T) {
	familyStubs(t, "audit", []string{
		"AuditHead",
		"RecentAudit",
	})
}
