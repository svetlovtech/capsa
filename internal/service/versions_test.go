package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// fiveFiles are five contents a concept is written with, one version each.
var fiveFiles = []string{
	"---\ntype: Note\n---\n# First\n\nThe first text.\n",
	"---\ntype: Note\n---\n# Second\n\nThe second text.\n",
	"---\ntype: Note\n---\n# Third\n\nThe third text.\n",
	"---\ntype: Note\n---\n# Fourth\n\nThe fourth text.\n",
	"---\ntype: Note\n---\n# Fifth\n\nThe fifth text.\n",
}

// versionNumbers answers the numbers of a concept's versions as the reader lists them, the newest first.
func versionNumbers(t *testing.T, svc *Service, tok *store.Token, slug, path string) []int {
	t.Helper()
	page, err := svc.ConceptVersions(t.Context(), tok, slug, path, 0, 0)
	require.NoError(t, err)
	out := make([]int, 0, len(page.Versions))
	for _, v := range page.Versions {
		out = append(out, v.Version)
	}
	return out
}

// keep under 1 keeps every version: nothing is asked of any store and nothing goes.
func TestPruneVersionsUnderOneKeepsEveryVersion(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const path = "notes/a"
	for _, content := range fiveFiles {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, path, content)
		require.NoError(t, err)
	}

	for _, keep := range []int{0, -1} {
		gone, more, err := f.svc.PruneVersions(ctx, keep)
		require.NoError(t, err)
		assert.Empty(t, gone, "keep %d: nothing went", keep)
		assert.False(t, more)
	}
	assert.Equal(t, []int{5, 4, 3, 2, 1}, versionNumbers(t, f.svc, tok, f.slug, path), "five writes, five versions")
}

// The pass through the service keeps the newest N: a pruned version answers as an unknown one on every read of
// the service — the reader's «Changes» reads a version by its number, memory_get's `version` reads one as a file
// —, and the listing is shorter by what went. The answer names the base and its count.
func TestAPrunedVersionAnswersAsAnUnknownOneOnEveryRead(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const path = "notes/a"
	for _, content := range fiveFiles {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, path, content)
		require.NoError(t, err)
	}

	gone, more, err := f.svc.PruneVersions(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, []VersionPrune{{Count: 2}}, gone, "the home's database: an empty slug, where many bases stand, and how many went")
	assert.False(t, more, "one statement was the whole pass")
	assert.Equal(t, []int{5, 4, 3}, versionNumbers(t, f.svc, tok, f.slug, path), "the newest three, the current one among them")

	for _, n := range []int{1, 2} {
		_, err = f.svc.ConceptAtVersion(ctx, tok, f.slug, path, n)
		require.ErrorIs(t, err, store.ErrNotFound, "memory_get's version %d", n)
		var no *NoVersionError
		require.ErrorAs(t, err, &no, "answered as a version the concept never had")
		assert.Equal(t, NoVersionError{Asked: n, Latest: 5}, *no)
		_, err = f.svc.ConceptVersion(ctx, tok, f.slug, path, n)
		require.ErrorIs(t, err, store.ErrNotFound, "the reader's version %d", n)
	}
	for i, content := range fiveFiles[2:] {
		at, err := f.svc.ConceptAtVersion(ctx, tok, f.slug, path, i+3)
		require.NoError(t, err)
		assert.Equal(t, content, at.Content, "version %d is what its write wrote", i+3)
	}
	today, err := f.svc.GetConcept(ctx, tok, f.slug, path)
	require.NoError(t, err)
	assert.Equal(t, fiveFiles[4], today.Content, "the current file stands as it was")
}

// The pass runs in the home's database and in the database of every base, the home's first; with the setting off
// the home's store alone is asked.
func TestThePassOfTheVersionsRunsInEveryDatabase(t *testing.T) {
	svc, home, _, b, _ := ownBase(t, "own")
	ctx := t.Context()
	off := New(home, nil, nil, Config{})
	t.Cleanup(func() { _ = off.CloseBaseStores() })
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, w := range []struct{ slug, path string }{{"agent", "notes/a"}, {b.Slug, "notes/five"}} {
		for _, content := range fiveFiles {
			_, _, err := svc.PutConcept(ctx, writer, w.slug, w.path, content)
			require.NoError(t, err)
		}
	}

	// With the setting off the home's store alone is asked: nothing goes there, and the base's five stand in the
	// database of its own.
	gone, more, err := off.PruneVersions(ctx, 3)
	require.NoError(t, err)
	assert.Empty(t, gone, "nothing stood to go in the home's store")
	assert.False(t, more)
	assert.Equal(t, []int{5, 4, 3, 2, 1}, versionNumbers(t, svc, writer, b.Slug, "notes/five"), "the database of the base was not asked")

	// With the setting on the base is in a database of its own: the pass runs there too, once a statement.
	gone, more, err = svc.PruneVersions(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, []VersionPrune{{Slug: "agent", Count: 2}, {Slug: b.Slug, Count: 2}}, gone, "the home's first, then the base's own")
	assert.False(t, more)
	assert.Equal(t, []int{5, 4, 3}, versionNumbers(t, svc, writer, "agent", "notes/a"))
	assert.Equal(t, []int{5, 4, 3}, versionNumbers(t, svc, writer, b.Slug, "notes/five"), "pruned in the database of its own")
}

