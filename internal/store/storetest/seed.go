package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// seedBundle makes a bundle through the store and writes no audit row: a
// test counts the rows of what it tests.
func seedBundle(t *testing.T, r store.Store, slug string) *store.Bundle {
	t.Helper()
	b, err := r.UpsertBundle(t.Context(), slug, slug, "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	return b
}

// isUUID says whether s is a uuid in the lower-case, hyphenated form every
// API hands out.
func isUUID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
