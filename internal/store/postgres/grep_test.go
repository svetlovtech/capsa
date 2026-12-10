package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The grep builds no index: EnsureSubstring answers nil and changes nothing, at every call.
func TestEnsureSubstringBuildsNothing(t *testing.T) {
	s := newEmptyStore(t)
	for range 2 {
		require.NoError(t, s.EnsureSubstring(t.Context()))
	}
}
