package store

import (
	"encoding/json"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// entryName is a ULID: what an entry's file is named by, under its task.
const entryName = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

// entry is a concept of a task's journal, as a write hands it to the store.
func entry(b *Bundle, path, body string) *Concept {
	c := concept(b.ID, path, body)
	c.Type, c.Status = okf.TaskEntryType, okf.StatusDraft
	c.Frontmatter = []byte(`{"type":"TaskEntry","x-capsa-task":"../a.md"}`)
	c.Content = "---\ntype: TaskEntry\nstatus: draft\nx-capsa-task: ../a.md\n---\n" + body
	c.ContentHash = standInHash(c.Content)
	return c
}

// writeEntry stores an entry as a creation under the task, with the audit row the token signs: the write
// task_note makes.
func writeEntry(t *testing.T, r *Repo, b *Bundle, path, token string, task UnderTask, o *WriteOptions) (UpsertConceptResult, error) {
	t.Helper()
	o.UnderTask, o.MustNotExist = &task, true
	o.Audit = &AuditRow{TokenID: token, Actor: actorAgent, Action: ActionTaskEntry}
	return r.UpsertConceptIf(t.Context(), entry(b, path, "step one"), actorAgent, *o)
}

// entriesOf is the ids of the nodes behind the task's HAS_NOTE edges, oldest first.
func entriesOf(t *testing.T, r *Repo, task int64) []int64 {
	t.Helper()
	q := helix.ReadQuery("test_entries_of")
	q.VarAs("entries", helix.G().N(helix.NodeID(uint64(task))).Out(helixdb.EdgeHasNote).
		OrderBy("nid", helix.OrderAsc).ValueMap(propID))
	var out map[string]json.RawMessage
	require.NoError(t, r.read(t.Context(), q.Returning("entries"), &out))
	rows, err := Rows(out["entries"])
	require.NoError(t, err)
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		require.NoError(t, rows[i].Err())
		ids = append(ids, rows[i].ID())
	}
	return ids
}

// storedAt is whether a concept stands under the bundle's path.
func storedAt(t *testing.T, r *Repo, slug, path string) bool {
	t.Helper()
	row := nodeRow(t.Context(), r, slug+"/"+path, propID)
	return row != nil && row.ID() != 0
}

