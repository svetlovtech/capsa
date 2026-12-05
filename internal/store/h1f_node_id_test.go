package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// H1f pins the concept's read-back by its node id.

// OneByID is the one node of an id, with exactly the asked properties; an
// unknown id is no row, and no error.
func TestOneByID(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res := putConcept(t, r, b, "a", "a-0")

	row, found, err := r.OneByID(ctx, res.ID, "path", "version")
	require.NoError(t, err)
	require.True(t, found, "the concept is there")
	assert.Equal(t, "a", row.Str("path"))
	assert.Equal(t, 1, row.Int("version"))
	assert.False(t, row.Has("title"), "exactly the asked properties")

	row, found, err = r.OneByID(ctx, res.ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, res.ID, row.ID(), "no properties named: the row is $id")

	_, found, err = r.OneByID(ctx, res.ID+1_000_000)
	require.NoError(t, err)
	assert.False(t, found, "an unknown id is no row, and no error")
}

// The prune's paths a test can reach, and the engine's diagnostics: a linked
// concept deleted, a skill deleted with its file, two tasks kept under live
// leases — and `missing_indexes` names no `Concept.$id` (H1f: a concept is
// read back by its node id; a page on `$id` walks the label). The delete's
// retry branch — the concept moved on since the page — has no deterministic
// trigger without concurrency (a version bump between the page and the
// delete); the diagnostics cover the paths a test can reach.
func TestPruneLeavesNoConceptIDScan(t *testing.T) {
	c := testdb.New(t) // the diagnostics client: the same server
	r := newRepo(t)    // empties the graph again; the seed comes after both
	ctx := t.Context()
	b := seedBundle(t, r, "kb")

	// kept is linked into; a hangs on it and goes with the prune.
	putConcept(t, r, b, "kept")
	putConcept(t, r, b, "a", "a-0")
	_, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", "a-linked"), "agent", WriteOptions{
		ExpectedVersion: 1, Links: []LinkInput{{Kind: "link", Path: "kept"}}})
	require.NoError(t, err)

	task := func(path string) int64 {
		tc := concept(b.ID, path, path)
		tc.Type = "Task"
		res, err := r.UpsertConcept(ctx, tc, "agent")
		require.NoError(t, err)
		return res.ID
	}
	held := task("tasks/held")
	free := task("tasks/free")
	lease(t, r, held, "holder", 60_000)
	lease(t, r, free, "holder", 60_000)

	// A skill with a file: the skills twin of the prune deletes it whole.
	droppedSkill, err := r.PutSkillWithFiles(ctx, skill(b.ID, "skills/drop", "drop"), "import", fileSet("c.md"), WriteOptions{})
	require.NoError(t, err)

	audit := AuditRow{TokenID: "tok", Actor: "importer", Action: "concept.delete"}
	// skills/drop is a concept too: named, so the skills twin deletes it.
	gone, keptCount, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"kept", "tasks/held", "skills/drop"}, &audit)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "a went; the free task is held by its lease")
	assert.Equal(t, int64(1), keptCount, "tasks/free stays")
	gone, err = r.DeleteSkillsNotIn(ctx, b.ID, []string{"kept", "tasks/held"}, &audit)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "the skill went, with its file")
	gone, keptCount, err = r.DeleteConceptsNotIn(ctx, b.ID, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "kept goes now")
	assert.Equal(t, int64(2), keptCount, "both tasks stay under their leases")
	_, err = r.GetConcept(ctx, b.ID, "tasks/held")
	require.NoError(t, err)
	list, err := r.ListSkillFiles(ctx, droppedSkill.ID)
	require.NoError(t, err)
	assert.Empty(t, list, "the deleted skill's file went with it")

	var missing *helixdb.Check
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	for i := range checks {
		if checks[i].ID == "queries.missing_indexes" {
			missing = &checks[i]
		}
	}
	require.NotNil(t, missing, "the server's diagnostics carry the missing-index check")
	assert.NotContains(t, missing.Summary+" "+missing.Detail, "Concept.$id",
		"the prune reads a concept back by its node id, not by a page on $id")
}
