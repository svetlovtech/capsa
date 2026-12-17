package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// fiveBodies are five contents a concept is written with, one write each.
var fiveBodies = []string{textOne, textTwo, textThree, textOne + "\nand more", textTwo + "\nand more"}

// fiveVersions writes a concept five times, each write another content, and answers its id and the five contents
// as written.
func fiveVersions(t *testing.T, r store.Store, b *store.Bundle, path string) (id int64, contents []string) {
	t.Helper()
	contents = make([]string, 0, len(fiveBodies))
	for _, body := range fiveBodies {
		c := coreConcept(b.ID, path, body)
		res, err := r.UpsertConceptIn(t.Context(), c, b, actorEditor, store.WriteOptions{})
		require.NoError(t, err)
		id, contents = res.ID, append(contents, c.Content)
	}
	return id, contents
}

// versionsOf answers the numbers of a concept's versions, the newest first, and each content as written beside
// its number.
func versionsOf(t *testing.T, r store.Store, id int64) (numbers []int, contents map[int]string) {
	t.Helper()
	page, err := r.ListVersionsPage(t.Context(), id, 0, 0)
	require.NoError(t, err)
	contents = map[int]string{}
	for _, v := range page {
		numbers = append(numbers, v.Version)
		got, err := r.GetVersion(t.Context(), id, v.Version)
		require.NoError(t, err)
		contents[v.Version] = got.Content
	}
	return numbers, contents
}

// VersionsPrune is the suite of the versions' retention through the store: keep under 1 deletes nothing; N keeps
// the newest N of a concept, the current one among them; the pass is bounded and the next goes on; a mark's
// versions and the newest an import wrote stay; a deleted concept's versions are none of its own.
func VersionsPrune(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("N keeps the newest versions of a concept, and keep under 1 keeps every one", func(t *testing.T) {
		thePassKeepsTheNewestVersionsAndUnderOneKeepsAll(t, newStore)
	})
	t.Run("the pass is bounded, and the next pass goes on until it ends", func(t *testing.T) {
		thePassIsBoundedAndTheNextGoesOn(t, newStore)
	})
	t.Run("the versions a review mark names stay", func(t *testing.T) { theVersionsAReviewMarkNamesStay(t, newStore) })
	t.Run("the newest version an import wrote stays, and the import's base is the same", func(t *testing.T) {
		theNewestAnImportWroteStays(t, newStore)
	})
	t.Run("a trashed concept's versions are the pass's as any concept's", func(t *testing.T) { aTrashedConceptsVersionsAreThePasssAsAnyConcepts(t, newStore) })
	t.Run("the review's version below the one that stands is empty once the pass took it", func(t *testing.T) {
		theReviewsVersionBelowIsEmptyOnceThePassTookIt(t, newStore)
	})
}

// A concept written five times keeps five versions while no pass runs — and while keep is under 1, which deletes
// nothing. With N = 3 the pass leaves the newest three, the current one among them; a version that went answers
// ErrNotFound, as one the concept never had. A concept with no version under the line is untouched.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func thePassKeepsTheNewestVersionsAndUnderOneKeepsAll(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	id, contents := fiveVersions(t, r, b, "a")

	for _, keep := range []int{0, -1} {
		n, err := r.PruneVersions(ctx, keep, store.VersionPrunePage)
		require.NoError(t, err)
		assert.Zero(t, n, "keep %d deletes nothing", keep)
	}
	numbers, _ := versionsOf(t, r, id)
	assert.Equal(t, []int{5, 4, 3, 2, 1}, numbers, "five writes, five versions")

	n, err := r.PruneVersions(ctx, 3, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the two under 5 − 3 + 1")
	numbers, got := versionsOf(t, r, id)
	assert.Equal(t, []int{5, 4, 3}, numbers, "the newest three, the current one among them")
	for version, content := range got {
		assert.Equal(t, contents[version-1], content, "version %d is what its write wrote", version)
	}
	for _, gone := range []int{1, 2} {
		_, err = r.GetVersion(ctx, id, gone)
		assert.ErrorIs(t, err, store.ErrNotFound, "version %d answers as one the concept never had", gone)
	}

	// No version under the line stands: a second pass deletes nothing, and so does a larger N.
	for _, keep := range []int{3, 5, 9} {
		n, err = r.PruneVersions(ctx, keep, store.VersionPrunePage)
		require.NoError(t, err)
		assert.Zero(t, n, "keep %d: nothing stands to go", keep)
	}
	numbers, _ = versionsOf(t, r, id)
	assert.Equal(t, []int{5, 4, 3}, numbers)
}