// An entry is written under the task's lease, in one request: the holder writes freely, a lease of another
// token — live or ran out — refuses the write and names the holder, and a task with no lease takes any token.
// A refused write leaves no node, no edge and no row. Anything that is not the task of that bundle and path
// is not found.
func TestUpsertConceptUnderTask(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "journal")
	me, other := tokenID(1), tokenID(2)

	type arranged struct {
		task int64
		path string
	}
	cases := []struct {
		name    string
		arrange func(t *testing.T) arranged
		options WriteOptions // the lease rule the write carries, beside its token
		token   string       // "" writes with no token
		refused error        // nil: the entry lands
		held    bool         // the refusal names the holder and the end
	}{
		{name: "no lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/free")
			return arranged{id, "tasks/free"}
		}, token: me},
		{name: "the holder's own", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/mine")
			lease(t, r, id, me, 60_000)
			return arranged{id, "tasks/mine"}
		}, token: me},
		{name: "the holder's own, ran out", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/ran-mine")
			lease(t, r, id, me, 60_000)
			expire(t, r, id)
			return arranged{id, "tasks/ran-mine"}
		}, token: me},
		{name: "another token's live lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/theirs")
			lease(t, r, id, other, 60_000)
			return arranged{id, "tasks/theirs"}
		}, token: me, refused: ErrLeaseHeld, held: true},
		{name: "another token's lease, ran out", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/ran-theirs")
			lease(t, r, id, other, 60_000)
			expire(t, r, id)
			return arranged{id, "tasks/ran-theirs"}
		}, token: me, refused: ErrLeaseHeld, held: true},
		{name: "no token, no lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/untokened")
			return arranged{id, "tasks/untokened"}
		}},
		{name: "no token, a live lease", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/held")
			lease(t, r, id, other, 60_000)
			return arranged{id, "tasks/held"}
		}, refused: ErrLeaseHeld, held: true},
		{name: "any lease refuses, under a live one", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/janitor")
			lease(t, r, id, other, 60_000)
			return arranged{id, "tasks/janitor"}
		}, options: WriteOptions{AnyLeaseRefuses: true}, token: me, refused: ErrLeaseHeld, held: true},
		{name: "any lease refuses, under a ran-out one", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/ran-janitor")
			lease(t, r, id, other, 60_000)
			expire(t, r, id)
			return arranged{id, "tasks/ran-janitor"}
		}, options: WriteOptions{AnyLeaseRefuses: true}, token: me},
		{name: "a concept that is not a task", arrange: func(t *testing.T) arranged {
			t.Helper()
			id := seedTyped(t, r, b, "notes/target", typePlaybook, okf.StatusStable)
			return arranged{id, "notes/target"}
		}, token: me, refused: ErrNotFound},
		{name: "another path", arrange: func(t *testing.T) arranged {
			t.Helper()
			id, _ := seedTask(t, r, b, "tasks/elsewhere")
			return arranged{id, "tasks/somewhere-else"}
		}, token: me, refused: ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.arrange(t)
			path := got.path + "/" + entryName
			rows := auditRowsOf(t, r, ActionTaskEntry)
			res, err := writeEntry(t, r, b, path, c.token, UnderTask{ConceptID: got.task, Path: got.path}, &c.options)
			if c.refused == nil {
				require.NoError(t, err)
				assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 1, Created: true}, res)
				assert.Equal(t, []int64{res.ID}, entriesOf(t, r, got.task), "the entry is behind a HAS_NOTE edge from the task")
				assert.Equal(t, rows+1, auditRowsOf(t, r, ActionTaskEntry), "one row, under the lane")
				return
			}
			require.ErrorIs(t, err, c.refused)
			var held *LeaseHeldError
			if c.held {
				require.ErrorAs(t, err, &held)
				assert.Equal(t, claimantHolder, held.Holder)
				assert.False(t, held.Until.IsZero())
				assert.Contains(t, err.Error(), claimantHolder)
			} else {
				assert.NotErrorAs(t, err, &held)
			}
			assert.False(t, storedAt(t, r, b.Slug, path), "a refused entry leaves no node")
			assert.Empty(t, entriesOf(t, r, got.task), "a refused entry is behind no edge")
			assert.Equal(t, rows, auditRowsOf(t, r, ActionTaskEntry), "a refused entry writes no row")
		})
	}
}

// A later write of an entry's path stands under the same rule: the holder changes it, and the edge of its
// task is made again — one stands. Another token's lease refuses a write that changes the entry, and no
// row is written for it; a write that changes nothing is never refused by a lease — a no-op with its row.
func TestUpsertConceptUnderTaskLaterWrites(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "journal")
	me, other := tokenID(1), tokenID(2)
	task, _ := seedTask(t, r, b, "tasks/mine")
	const path = "tasks/mine"
	under := UnderTask{ConceptID: task, Path: path}
	ep := path + "/" + entryName
	first, err := writeEntry(t, r, b, ep, me, under, &WriteOptions{})
	require.NoError(t, err)

	later := func(token, body string, version int) (UpsertConceptResult, error) {
		o := WriteOptions{ExpectedVersion: version, UnderTask: &under,
			Audit: &AuditRow{TokenID: token, Actor: actorAgent, Action: ActionTaskEntry}}
		return r.UpsertConceptIf(t.Context(), entry(b, ep, body), actorAgent, o)
	}
	// The holder changes it: a new version, the edge made again — one stands.
	res, err := later(me, "step two", 1)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Version)
	assert.Equal(t, []int64{first.ID}, entriesOf(t, r, task))
	// Unchanged by the holder: a no-op.
	res, err = later(me, "step two", 2)
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: first.ID, Changed: false, Version: 2}, res, "a no-op answers the stored version")

	// Another token's lease: a change is refused, and no row is written for it.
	lease(t, r, task, other, 60_000)
	rows := auditRowsOf(t, r, ActionTaskEntry)
	_, err = later(me, "step three", 2)
	require.ErrorIs(t, err, ErrLeaseHeld)
	assert.Equal(t, rows, auditRowsOf(t, r, ActionTaskEntry), "a refused later write writes no row")
	// The stored content again: a no-op under another token's lease, with the row of an unchanged write.
	res, err = later(me, "step two", 2)
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: first.ID, Changed: false, Version: 2}, res, "an unchanged write is never refused by a lease")
	assert.Equal(t, rows+1, auditRowsOf(t, r, ActionTaskEntry), "the row of an unchanged write")
	assert.Equal(t, 2, nodeRow(t.Context(), r, b.Slug+"/"+ep, propVersion).Int(propVersion), "no version is written")
	// The new holder does.
	res, err = later(other, "step three", 2)
	require.NoError(t, err)
	assert.Equal(t, 3, res.Version)
	assert.Equal(t, []int64{first.ID}, entriesOf(t, r, task))
}

