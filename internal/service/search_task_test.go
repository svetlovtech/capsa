package service

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// taskNeedle is a word the fixture alone writes: a query of it finds, by its words, the concepts that carry it.
const taskNeedle = "velmoraquin"

// A Task is never a hit of a search, whatever status it stands at. The vocabulary reads a Task stored at
// `status: stable` — which an absent status reads as — as an open task, and a filter that asked the status
// alone let it through: the filter asks the type, as the listing does. The twin of the Tasks — a Note with the
// same word — is found in both modes, so an answer without a Task is the type's doing and not the query's.
// With the test server: a skip is not a pass.
func TestSearchNeverShowsATask(t *testing.T) {
	svc := quietService(t, embedtest.NewFake(store.VectorDim), Config{})
	writer := token(t, svc, store.ScopeWrite)
	files := map[string]string{
		"tasks/stable": "---\ntype: Task\ntitle: Ship the " + taskNeedle + "\nstatus: stable\n---\nDo the " + taskNeedle + " work.\n",
		"tasks/absent": "---\ntype: Task\ntitle: Check the " + taskNeedle + "\n---\nCheck the " + taskNeedle + " twice.\n",
		"tasks/open":   "---\ntype: Task\ntitle: Open the " + taskNeedle + "\nstatus: open\n---\nOpen the " + taskNeedle + ".\n",
		"notes/twin":   "---\ntype: Note\ntitle: The " + taskNeedle + " note\n---\nThe " + taskNeedle + " is a note.\n",
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, files[path])
		require.NoError(t, err, path)
	}
	reader := token(t, svc, store.ScopeRead)
	tasks := []string{"kb/tasks/stable", "kb/tasks/absent", "kb/tasks/open"}
	for _, mode := range []string{ModeVector, ModeWord} {
		for _, notCurrent := range []bool{false, true} {
			res, err := svc.Search(t.Context(), reader, &Query{Text: taskNeedle, Bundle: "kb", Mode: mode, Limit: 10, IncludeNotCurrent: notCurrent})
			require.NoError(t, err)
			paths := hitPathsOf(res)
			assert.Contains(t, paths, "kb/notes/twin", "%s, not current %t: the twin is found", mode, notCurrent)
			for _, task := range tasks {
				assert.NotContains(t, paths, task, "%s, not current %t: a Task is never a hit", mode, notCurrent)
			}
		}
	}

	// A caller that names the type gets no hit and no error: a Task is not searched — task_list shows them.
	res, err := svc.Search(t.Context(), reader, &Query{Text: taskNeedle, Bundle: "kb", Type: okf.TaskType, Mode: ModeWord, Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, res.Hits, "type: Task answers no hit")
}
