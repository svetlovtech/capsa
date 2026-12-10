package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The row's nid is the node's own id, and it keeps who asked and of what
// bundle.
func TestAQueryLogRowCarriesItsNodeIdAndItsAskers(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	score := float32(0.7)
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "как задепроить", "", modeVector, 150*time.Millisecond, 3, &score, nil))
	require.NoError(t, r.QueryLog(ctx, tokenTok, toolAdminSearch, "x y", "bundle-id", modeVectorRerank, 5*time.Millisecond, 1, nil, nil))
	row, found, err := r.One(ctx, helixdb.LabelQueryLog, "tool", toolAdminSearch, "$id", "nid", "token_id", "bundle")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, row.Int64("$id"), row.Int64("nid"), "nid is the node's own id")
	assert.Equal(t, tokenTok, row.Str("token_id"))
	assert.Equal(t, "bundle-id", row.Str("bundle"))
}