// A write with no task is the write it was: no edge, and nothing under a key the rule refuses. No id, no
// path or a bundle nobody wrote into is refused before anything is sent.
func TestUpsertConceptUnderTaskRefusedBeforeSent(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "plain")
	task, _ := seedTask(t, r, b, "tasks/one")
	const path = "tasks/one"
	ep := path + "/" + entryName
	res, err := r.UpsertConceptIf(t.Context(), entry(b, ep, "step one"), actorAgent, WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	assert.True(t, res.Created)
	assert.Empty(t, entriesOf(t, r, task), "no task named, no edge")

	_, err = writeEntry(t, r, b, path+"/02ARZ3NDEKTSV4RRFFQ69G5FAV", tokenID(1), UnderTask{}, &WriteOptions{})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = r.UpsertConceptIf(t.Context(), entry(b, path+"/03ARZ3NDEKTSV4RRFFQ69G5FAV", "step one"), actorAgent,
		WriteOptions{MustNotExist: true, UnderTask: &UnderTask{ConceptID: -1, Path: path}})
	require.ErrorIs(t, err, ErrNotFound)
	fresh := &Bundle{ID: newUUID(), Slug: "fresh", Title: "fresh", OKFVersion: "0.3", Settings: json.RawMessage(`{}`)}
	_, err = r.UpsertConceptIn(t.Context(), entry(fresh, "tasks/one/x", "step one"), fresh, actorAgent,
		WriteOptions{MustNotExist: true, UnderTask: &UnderTask{ConceptID: task, Path: path}})
	require.ErrorIs(t, err, ErrNotFound)
	_, found, err := r.One(t.Context(), helixdb.LabelBundle, "slug", "fresh", "id")
	require.NoError(t, err)
	assert.False(t, found, "a refused write leaves no bundle behind")
}

// A link of the kind has_note is no LINKS edge, and its path is among link_paths: the entry is a candidate
// of the relink pass when its task is stored.
func TestWriteKeepsAHasNoteLinkOutOfTheLinks(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "links")
	_, _ = seedTask(t, r, b, "tasks/one")
	const path = "tasks/one"
	ep := "notes/an-entry"
	_, err := r.UpsertConceptIf(t.Context(), entry(b, ep, "step one"), actorAgent, WriteOptions{
		MustNotExist: true,
		Links:        []LinkInput{{Kind: okf.EdgeLink, Path: "tasks/one"}, {Kind: okf.EdgeHasNote, Path: path}},
	})
	require.NoError(t, err)
	row := nodeRow(t.Context(), r, b.Slug+"/"+ep, "link_paths")
	require.NotNil(t, row)
	assert.Equal(t, []string{path}, row.Strs("link_paths"), "a path is named once")
	sources, err := r.RelinkSources(t.Context(), b.Slug, path)
	require.NoError(t, err)
	require.Len(t, sources, 1, "the entry names the task")
}

