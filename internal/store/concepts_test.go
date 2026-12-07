package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// concept is a stored concept as the service builds one: any text that
// changes when the content does stands in for the service's hash.
func concept(bundleID, path, body string) *Concept {
	return &Concept{BundleID: bundleID, Path: path, Type: typePlaybook, Title: path, Tags: []string{tagOps},
		Status: okf.StatusStable, TrustTier: "unverified", Frontmatter: []byte(`{"type":"Playbook"}`), Body: body,
		Content: "---\ntype: Playbook\n---\n" + body, ContentHash: standInHash(body)}
}

func standInHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func chunks(texts ...string) []ChunkInput {
	out := make([]ChunkInput, len(texts))
	for i, text := range texts {
		out[i] = ChunkInput{Ord: i, Heading: "H", Text: text}
	}
	return out
}

// nodeRow is the concept under the key, with the asked properties; a zero
// row when it is not there.
func nodeRow(ctx context.Context, r *Repo, key string, props ...string) *Row {
	rows, err := r.Lookup(ctx, helixdb.LabelConcept, conceptKeyProp, key, props...)
	if err != nil || len(rows) != 1 {
		return &Row{}
	}
	return &rows[0]
}

// nodeVersion is the version stored under the key, 0 when nothing is.
func nodeVersion(ctx context.Context, r *Repo, key string) int64 {
	return nodeRow(ctx, r, key, extraVersion).Int64(extraVersion)
}

// expire moves a lease into the past, the way the janitor finds it.
func expire(t *testing.T, r *Repo, task int64) {
	t.Helper()
	w := newWrite("expire_lease")
	w.Bind("c", ByID(w.I64s("ids", []int64{task})))
	w.Set("s", "c", "c", helix.Props{helix.Prop(leaseUntil, helix.ExprVal(int64(1)))})
	mustSend(t, r, w)
}

func TestConceptWriteTakesOneOfItsLanes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	audit := AuditRow{Actor: actorAgent, Action: actionConceptPut, Extra: map[string]any{"op": "replace"}}

	// The create lane: version 1, its version node, its chunks pending.
	res, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", typeOne), actorImport, WriteOptions{Chunks: chunks("first", "second"), Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 1, Created: true}, res)
	assert.Positive(t, res.ID)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept))
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelChunk), "two chunks, pending, behind edges")
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeHasChunk))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelVersion), "a version node per change — the one written")
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeHasConcept))
	pending, err := r.Lookup(ctx, helixdb.LabelChunk, chunkPendingProp, true, "$id")
	require.NoError(t, err)
	assert.Len(t, pending, 2, "a new chunk has no embedding and is pending")

	// Unchanged: a no-op that answers the stored version; no node, no version.
	same, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", typeOne), actorAgent, WriteOptions{Chunks: chunks("first", "second"), Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: false, Version: 1}, same)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelVersion), "nothing was written")

	// Changed: version 2, the old chunks gone, a version node that holds what
	// was written, by its actor.
	two := concept(b.ID, "a", textTwo)
	two.Status, two.SupersededBy = okf.StatusDeprecated, "/services/joy.md"
	changed, err := r.UpsertConceptIf(ctx, two, actorAgent, WriteOptions{Chunks: chunks("first", "third"), Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 2}, changed)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelChunk), "replaced, not added to")
	rd, err := r.readConcept(ctx, "kb/a")
	require.NoError(t, err)
	require.Len(t, rd.chunks, 2)
	assert.Equal(t, "third", rd.chunks[1].text)
	// The versions are read from the concept — the store's own read. A page
	// over the label reads every Version node, which the engine's diagnostics
	// name; the suite leaves none behind.
	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	actors := map[int]string{}
	for i := range versions {
		actors[versions[i].Version] = versions[i].Actor
	}
	assert.Equal(t, map[int]string{1: actorImport, 2: actorAgent}, actors, "each version node is the write that made it")
	assert.Empty(t, engineNames(ctx, t, r.client, "every Version node"), "no page of the suite reads every Version node")

	got, err := r.GetConcept(ctx, b.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, "a", got.Path, "the path comes back with the concept — the service writes by it")
	assert.Equal(t, 2, got.Version)
	assert.Equal(t, okf.StatusDeprecated, got.Status)
	assert.Equal(t, "/services/joy.md", got.SupersededBy)
	assert.Equal(t, []string{tagOps}, got.Tags)
	assert.Equal(t, actorImport, got.CreatedBy, "the creator stays")
	assert.Equal(t, b.ID, got.BundleID)
	assert.Equal(t, two.Content, got.Content)
	assert.Contains(t, got.Body, textTwo)
	assert.False(t, got.CreatedAt.IsZero())
	_, err = r.GetConcept(ctx, b.ID, pathNowhere)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = r.GetConcept(ctx, "00000000-0000-0000-0000-000000000000", "a")
	require.ErrorIs(t, err, ErrNotFound, "no bundle, no concept")

	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 3, "one row per write, the no-op's among them")
	assert.Equal(t, "a", rows[0].Path)
	assert.Equal(t, true, auditDetail(t, &rows[0])[extraChanged])
	assert.Equal(t, false, auditDetail(t, &rows[1])[extraChanged], "the row of a no-op says so")
	assert.EqualValues(t, 2, auditDetail(t, &rows[0])[extraVersion])
	assert.Equal(t, true, auditDetail(t, &rows[2])["created"])
	assert.Equal(t, "replace", auditDetail(t, &rows[0])["op"], "what the caller adds")
}

