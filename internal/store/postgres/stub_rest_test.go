package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the near edges, the resends and the rest.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestRestStubs(t *testing.T) {
	familyStubs(t, "rest", []string{
		"CountNearWaiting",
		"NearOf",
		"NearPass",
		"Resends",
		"Rows",
	})
}
