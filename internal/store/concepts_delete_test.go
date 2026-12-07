package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// The import's prune: what the directory no longer names goes, with
// everything under it and its row; a live lease keeps a task, a lease that
// ran out does not.
func TestDeleteConceptsNotInKeepsWhatALeaseHolds(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	putConcept(t, r, b, "a", "a-0", "a-1")
	putConcept(t, r, b, pathKept)
	_, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", "a-linked"), actorAgent, WriteOptions{
		ExpectedVersion: 1, Links: []LinkInput{{Kind: kindLink, Path: pathKept}}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeLinks))

	task := func(path string) int64 {
		c := concept(b.ID, path, path)
		c.Type = okf.TaskType
		res, err := r.UpsertConcept(ctx, c, actorAgent)
		require.NoError(t, err)
		return res.ID
	}
	held := task(pathTasksHeld)
	lease(t, r, held, tokenHolder, 60_000)
	free := task("tasks/free")
	lease(t, r, free, tokenHolder, 60_000)
	expire(t, r, free)

	audit := AuditRow{TokenID: tokenTok, Actor: "importer", Action: actionConceptDelete}
	deleted, _, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{pathKept, pathTasksHeld}, &audit)
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted, "a and the free task — its lease ran out")

	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelConcept), "kept and the held task stay")
	_, err = r.GetConcept(ctx, b.ID, "a")
	require.ErrorIs(t, err, ErrNotFound)

	// Everything under a deleted concept went with it, and its edges.
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelChunk), "a's chunks went with it")
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelVersion), "kept's version node and the free task's stay; a's went")
	assert.Equal(t, int64(0), countEdges(ctx, t, r, helixdb.EdgeLinks), "the edge into kept went with a; kept stays")
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelTag), "the tag node stays")

	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	paths := map[string]bool{}
	for _, row := range rows {
		assert.Equal(t, actionConceptDelete, row.Action)
		assert.Equal(t, "importer", row.Actor)
		paths[row.Path] = true
		detail := auditDetail(t, &row)
		assert.Equal(t, true, detail["deleted"])
		assert.Equal(t, true, detail[extraChanged])
		if row.Path == "a" {
			assert.EqualValues(t, 2, detail[extraVersion], "the version it had")
		}
	}
	assert.Equal(t, map[string]bool{"a": true, "tasks/free": true}, paths, "a row per deleted concept")
	require.Len(t, rows, 2, "no other write of this test recorded a row")

	// The held task alone is no longer named: its live lease keeps it. And
	// without an audit row the prune deletes the same way and writes none.
	deleted, keptCount, err := r.DeleteConceptsNotIn(ctx, b.ID, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted, "kept goes now")
	assert.Equal(t, int64(1), keptCount, "the held task stays")
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 2, "no new row without an audit")
	_, err = r.GetConcept(ctx, b.ID, pathTasksHeld)
	require.NoError(t, err)

	// Nothing to delete, and an unknown bundle.
	deleted, keptCount, err = r.DeleteConceptsNotIn(ctx, b.ID, []string{pathTasksHeld}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(0), deleted)
	assert.Equal(t, int64(0), keptCount, "named, so not a candidate")
	deleted, keptCount, err = r.DeleteConceptsNotIn(ctx, "00000000-0000-0000-0000-000000000000", []string{"x"}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(0), deleted)
	assert.Equal(t, int64(0), keptCount)
}