// Nothing deletes an entry on its own while a task stands behind it. An entry an import gave is never a
// candidate of the prune: the directory not holding it leaves it — its chunks and its edge — named among
// the native paths the prune leaves. The bundle's delete takes it with everything else.
func TestNothingDeletesAnEntryOnItsOwn(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	const path = "tasks/a"
	task := concept(b.ID, path, "the task")
	task.Type, task.Status = okf.TaskType, okf.TaskOpen
	stored, err := r.UpsertConceptIf(ctx, task, actorAgent, WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	ep := path + "/" + entryName
	_, err = r.UpsertConceptIf(ctx, entry(b, ep, "step one"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, Chunks: chunks("step one"),
		UnderTask: &UnderTask{ConceptID: stored.ID, Path: path}})
	require.NoError(t, err)

	missing, native, total, err := r.MissingConcepts(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Empty(t, missing, "an entry is never a candidate")
	assert.ElementsMatch(t, []string{ep, path}, native, "what the directory does not hold, the prune leaves")
	assert.Zero(t, total, "an entry is not counted among what an import gave")

	gone, held, err := r.DeleteConceptsNotIn(ctx, b.ID, nil, &AuditRow{Actor: "cli:import"})
	require.NoError(t, err)
	assert.Zero(t, gone)
	assert.Zero(t, held)
	assert.Len(t, entriesOf(t, r, stored.ID), 1, "the entry stays behind its task's edge")
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelChunk), "its chunks stay")

	require.NoError(t, r.DeleteBundle(ctx, b.Slug, nil))
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelConcept), "the bundle's delete takes the task and its entries")
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelChunk))
	assert.Equal(t, int64(0), countEdges(ctx, t, r, helixdb.EdgeHasNote))
}

// An entry behind no task is an ordinary concept for the delete: its task was never stored, an import gave
// it and the directory no longer holds it, so the prune takes it as any concept — counted with what an
// import gave, deleted with its chunks, and a row of the delete under its path.
func TestAnOrphanEntryIsDeletedAsAnyConcept(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	const path = "tasks/never-stored"
	ep := path + "/" + entryName
	_, err := r.UpsertConceptIf(ctx, entry(b, ep, "step one"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, Chunks: chunks("step one")})
	require.NoError(t, err)

	missing, native, total, err := r.MissingConcepts(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{ep}, missing, "behind no task, the entry is a candidate")
	assert.Empty(t, native)
	assert.Equal(t, 1, total, "counted as any concept an import gave")

	rows := auditRowsOf(t, r, actionConceptDelete)
	gone, held, err := r.DeleteConceptsNotIn(ctx, b.ID, nil, &AuditRow{Actor: "cli:import", Action: actionConceptDelete})
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	assert.Zero(t, held)
	assert.Zero(t, nodeRow(ctx, r, b.Slug+"/"+ep).ID(), "the orphan entry is gone")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelChunk), "its chunks went with it")
	assert.Equal(t, rows+1, auditRowsOf(t, r, actionConceptDelete), "a row of the delete under its path")
}