// A pass deletes at most its limit; the next pass goes on from where the one before stopped, and it ends: three
// versions stand of each concept at the end. A limit under 1 deletes nothing.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func thePassIsBoundedAndTheNextGoesOn(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	a, _ := fiveVersions(t, r, b, "a")
	c, _ := fiveVersions(t, r, b, "c")

	n, err := r.PruneVersions(ctx, 3, 0)
	require.NoError(t, err)
	assert.Zero(t, n, "a limit under 1 deletes nothing")

	for i, want := range []int{2, 2, 0} {
		n, err = r.PruneVersions(ctx, 3, 2)
		require.NoError(t, err)
		assert.Equal(t, want, n, "pass %d: a page of two while four versions stand to go, then none", i+1)
	}
	for _, id := range []int64{a, c} {
		numbers, _ := versionsOf(t, r, id)
		assert.Equal(t, []int{5, 4, 3}, numbers, "the newest three stand")
	}
}

// The pass deletes no version a review mark names: neither the note's version the mark was left on, nor a version
// its sources name — wherever they stand under the line. The versions under them go, and nothing else is written:
// the audit log stands as it was. The mark gone, the next pass takes them.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theVersionsAReviewMarkNamesStay(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	write := func(path, body string) store.UpsertConceptResult {
		res, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, path, body), b, actorEditor, store.WriteOptions{})
		require.NoError(t, err)
		return res
	}
	for _, body := range fiveBodies[:3] {
		write("src/a", body)
	}
	note, _ := writeNote(t, r, b, "notes/summary", theLink("src/a"))

	// The source written since: the note is a candidate, and it is marked for the source's fourth version.
	source := write("src/a", fiveBodies[3])
	page, _, err := r.ReviewSourceChanged(ctx, b.ID, "", 10)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, 4, page[0].Sources[0].Version, "the source's version the mark is left against")
	err = r.SetReviewMark(ctx, &store.ReviewMark{BundleID: b.ID, Path: "notes/summary", Version: note.Version, Mark: store.ReviewMarkConfirmed,
		Digest: store.ReviewDigest(page[0].Sources), MarkedBy: "admin:ada", MarkedAt: time.Date(2026, 12, 16, 6, 30, 0, 0, time.UTC)},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewSeen})
	require.NoError(t, err)

	// Both are written since: the mark names the note's first version and the source's fourth.
	writeNote(t, r, b, "notes/summary", theLink("src/a"))
	writeNote(t, r, b, "notes/summary", theLink("src/a"))
	write("src/a", fiveBodies[4])
	audit := len(reviewAuditRows(t, r))

	n, err := r.PruneVersions(ctx, 2, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "the source's first three: its fourth is named by the mark, and the note's first is the mark's own")
	numbers, _ := versionsOf(t, r, source.ID)
	assert.Equal(t, []int{5, 4}, numbers, "the current, the one before, and the one the mark names")
	noteNumbers, _ := versionsOf(t, r, note.ID)
	assert.Equal(t, []int{3, 2, 1}, noteNumbers, "the version the mark was left on stays under the line")
	assert.Len(t, reviewAuditRows(t, r), audit, "no audit row: a deleted version was not a change")

	// The mark gone, the next pass takes them: keeping one, every version under the current goes — the source's
	// fourth among them, and the note's first, which the mark held.
	require.NoError(t, r.ClearReviewMark(ctx, b.ID, "notes/summary", store.AuditRow{Actor: "admin:ada", Action: store.ActionReviewUnseen}))
	n, err = r.PruneVersions(ctx, 1, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "the source's fourth and the note's first and second")
	numbers, _ = versionsOf(t, r, source.ID)
	assert.Equal(t, []int{5}, numbers)
	noteNumbers, _ = versionsOf(t, r, note.ID)
	assert.Equal(t, []int{3}, noteNumbers)
}

