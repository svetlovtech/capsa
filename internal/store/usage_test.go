package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

var _ usage.Sink = (*Repo)(nil)

func delta(day string, calls int64) usage.Delta {
	return usage.Delta{Day: day, Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: calls, Texts: calls * 2}
}

// A usage row is a node of its own label and no audit row: the feed never
// shows it.
func TestAGrownUsageRowIsNoAuditRow(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	require.NoError(t, r.GrowUsage(ctx, []usage.Delta{delta("2026-01-05", 3)}, Unawaited()))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelUsage))
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelAudit), "the row is no audit row")
}

// Two writers growing one row at once leave one node: a conflicting request
// is sent again whole or not at all.
func TestTwoWritersGrowingOneRowLeaveOneNode(t *testing.T) {
	r := newRepo(t)
	const writers, rounds = 2, 20
	for range rounds {
		start := make(chan struct{})
		done := make(chan error, writers)
		for range writers {
			go func() {
				<-start
				done <- r.GrowUsage(t.Context(), []usage.Delta{delta("2026-02-01", 1)}, Unawaited())
			}()
		}
		close(start)
		for range writers {
			require.NoError(t, <-done)
		}
	}
	assert.Equal(t, int64(1), countNodes(t.Context(), t, r, helixdb.LabelUsage))
}
