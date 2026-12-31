package storetest

// The suite of the two the read of one named document asks of the searches alone — the exact path
// (Filter.PathExact, where a prefix would admit a sibling: notes/ab beside notes/a) and the admission of
// the never-current types (IncludeNotCurrentTypes: a named Task is read as the concept's own read admitted
// it) — in both modes. The ordinary searches keep the exclusion: without the flag a Task's chunks answer
// nothing.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ExactPathAndNamedTasks is the suite of the exact path and the named tasks on a search: what each keeps,
// in both modes, and the limit spent on the one path asked for.
func ExactPathAndNamedTasks(t *testing.T, open factory) {
	t.Helper()
	r := open(t)
	ops := seedBundle(t, r, slugOps)
	seeded := map[string]store.UpsertConceptResult{}
	for _, p := range []string{"notes/a", "notes/ab", "notes/b"} {
		c := seedConcept(t, r, ops, &concept{path: p, typ: typeNote,
			chunks: []store.ChunkInput{{Text: "строка номер " + p}}})
		seedVectors(t, r, c, "m", unitAt(0))
		seeded[p] = c
	}
	task := seedConcept(t, r, ops, &concept{path: "tasks/one", typ: okf.TaskType, status: okf.TaskOpen,
		chunks: []store.ChunkInput{{Text: "строка номер tasks/one"}, {Text: "строка номер tasks/two"}}})
	seedVectors(t, r, task, "m", unitAt(0), unitAt(1))

	for _, m := range datedModes(t, r) {
		// A prefix admits the sibling; the exact path does not, and the limit is spent on the one asked for.
		prefix := store.Filter{PathPrefix: "notes/a"}
		hits, err := m.run(&prefix, 50)
		require.NoError(t, err, m.name)
		assert.ElementsMatch(t, []string{"notes/a", "notes/ab"}, hitPaths(hits), "%s: the prefix admits the sibling", m.name)

		exact := store.Filter{PathExact: "notes/a"}
		hits, err = m.run(&exact, 50)
		require.NoError(t, err, m.name)
		assert.Equal(t, []string{"notes/a"}, hitPaths(hits), "%s: the exact path keeps the sibling out", m.name)
		one, err := m.run(&exact, 1)
		require.NoError(t, err, m.name)
		require.Len(t, one, 1, "%s: the limit", m.name)
		assert.Equal(t, "notes/a", one[0].Path, "%s: the limit is spent on the path asked for", m.name)
		assert.Equal(t, seeded["notes/a"].ID, one[0].ConceptID, "%s: the one path's own chunk", m.name)
	}

	// A named task: the ordinary searches keep it out; the read of one document admits it, its chunks ranked.
	ordinary := store.Filter{}
	for _, m := range datedModes(t, r) {
		hits, err := m.run(&ordinary, 50)
		require.NoError(t, err, m.name)
		assert.NotContains(t, hitPaths(hits), "tasks/one", "%s: the ordinary search keeps the task out", m.name)
	}
	named := store.Filter{PathExact: "tasks/one", IncludeNotCurrentTypes: true}
	for _, m := range datedModes(t, r) {
		hits, err := m.run(&named, 50)
		require.NoError(t, err, m.name)
		assert.Equal(t, []string{"tasks/one", "tasks/one"}, hitPaths(hits), "%s: the named task's chunks are ranked", m.name)
	}
	// Without the flag the exact path alone keeps the task out, as before.
	unlifted := store.Filter{PathExact: "tasks/one"}
	for _, m := range datedModes(t, r) {
		hits, err := m.run(&unlifted, 50)
		require.NoError(t, err, m.name)
		assert.Empty(t, hits, "%s: the exclusion holds without the flag", m.name)
	}
}