// A task's delete takes each of its entries whole. The prune deletes a task an import gave, and the
// entries behind its HAS_NOTE edges go with it — their nodes, their chunks, their versions — each with a
// row of the delete under its own path. The prune counts the task alone, and the journal of a task the
// directory keeps stays.
// An entry's nid — the node's own id, the journal's order — is set where its edge is first made and kept
// after: by the relink pass for an entry written before its task, by the changed lane for a concept
// rewritten to name a stored task, and by neither one twice.
func TestAnEntryGetsItsNidWhereItsEdgeIsFirstMade(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	task, _ := seedTask(t, r, b, "tasks/one")
	under := UnderTask{ConceptID: task, Path: "tasks/one"}
	nid := func(path string) int64 {
		t.Helper()
		return nodeRow(ctx, r, b.Slug+"/"+path, "nid").Int64("nid")
	}
	note := LinkInput{Kind: okf.EdgeHasNote, Path: "tasks/one"}

	// The relink pass: an entry written before its task is stored.
	linkPath := "tasks/one/" + entryName
	first, err := r.UpsertConceptIf(ctx, entry(b, linkPath, "before the task"), actorImport, WriteOptions{MustNotExist: true, Links: []LinkInput{note}})
	require.NoError(t, err)
	assert.Zero(t, nid(linkPath), "no edge yet, no nid")
	sources, err := r.RelinkSources(ctx, b.Slug, "tasks/one")
	require.NoError(t, err)
	require.Len(t, sources, 1)
	_, relinked, err := r.RelinkTo(ctx, sources[0], []LinkInput{note})
	require.NoError(t, err)
	require.True(t, relinked)
	assert.Equal(t, first.ID, nid(linkPath), "the pass sets the entry's nid as it makes its edge")
	_, relinked, err = r.RelinkTo(ctx, sources[0], []LinkInput{note})
	require.NoError(t, err)
	require.True(t, relinked)
	assert.Equal(t, first.ID, nid(linkPath), "a later pass keeps it")

	// The changed lane: a concept rewritten to name a stored task.
	late := "tasks/one/02ARZ3NDEKTSV4RRFFQ69G5FAV"
	second, err := r.UpsertConceptIf(ctx, entry(b, late, "no task named"), actorImport, WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	assert.Zero(t, nid(late))
	_, err = r.UpsertConceptIf(ctx, entry(b, late, "names the task"), actorAgent, WriteOptions{ExpectedVersion: 1, UnderTask: &under})
	require.NoError(t, err)
	assert.Equal(t, second.ID, nid(late), "the write that first hangs it under a task sets its nid")
	_, err = r.UpsertConceptIf(ctx, entry(b, late, "names the task still"), actorAgent, WriteOptions{ExpectedVersion: 2, UnderTask: &under})
	require.NoError(t, err)
	assert.Equal(t, second.ID, nid(late), "a later write keeps it: the entry does not move in the journal")
	assert.Equal(t, []int64{first.ID, second.ID}, entriesOf(t, r, task), "both stand in the journal's order")
}

// A task's delete takes the entries behind it as its request finds them, not as its read saw them: an
// entry that a write moved to another task between the read and the delete stays, behind its new task,
// and no row is written for it.
func TestTheTasksDeleteLeavesAnEntryMovedToAnotherTask(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	const path, otherPath = "tasks/a", "tasks/other"
	task := func(at string) int64 {
		c := concept(b.ID, at, "the task")
		c.Type, c.Status = okf.TaskType, okf.TaskOpen
		stored, err := r.UpsertConceptIf(ctx, c, actorAgent, WriteOptions{Imported: true})
		require.NoError(t, err)
		return stored.ID
	}
	a, other := task(path), task(otherPath)
	ep := path + "/" + entryName
	first, err := r.UpsertConceptIf(ctx, entry(b, ep, "step one"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, UnderTask: &UnderTask{ConceptID: a, Path: path}})
	require.NoError(t, err)

	// The read of the prune, then a write that moves the entry to the other task.
	candidates, _, _, err := pruneCandidates(ctx, r, b.ID, []string{otherPath})
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	entries, err := r.entriesBehind(ctx, candidates, b.ID)
	require.NoError(t, err)
	require.Len(t, entries[a], 1, "the read saw the entry behind its task")
	_, err = r.UpsertConceptIf(ctx, entry(b, ep, "step two"), actorAgent, WriteOptions{
		ExpectedVersion: 1, UnderTask: &UnderTask{ConceptID: other, Path: otherPath}})
	require.NoError(t, err)
	require.Equal(t, []int64{first.ID}, entriesOf(t, r, other), "the entry is the other task's now")

	rows := auditRowsOf(t, r, actionConceptDelete)
	gone, held, err := r.pruneOne(ctx, b, candidates[0], entries[a], &AuditRow{Actor: "cli:import", Action: actionConceptDelete}, true)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "the task alone is counted")
	assert.Zero(t, held)
	assert.Zero(t, nodeRow(ctx, r, b.Slug+"/"+path).ID(), "the task is gone")
	assert.NotZero(t, nodeRow(ctx, r, b.Slug+"/"+ep).ID(), "the entry stays: it is another task's")
	assert.Equal(t, []int64{first.ID}, entriesOf(t, r, other))
	assert.Equal(t, rows+1, auditRowsOf(t, r, actionConceptDelete), "a row for the task alone")
}