// pruneStore answers a fixed count to the retention's statement, or a failure, on a store that answers the registry.
type pruneStore struct {
	walkStore
	n   int
	err error
}

func (p *pruneStore) PruneVersions(context.Context, int, int) (int, error) { return p.n, p.err }

// The pass names each base beside its count, the home's first — an empty slug, where many stand — and a base where
// nothing went is not named. A statement that comes back full says more: versions may still stand, and the worker's
// next pass goes on.
func TestThePassNamesEachBaseAndSaysWhenMoreStand(t *testing.T) {
	home := &pruneStore{n: 2}
	home.rows = walkRows // the registry's rows: the home answers them
	made := map[string]store.Store{
		"b_a_da1b528": &pruneStore{n: 1}, "b_b_da1b528": &pruneStore{}, "b_d_da1b528": &pruneStore{n: store.VersionPrunePage},
	}
	svc, _ := walkOf(home, made, map[string]bool{"b_c_da1b528": true})
	t.Cleanup(func() { require.NoError(t, svc.CloseBaseStores()) })

	gone, more, err := svc.PruneVersions(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, []VersionPrune{{Slug: "", Count: 2}, {Slug: "a", Count: 1}, {Slug: "d", Count: store.VersionPrunePage}}, gone)
	assert.True(t, more, "the last statement came back full")

	made["b_d_da1b528"].(*pruneStore).n = store.VersionPrunePage - 1
	_, more, err = svc.PruneVersions(t.Context(), 3)
	require.NoError(t, err)
	assert.False(t, more, "no statement came back full: the pass is over")

	// A statement that fails ends the pass with it, naming the base.
	made["b_b_da1b528"].(*pruneStore).err = errors.New("the statement failed")
	_, _, err = svc.PruneVersions(t.Context(), 3)
	require.ErrorContains(t, err, "the versions' prune")
	assert.ErrorContains(t, err, "b: the statement failed")
}

// An import after a pass: the newest version an import wrote stays under the line, so a concept edited in capsa
// since answers `kept` when its file comes again — never a conflict, which `--yes` would store over the edit.
func TestAnImportAfterThePassAnswersKeptNeverConflict(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const path = "notes/a"
	dir := writeFiles(t, map[string]string{path + ".md": fiveFiles[0]})
	_, err := f.svc.ImportBundle(ctx, "import", dir, f.slug, false, false)
	require.NoError(t, err)
	for _, content := range fiveFiles[1:] {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, path, content)
		require.NoError(t, err)
	}

	gone, more, err := f.svc.PruneVersions(ctx, 2)
	require.NoError(t, err)
	require.Len(t, gone, 1)
	assert.Equal(t, 2, gone[0].Count, "versions 2 and 3 went; version 1, the import's, stays")
	assert.False(t, more)
	assert.Equal(t, []int{5, 4, 1}, versionNumbers(t, f.svc, tok, f.slug, path), "the current one, the newest under keep, and the import's own")

	st, err := f.svc.ImportBundle(ctx, "import", dir, f.slug, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Kept, "the concept changed in capsa and its file did not")
	assert.Zero(t, st.Conflicts)
}

// The succession with a version gone: the walk reads each step's decision from the version that wrote it and asks
// for no version a listing did not answer, so its answer is the same once the pass took the versions under them.
func TestTheSuccessionAnswersTheSameWithAGoneVersion(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	rule := func(text string) string { return "---\ntype: Rule\ntitle: " + text + "\n---\n" + text + "\n" }
	for _, p := range []string{"rules/current", "rules/mid", "rules/old"} {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, p, rule(p+" one"))
		require.NoError(t, err)
	}
	_, _, err := f.svc.PutConcept(ctx, tok, f.slug, "rules/old", rule("rules/old two"))
	require.NoError(t, err)
	for _, step := range [][2]string{{"rules/old", "rules/mid"}, {"rules/mid", "rules/current"}} {
		_, err := f.svc.DeprecateConcept(ctx, tok, f.slug, step[0], step[1])
		require.NoError(t, err)
	}
	before, err := f.svc.Succession(ctx, tok, f.slug, "rules/old")
	require.NoError(t, err)
	require.Len(t, before.Steps, 2)

	gone, _, err := f.svc.PruneVersions(ctx, 1)
	require.NoError(t, err)
	require.Len(t, gone, 1)
	assert.Equal(t, 3, gone[0].Count, "the writes under the decisions went: two of the old, one of the middle")

	after, err := f.svc.Succession(ctx, tok, f.slug, "rules/old")
	require.NoError(t, err)
	assert.Equal(t, before, after, "the walk answers as it did with every version kept")
}