func TestConceptWriteAnswersItsConflicts(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	one := concept(b.ID, "a", typeOne)
	_, err := r.UpsertConcept(ctx, one, "test")
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", textTwo), actorAgent, WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)

	_, err = r.UpsertConceptIfVersion(ctx, concept(b.ID, "a", textThree), actorAgent, 1)
	require.ErrorIs(t, err, ErrVersionConflict)
	var conflict *VersionConflictError
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, VersionConflictError{Path: "a", Stored: 2, Expected: 1}, *conflict)
	require.EqualError(t, err, "capsa: version conflict: a is at version 2, not 1")

	// Unchanged content below the expected version is a conflict too.
	_, err = r.UpsertConceptIfVersion(ctx, concept(b.ID, "a", textTwo), actorAgent, 3)
	require.ErrorIs(t, err, ErrVersionConflict)
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, VersionConflictError{Path: "a", Stored: 2, Expected: 3}, *conflict)

	// A retried write — the same content, at a version past the one its
	// caller read — is a no-op with the stored version, and its row says so.
	retried, err := r.UpsertConceptIfVersion(ctx, concept(b.ID, "a", textTwo), actorAgent, 1)
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: retried.ID, Changed: false, Version: 2}, retried)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelVersion), "the retry wrote no version")

	// A concept that does not exist, with an expected version: a conflict
	// that is also not found; nothing was created.
	_, err = r.UpsertConceptIfVersion(ctx, concept(b.ID, modelNew, "n"), actorAgent, 3)
	require.ErrorIs(t, err, ErrVersionConflict)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, VersionConflictError{Path: modelNew, Expected: 3}, *conflict)

	// Creation only, on a concept that is there: refused whatever the content.
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, modelNew, "n"), actorAgent, WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, modelNew, "n"), actorAgent, WriteOptions{MustNotExist: true})
	require.ErrorIs(t, err, ErrVersionConflict)
	require.NotErrorIs(t, err, ErrNotFound)
	require.EqualError(t, err, "capsa: version conflict: new exists, at version 1; it was to be created new")

	// No bundle, no write.
	_, err = r.UpsertConceptIf(ctx, concept("00000000-0000-0000-0000-000000000000", "x", "x"), actorAgent, WriteOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestConceptWriteUnderALease(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	task, key := seedTask(t, r, b, pathTasksA)
	lease(t, r, task, tokenHolder, 60_000)

	next := concept(b.ID, pathTasksA, okf.TaskDone)
	next.Type = okf.TaskType
	for name, o := range map[string]WriteOptions{
		"another token": {ExceptLeaseOf: tokenOther},
		actorJanitor:    {AnyLeaseRefuses: true},
	} {
		_, err := r.UpsertConceptIf(ctx, next, "w", o)
		require.ErrorIs(t, err, ErrLeaseHeld, name)
	}
	assert.Equal(t, int64(1), nodeVersion(ctx, r, key), "nothing was written")

	// The holder's own lease is not in its way.
	got, err := r.UpsertConceptIf(ctx, next, "w", WriteOptions{ExceptLeaseOf: tokenHolder})
	require.NoError(t, err)
	assert.Equal(t, 2, got.Version)

	// Once the lease ran out: a token's rule still counts the row, the
	// rule without a token does not.
	lease(t, r, task, tokenHolder, 60_000)
	expire(t, r, task)
	reopened := concept(b.ID, pathTasksA, "open again")
	reopened.Type = okf.TaskType
	_, err = r.UpsertConceptIf(ctx, reopened, "w", WriteOptions{ExceptLeaseOf: tokenOther})
	require.ErrorIs(t, err, ErrLeaseHeld, "another token waits for the janitor")
	got, err = r.UpsertConceptIf(ctx, reopened, "w", WriteOptions{AnyLeaseRefuses: true})
	require.NoError(t, err, "a lease that ran out does not refuse a writer that cannot claim")
	assert.Equal(t, 3, got.Version)
}

// The write creates the bundle it is written into, and a refused write leaves
// none behind.
func TestTheWriteCreatesItsBundle(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	draft := DraftBundle("fresh", "Fresh", "", "0.3", nil)
	res, err := r.UpsertConceptIn(ctx, concept(draft.ID, "a", typeOne), draft, actorAgent,
		WriteOptions{Audit: &AuditRow{Actor: actorAgent, Action: actionConceptPut}})
	require.NoError(t, err)
	assert.True(t, res.Created)
	stored, err := r.GetBundle(ctx, "fresh")
	require.NoError(t, err)
	assert.Equal(t, draft.ID, stored.ID, "the draft's uuid")
	assert.Equal(t, "Fresh", stored.Title)
	got, err := r.GetConcept(ctx, draft.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, draft.ID, got.BundleID)
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)

	// A refused write — a version expected of a concept that is not there —
	// writes nothing, not even the bundle.
	other := DraftBundle("never", "", "", "0.3", nil)
	_, err = r.UpsertConceptIn(ctx, concept(other.ID, "a", typeOne), other, actorAgent, WriteOptions{ExpectedVersion: 3})
	require.ErrorIs(t, err, ErrVersionConflict)
	_, err = r.GetBundle(ctx, "never")
	assert.ErrorIs(t, err, ErrNotFound, "no empty bundle is left behind by a refused write")
}