// An entry the read did not see goes whole with its task: its node, its chunks and its versions — the edge's
// node, without a row.
func TestTheTasksDeleteTakesALateEntryWhole(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	const path = "tasks/a"
	c := concept(b.ID, path, "the task")
	c.Type, c.Status = okf.TaskType, okf.TaskOpen
	stored, err := r.UpsertConceptIf(ctx, c, actorAgent, WriteOptions{Imported: true})
	require.NoError(t, err)

	// The read sees a task with no journal; the entry is written after it.
	candidates, _, _, err := pruneCandidates(ctx, r, b.ID, nil)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	entries, err := r.entriesBehind(ctx, candidates, b.ID)
	require.NoError(t, err)
	assert.Empty(t, entries[stored.ID])
	ep := path + "/" + entryName
	_, err = r.UpsertConceptIf(ctx, entry(b, ep, "late"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, Chunks: chunks("late"),
		UnderTask: &UnderTask{ConceptID: stored.ID, Path: path}})
	require.NoError(t, err)
	require.NotZero(t, countNodes(ctx, t, r, helixdb.LabelChunk))

	rows := auditRowsOf(t, r, actionConceptDelete)
	gone, held, err := r.pruneOne(ctx, b, candidates[0], nil, &AuditRow{Actor: "cli:import", Action: actionConceptDelete}, true)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "the task alone is counted")
	assert.Zero(t, held)
	assert.Zero(t, nodeRow(ctx, r, b.Slug+"/"+ep).ID(), "the late entry went with its task")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelChunk), "its chunks went with it")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelVersion), "and its versions")
	assert.Equal(t, rows+1, auditRowsOf(t, r, actionConceptDelete), "no row for it: the read did not see it")
}

func TestTheTasksDeleteTakesItsEntriesWhole(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	const path, keptPath = "tasks/a", "tasks/kept"
	task := func(at string) int64 {
		c := concept(b.ID, at, "the task")
		c.Type, c.Status = okf.TaskType, okf.TaskOpen
		stored, err := r.UpsertConceptIf(ctx, c, actorAgent, WriteOptions{Imported: true})
		require.NoError(t, err)
		return stored.ID
	}
	a, kept := task(path), task(keptPath)
	ep := path + "/" + entryName
	_, err := r.UpsertConceptIf(ctx, entry(b, ep, "step one"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, Chunks: chunks("step one"),
		UnderTask: &UnderTask{ConceptID: a, Path: path}})
	require.NoError(t, err)
	keptEntry := keptPath + "/" + entryName
	_, err = r.UpsertConceptIf(ctx, entry(b, keptEntry, "kept"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true,
		UnderTask: &UnderTask{ConceptID: kept, Path: keptPath}})
	require.NoError(t, err)
	versions := countNodes(ctx, t, r, helixdb.LabelVersion)
	rows := auditRowsOf(t, r, actionConceptDelete)

	gone, held, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{keptPath}, &AuditRow{Actor: "cli:import", Action: actionConceptDelete})
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "the task alone is counted")
	assert.Zero(t, held)
	assert.Zero(t, nodeRow(ctx, r, b.Slug+"/"+path).ID(), "the task is gone")
	assert.Zero(t, nodeRow(ctx, r, b.Slug+"/"+ep).ID(), "its entry went with it")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelChunk), "the entry's chunks went with it")
	assert.Equal(t, versions-2, countNodes(ctx, t, r, helixdb.LabelVersion), "the task's version and the entry's went with them")
	assert.Equal(t, rows+2, auditRowsOf(t, r, actionConceptDelete), "a row for the task and one for its entry")
	audit, err := r.RecentAudit(ctx, 500)
	require.NoError(t, err)
	named := 0
	for _, row := range audit {
		if row.Action == actionConceptDelete && row.Path == ep {
			named++
		}
	}
	assert.Equal(t, 1, named, "the entry's row names the entry's path")

	assert.Len(t, entriesOf(t, r, kept), 1, "the journal of a task the directory keeps stays")
	assert.NotZero(t, nodeRow(ctx, r, b.Slug+"/"+keptEntry).ID())
}

