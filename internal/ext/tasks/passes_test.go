package tasks

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/worker"
)

// The plugin gives two rows of the worker's list, built for a door that is nil: the names the worker logs —
// the janitor's in the janitors' block, the ranks' in the start's — a bound of a minute, no stamp (both are
// of every tick while they stand in the list) and a run. Nothing is called: a nil door builds the rows and
// is touched by the run alone.
func TestThePluginGivesTheJanitorAndTheRanksRows(t *testing.T) {
	rows := New().Passes(nil)
	require.Len(t, rows, 2)
	head, start := rows[0], rows[1]
	assert.Equal(t, "release-expired-tasks", head.Name)
	assert.Equal(t, worker.Head, head.Place, "the janitors' block: before every core row")
	assert.Equal(t, "fill-task-ranks", start.Name)
	assert.Equal(t, worker.Start, start.Place, "the start's block: the first tick alone")
	for _, row := range rows {
		assert.Equal(t, time.Minute, row.Bound, row.Name)
		assert.Nil(t, row.Stamp, "%s: a pass of every tick carries no stamp", row.Name)
		assert.NotNil(t, row.Run, row.Name)
		assert.Empty(t, row.Plugin, "%s: the root sets the plugin from the registry's entry", row.Name)
		assert.True(t, row.Due(time.Now()), row.Name)
	}
}
