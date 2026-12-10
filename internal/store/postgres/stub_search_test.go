package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the searches, the normalised words and the grep.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestSearchStubs(t *testing.T) {
	familyStubs(t, "search", []string{
		"EnsureSubstring",
		"FillTextNorm",
		"SearchFTS",
		"SearchGrep",
		"SearchVector",
		"SetNormalisedWords",
	})
}