// The tasks a concept stands behind are read from the HAS_NOTE edges that reach it: the task it was
// written under, then the one a later write moved it to — the first gone from the answer — and the one
// the relink pass hung it under when it was written before its task. Each with its id and its path. A
// task, an ordinary concept and an unknown id stand behind none; no ids, no request. Several concepts
// are asked in one read.
func TestTasksBehind(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "journal")
	const path, otherPath = "tasks/a", "tasks/other"
	a, _ := seedTask(t, r, b, path)
	other, _ := seedTask(t, r, b, otherPath)
	behind := func(ids ...int64) map[int64][]UnderTask {
		got, err := r.TasksBehind(t.Context(), ids)
		require.NoError(t, err)
		return got
	}
	ep := path + "/" + entryName
	first, err := r.UpsertConceptIf(t.Context(), entry(b, ep, "step one"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, UnderTask: &UnderTask{ConceptID: a, Path: path}})
	require.NoError(t, err)

	assert.Equal(t, map[int64][]UnderTask{first.ID: {{ConceptID: a, Path: path}}}, behind(first.ID), "the task it was written under")

	// A later write moves the entry to the other task: its edge goes with it.
	_, err = r.UpsertConceptIf(t.Context(), entry(b, ep, "step two"), actorAgent, WriteOptions{
		ExpectedVersion: 1, UnderTask: &UnderTask{ConceptID: other, Path: otherPath}})
	require.NoError(t, err)
	moved := UnderTask{ConceptID: other, Path: otherPath}
	assert.Equal(t, map[int64][]UnderTask{first.ID: {moved}}, behind(first.ID), "the task it stood behind is gone from the answer")

	// An entry written before its task stands behind none until the relink pass makes its edge.
	note := LinkInput{Kind: okf.EdgeHasNote, Path: otherPath}
	late := otherPath + "/" + entryName
	lateEntry, err := r.UpsertConceptIf(t.Context(), entry(b, late, "before the task"), actorImport, WriteOptions{
		Imported: true, MustNotExist: true, Links: []LinkInput{note}})
	require.NoError(t, err)
	assert.Empty(t, behind(lateEntry.ID), "no edge yet")
	sources, err := r.RelinkSources(t.Context(), b.Slug, otherPath)
	require.NoError(t, err)
	require.Len(t, sources, 1)
	_, relinked, err := r.RelinkTo(t.Context(), sources[0], []LinkInput{note})
	require.NoError(t, err)
	require.True(t, relinked)
	assert.Equal(t, map[int64][]UnderTask{first.ID: {moved}, lateEntry.ID: {moved}}, behind(first.ID, lateEntry.ID),
		"several concepts in one read: the pass hung the late entry under the task")

	// A task — with a journal behind it — an ordinary concept and an unknown id stand behind none.
	_, err = r.AddTaskNote(t.Context(), a, tokenID(1), "a note", AuditRow{TokenID: tokenID(1), Actor: actorAgent, Action: ActionTaskNote}, b, path)
	require.NoError(t, err)
	plain, err := r.UpsertConceptIf(t.Context(), concept(b.ID, "notes/plain", "no task"), actorAgent, WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	assert.Empty(t, behind(a, other, plain.ID, 999_999, 0))
	assert.Empty(t, behind(), "no ids, no request")
}

