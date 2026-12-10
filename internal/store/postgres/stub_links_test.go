package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the links' reads, the relink pass and the literal search.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestLinksStubs(t *testing.T) {
	familyStubs(t, "links", []string{
		"CountLinks",
		"ListDependsOn",
		"ListNeighbors",
		"RelinkBundle",
		"SearchLiteral",
	})
}