func TestTheWriteLinksAndTags(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	target := concept(b.ID, "b", "target")
	target.Tags = nil // an untagged neighbour: every HAS_TAG edge below is a's
	_, err := r.UpsertConcept(ctx, target, "test")
	require.NoError(t, err)

	a := concept(b.ID, "a", typeOne)
	a.Tags = []string{tagOps, "run"}
	res, err := r.UpsertConceptIf(ctx, a, actorAgent, WriteOptions{Links: []LinkInput{
		{Kind: kindLink, Path: "b"}, {Kind: kindSource, Path: "b"}, {Kind: kindLink, Path: "b"}, {Kind: kindLink, Path: pathNowhere},
	}})
	require.NoError(t, err)
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeLinks), "two kinds to the stored target; a missing one is no edge; a duplicate collapses")
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeHasTag))
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelTag))
	row := nodeRow(ctx, r, "kb/a", "link_paths")
	assert.Equal(t, []string{"b", pathNowhere}, row.Strs("link_paths"), "every path its links name, the broken one too")

	// Rewritten with other links and tags: the old edges alone go.
	a2 := concept(b.ID, "a", textTwo)
	a2.Tags = []string{tagOps}
	_, err = r.UpsertConceptIf(ctx, a2, actorAgent, WriteOptions{Links: []LinkInput{{Kind: kindLink, Path: "b"}}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeLinks))
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeHasTag), "a tag node stays; the edge goes")
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelTag))
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelConcept), "the neighbours stay")
	_ = res
}

// Races: four creates of one key make one concept, at version 1, with one
// version node — the others are no-ops or re-sends that find it; and of
// four writers at one expected version, one lands and the rest conflict.
func TestConcurrentWritesOfOneKey(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")

	results, errs := make([]UpsertConceptResult, 4), make([]error, 4)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			results[i], errs[i] = r.UpsertConcept(ctx, concept(b.ID, "a", typeOne), "creator")
		})
	}
	wg.Wait()
	created := 0
	for i := range 4 {
		require.NoError(t, errs[i])
		if results[i].Created {
			created++
		} else {
			assert.False(t, results[i].Changed, "nothing is written twice: %+v", results[i])
		}
		assert.Equal(t, 1, results[i].Version)
		assert.Equal(t, results[0].ID, results[i].ID)
	}
	assert.Equal(t, 1, created)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelVersion))
	assert.Equal(t, int64(1), nodeVersion(ctx, r, "kb/a"))

	errs = make([]error, 4)
	for i := range 4 {
		wg.Go(func() {
			_, errs[i] = r.UpsertConceptIf(ctx, concept(b.ID, "a", fmt.Sprintf("body %d", i)), actorEditor, WriteOptions{ExpectedVersion: 1})
		})
	}
	wg.Wait()
	landed := 0
	for i := range 4 {
		if errs[i] == nil {
			landed++
			continue
		}
		require.ErrorIs(t, errs[i], ErrVersionConflict, "writer %d: %v", i, errs[i])
	}
	assert.Equal(t, 1, landed)
	assert.Equal(t, int64(2), nodeVersion(ctx, r, "kb/a"), "exactly one write moved it to version 2")
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelVersion))
}

// seedEpisode stores a bare Episode node — what a CITES edge starts from —
// and answers the seq it was planted with: the lane binds by the bundle and
// the seq, never by the engine's node id, and this fixture keeps the two
// apart on purpose.
func seedEpisode(t *testing.T, r *Repo, b *Bundle, seq int64) int64 {
	t.Helper()
	w := newWrite("seed_episode")
	w.Bind("e", helix.G().AddN(helixdb.LabelEpisode, helix.Props{
		helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop(auditSeqProp, helix.ExprVal(seq))}))
	mustSend(t, r, w)
	return seq
}

