package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the links' reads, the relink pass, the literal search and the graph.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestLinksStubs(t *testing.T) {
	familyStubs(t, "links", []string{
		"BundleGraph",
		"CountLinks",
		"ListDependsOn",
		"ListNeighbors",
		"RelinkBundle",
		"SearchLiteral",
	})
}
