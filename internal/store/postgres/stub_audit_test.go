package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the audit log's reads, the feed, the pulse, the seek, the query log, the usage and the tokens.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestAuditStubs(t *testing.T) {
	familyStubs(t, "audit", []string{
		"Audit",
		"AuditAfter",
		"AuditHead",
		"ChangeTicks",
		"Changes",
		"ChangesOf",
		"CreateToken",
		"CreateTokenWithGroups",
		"FirstChangeSince",
		"FoldQueryLog",
		"GetTokenByHash",
		"GetTokenByName",
		"GrowUsage",
		"ListTokens",
		"PruneQueryLog",
		"QueriesBefore",
		"QueryByID",
		"QueryLog",
		"QueryStats",
		"QueryTicks",
		"RecentAudit",
		"RecentChanges",
		"RecentQueries",
		"ReleaseTokenName",
		"RevokeToken",
		"TouchToken",
		"UsageRows",
	})
}