// A skill's files travel with the write: the same set writes nothing, a
// different set is the files alone (no version), its row before the skill's
// own; the citations are replaced with the write; an Extra that does not
// marshal refuses the write before anything is sent.
func TestTheFilesLaneAndTheCitations(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	skill := concept(b.ID, pathSkillsX, "the skill")
	skill.Type = "Skill"
	files := func(paths ...string) *SkillFileSet {
		set := &SkillFileSet{}
		for _, path := range paths {
			set.Files = append(set.Files, SkillFileInput{Path: path, MediaType: mimeTextPlain, Content: path + " content"})
		}
		return set
	}
	audit := AuditRow{Actor: actorAgent, Action: actionSkillPut}
	res, err := r.UpsertConceptIf(ctx, skill, actorAgent, WriteOptions{Files: files("SKILL.md", "run.sh"), Audit: &audit})
	require.NoError(t, err)
	assert.True(t, res.Created)
	assert.Equal(t, &SkillsAudit{Written: 2}, res.Files)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelSkillFile))

	// The same set again: no file is written; the skill's row says no change.
	res, err = r.UpsertConceptIf(ctx, skill, actorAgent, WriteOptions{Files: files("SKILL.md", "run.sh"), Audit: &audit})
	require.NoError(t, err)
	assert.Equal(t, &SkillsAudit{Written: 0}, res.Files)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelSkillFile))
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 3, "the files' row, then the skill's; then the no-op's")
	assert.Equal(t, actionSkillPut, rows[0].Action)
	assert.Equal(t, false, auditDetail(t, &rows[0])[extraChanged])

	// Another set: the files alone — no version — and the row of the files
	// is written before the skill's own.
	res, err = r.UpsertConceptIf(ctx, skill, actorAgent, WriteOptions{Files: files("SKILL.md", "notes.md", "extra.md"), Audit: &audit})
	require.NoError(t, err)
	assert.False(t, res.Changed)
	assert.Equal(t, 1, res.Version, "no version for the files alone")
	assert.Equal(t, &SkillsAudit{Written: 3, Removed: []string{"run.sh"}}, res.Files)
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelSkillFile))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelVersion))
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 5)
	actions := make([]string, len(rows))
	for i := range rows {
		actions[i] = rows[i].Action
	}
	assert.Equal(t, []string{actionSkillPut, actionSkillReplaceFiles, actionSkillPut, actionSkillPut, actionSkillReplaceFiles}, actions,
		"newest first: the skill's row after the files', each time")
	assert.Equal(t, true, auditDetail(t, &rows[1])[extraChanged], "the files changed")
	assert.Equal(t, false, auditDetail(t, &rows[0])[extraChanged], "the skill's text did not")

	// The citations: the episodes a write cites, replaced by the next write.
	// The seqs are chosen apart from the engine's node ids on purpose: the
	// lane binds by bundle and seq, so a seq that only resembles an id must
	// still find its episode.
	one, two := seedEpisode(t, r, b, 101), seedEpisode(t, r, b, 202)
	cited := func(ids ...int64) map[int64][]string {
		t.Helper()
		got, err := r.CitedBy(ctx, b.ID, ids)
		require.NoError(t, err)
		return got
	}
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "c", "cites one"), actorAgent, WriteOptions{DerivedFrom: []int64{one, 9999}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeCites), "an episode that is not there is no edge, and no dangling one")
	assert.Equal(t, map[int64][]string{one: {"c"}}, cited(one, two, 9999))
	// A write that says nothing about episodes (nil) leaves the edges.
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "c", "cites one, changed"), actorAgent, WriteOptions{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeCites), "nil leaves the citations")
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "c", "cites two"), actorAgent, WriteOptions{DerivedFrom: []int64{two}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeCites), "replaced, not added to")
	assert.Equal(t, map[int64][]string{two: {"c"}}, cited(one, two))
	// An empty set is the file dropping the key: the edges go with it.
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "c", "cites none"), actorAgent, WriteOptions{DerivedFrom: []int64{}})
	require.NoError(t, err)
	assert.Equal(t, int64(0), countEdges(ctx, t, r, helixdb.EdgeCites), "an empty set empties the citations")

	// An Extra that does not marshal: refused before anything is sent.
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "z", "z"), actorAgent,
		WriteOptions{Audit: &AuditRow{Actor: actorAgent, Action: actionConceptPut, Extra: map[string]any{extraBad: make(chan int)}}})
	require.ErrorContains(t, err, "the audit detail")
	assert.Equal(t, int64(0), nodeVersion(ctx, r, "kb/z"), "nothing was written")
}