// A version the newest an import wrote of its concept stays under the line: the next import decides by its
// content. The import's base answers the same hash after the pass as before, and its count is the versions that
// stand.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theNewestAnImportWroteStays(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	first := coreConcept(b.ID, "a", fiveBodies[0])
	res, err := r.UpsertConceptIn(ctx, first, b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	for _, body := range fiveBodies[1:] {
		_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", body), b, actorEditor, store.WriteOptions{})
		require.NoError(t, err)
	}
	base, err := r.ImportBases(ctx, []int64{res.ID})
	require.NoError(t, err)
	assert.Equal(t, map[int64]store.ImportBase{res.ID: {Versions: 5, ImportHash: first.ContentHash}}, base, "before the pass")

	n, err := r.PruneVersions(ctx, 2, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the second and the third: the first is the import's own")
	numbers, _ := versionsOf(t, r, res.ID)
	assert.Equal(t, []int{5, 4, 1}, numbers, "the newest two and the one the import wrote")
	base, err = r.ImportBases(ctx, []int64{res.ID})
	require.NoError(t, err)
	assert.Equal(t, map[int64]store.ImportBase{res.ID: {Versions: 3, ImportHash: first.ContentHash}}, base,
		"the import's hash stands: the next import decides by it as it did")
}

// A concept in the trash shows no version, and the pass treats its versions as any concept's: nothing below the
// line is kept for the trash's sake, and the current one stays.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func aTrashedConceptsVersionsAreThePasssAsAnyConcepts(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	id, _ := fiveVersions(t, r, b, "gone")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "gone", textThree), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	before, err := r.ListVersions(ctx, id)
	require.NoError(t, err)
	require.Len(t, before, len(fiveBodies)+1)
	gone, _, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"a"}, nil)
	require.NoError(t, err)
	assert.EqualValues(t, 1, gone)

	versions, err := r.ListVersions(ctx, id)
	require.NoError(t, err)
	assert.Empty(t, versions, "a concept in the trash shows none of its versions")
	n, err := r.PruneVersions(ctx, 1, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Equal(t, len(before)-1, n, "the versions below the current one are the pass's, as of any concept")
	n, err = r.PruneVersions(ctx, 1, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Zero(t, n, "and the current one stays")
}

// The review reads the content before a change from the newest version below the one that stands, an import's left
// out. Once the pass took that version — keep 1 leaves the current one alone, and an import's own — the candidate
// stands with no version below, as a note of imports alone has: no error, and no content read in its place.
//
//nolint:thelper // a case of the suite, run as the body of its own subtest
func theReviewsVersionBelowIsEmptyOnceThePassTookIt(t *testing.T, newStore Factory) {
	r := newStore(t)
	b := seedBundle(t, r, "kb")
	writeNote(t, r, b, "policy/rule")
	writeNoteAs(t, r, b, &store.WriteOptions{Imported: true}, "notes/summary", theLink("policy/rule"))
	first, _ := writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
	second, _ := writeNote(t, r, b, "notes/summary", theLink("policy/rule"))
	time.Sleep(aMillisecond)
	writeNote(t, r, b, "policy/rule")

	page, _ := changeCandidates(t, r, b, "", 50)
	require.Len(t, page, 1)
	require.Equal(t, first.Version, page[0].PriorVersion, "the content before the change is a stored version")

	n, err := r.PruneVersions(t.Context(), 1, store.VersionPrunePage)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the two writes went; the current one and the import's own stay")

	page, total := changeCandidates(t, r, b, "", 50)
	require.Len(t, page, 1)
	assert.Equal(t, 1, total)
	assert.Equal(t, second.Version, page[0].Version, "the one that stands is not the pass's")
	assert.Zero(t, page[0].PriorVersion, "the version below went, and none is read in its place")
	assert.Empty(t, page[0].PriorContent)
}