// A write hangs under the lease of every task the stored concept stands behind (BehindTasks), as under the
// one its file names. A task with no lease takes any token, and the edge of the task the entry stood behind
// goes with the write that leaves it. Another token's lease on that task refuses a file that names no task
// — no version, no row, its edge stands — and a file that names another: both name the holder. A write that
// changes nothing is never refused by a lease. The new holder's write lands and drops the edge, making the
// edge of the task the file names alone. A task of BehindTasks that stands there no longer is not found.
func TestUpsertConceptUnderTheTasksBehind(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "journal")
	me, other := tokenID(1), tokenID(2)
	task, _ := seedTask(t, r, b, "tasks/mine")
	const path = "tasks/mine"
	under := UnderTask{ConceptID: task, Path: path}
	behind := []UnderTask{under}
	ep := path + "/" + entryName
	first, err := writeEntry(t, r, b, ep, me, under, &WriteOptions{})
	require.NoError(t, err)
	row := func(token string) *AuditRow {
		return &AuditRow{TokenID: token, Actor: actorAgent, Action: ActionTaskEntry}
	}
	noTask := func(token, body string, version int) (UpsertConceptResult, error) {
		return r.UpsertConceptIf(ctx, entry(b, ep, body), actorAgent,
			WriteOptions{ExpectedVersion: version, BehindTasks: behind, Audit: row(token)})
	}
	stands := func() []UnderTask {
		got, err := r.TasksBehind(ctx, []int64{first.ID})
		require.NoError(t, err)
		return got[first.ID]
	}

	// A task with no lease takes any token; the edge of the task it stood behind goes with the write.
	res, err := noTask(other, "names no task", 1)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Version)
	assert.Empty(t, stands(), "no edge is made")
	assert.Empty(t, entriesOf(t, r, task))

	// Under its task again, and the task claimed by another token.
	again := entry(b, ep, "names the task again")
	res, err = r.UpsertConceptIf(ctx, again, actorAgent, WriteOptions{ExpectedVersion: 2, UnderTask: &under, Audit: row(me)})
	require.NoError(t, err)
	require.Equal(t, 3, res.Version)
	lease(t, r, task, other, 60_000)
	rows := auditRowsOf(t, r, ActionTaskEntry)

	// Another token's lease on the task the entry stands behind refuses a file that names no task.
	_, err = noTask(me, "names no task", 3)
	require.ErrorIs(t, err, ErrLeaseHeld)
	var held *LeaseHeldError
	require.ErrorAs(t, err, &held)
	assert.Equal(t, claimantHolder, held.Holder)
	assert.Equal(t, path, held.Path, "the task that refused: the one the entry stands behind")
	assert.Equal(t, rows, auditRowsOf(t, r, ActionTaskEntry), "a refused write writes no row")
	assert.Equal(t, 3, nodeRow(ctx, r, b.Slug+"/"+ep, propVersion).Int(propVersion), "no version is written")
	assert.Equal(t, behind, stands(), "its edge stands")

	// The stored content again: a no-op under another token's lease, with the row of an unchanged write.
	res, err = r.UpsertConceptIf(ctx, again, actorAgent, WriteOptions{ExpectedVersion: 3, BehindTasks: behind, Audit: row(me)})
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: first.ID, Changed: false, Version: 3}, res, "an unchanged write is never refused by a lease")
	assert.Equal(t, rows+1, auditRowsOf(t, r, ActionTaskEntry), "the row of an unchanged write")

	// A file that names another task asks the lease of the task the entry stands behind all the same.
	moved, _ := seedTask(t, r, b, "tasks/moved")
	toMoved := UnderTask{ConceptID: moved, Path: "tasks/moved"}
	_, err = r.UpsertConceptIf(ctx, entry(b, ep, "names another task"), actorAgent,
		WriteOptions{ExpectedVersion: 3, UnderTask: &toMoved, BehindTasks: behind, Audit: row(me)})
	require.ErrorIs(t, err, ErrLeaseHeld)
	require.ErrorAs(t, err, &held)
	assert.Equal(t, claimantHolder, held.Holder)
	assert.Equal(t, path, held.Path, "the task that refused is the one the entry stands behind, not the one the file names")
	// The new holder's write lands: the edge of the task the file names alone.
	res, err = r.UpsertConceptIf(ctx, entry(b, ep, "names another task"), actorAgent,
		WriteOptions{ExpectedVersion: 3, UnderTask: &toMoved, BehindTasks: behind, Audit: row(other)})
	require.NoError(t, err)
	assert.Equal(t, 4, res.Version)
	assert.Equal(t, []int64{first.ID}, entriesOf(t, r, moved))
	assert.Empty(t, entriesOf(t, r, task), "the edge of the task it stood behind is dropped")
	assert.Equal(t, []UnderTask{toMoved}, stands())

	// A task of BehindTasks that stands there no longer.
	rows = auditRowsOf(t, r, ActionTaskEntry)
	_, err = r.UpsertConceptIf(ctx, entry(b, ep, "names no task still"), actorAgent, WriteOptions{
		ExpectedVersion: 4, BehindTasks: []UnderTask{{ConceptID: 999_999, Path: "tasks/gone"}}, Audit: row(other)})
	require.ErrorIs(t, err, ErrNotFound)
	assert.Equal(t, rows, auditRowsOf(t, r, ActionTaskEntry), "a refused write writes no row")
	assert.Equal(t, []UnderTask{toMoved}, stands())
}
