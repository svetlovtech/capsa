package storetest

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// seedTree stores what a bundle's tree is read over: documents at the root, under one folder, under two and under
// three, one of them an asset with its row; a Task, a deprecated concept and one in the trash, which the tree
// counts nowhere; and two other bundles, one whose slug has the first one's as its prefix. The bundle is "kb".
func seedTree(t *testing.T, r store.Store) {
	t.Helper()
	kb := seedBundle(t, r, "kb")
	seedFull(t, r, kb, &conceptSpec{path: "readme", typ: typeNote, content: "r"})
	seedFull(t, r, kb, &conceptSpec{path: "Zed/top", typ: typeNote, content: "top!"})
	seedFull(t, r, kb, &conceptSpec{path: "notes/a", typ: typeNote, content: "aaa"})
	seedFull(t, r, kb, &conceptSpec{path: "notes/deploy/x", typ: typeNote, content: "xx"})
	seedFull(t, r, kb, &conceptSpec{path: "notes/deploy/y/z", typ: typeNote, content: "zzz"})
	// The asset's text is longer than its row's size: the tree counts the size, the file's own.
	_, err := r.UpsertConceptIn(t.Context(), assetConcept(kb.ID, "shots/one", "the text"), kb, "tok",
		store.WriteOptions{Asset: upload("shots/one", assetSum(1), 12, store.AssetRead), Audit: &store.AuditRow{Actor: "tok", Action: store.ActionFilePut}})
	require.NoError(t, err)
	seedTask(t, r, kb, "tasks/x")
	seedFull(t, r, kb, &conceptSpec{path: "notes/old", typ: typeNote, status: okf.StatusDeprecated, content: "old"})
	seedFull(t, r, kb, &conceptSpec{path: "notes/gone", typ: typeNote, content: "gone"})
	gone, err := r.GetConcept(t.Context(), kb.ID, "notes/gone")
	require.NoError(t, err)
	_, err = r.TrashConcept(t.Context(), kb.ID, "notes/gone", store.WriteOptions{ExpectedVersion: gone.Version},
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	zz := seedBundle(t, r, "zz")
	seedFull(t, r, zz, &conceptSpec{path: "notes/other", typ: typeNote, content: "other!"})
	kb2 := seedBundle(t, r, "kb2")
	seedFull(t, r, kb2, &conceptSpec{path: "notes/two", typ: typeNote, content: "two"})
}

// Tree is the suite of a bundle's tree, through the store: the folders under the prefix asked, each level down to
// the depth asked, with the documents under each and their bytes; a document as the default listing counts it and
// an asset's bytes as its row's size; the page and its cursor; and the rows of another bundle never in the answer.
func Tree(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("the prefix asked, then its folders, each level to the depth asked, with their documents and bytes", func(t *testing.T) {
		r := newStore(t)
		seedTree(t, r)
		root := []store.TreeRow{
			{Prefix: "/", Depth: 0, Documents: 6, Bytes: 25},
			{Prefix: "Zed/", Depth: 1, Documents: 1, Bytes: 4},
			{Prefix: "notes/", Depth: 1, Documents: 3, Bytes: 8},
			{Prefix: "shots/", Depth: 1, Documents: 1, Bytes: 12},
		}
		for _, tc := range []struct {
			depth int
			want  []store.TreeRow
		}{
			{1, root},
			{2, []store.TreeRow{root[0], root[1], root[2], {Prefix: "notes/deploy/", Depth: 2, Documents: 2, Bytes: 5}, root[3]}},
			{3, []store.TreeRow{root[0], root[1], root[2], {Prefix: "notes/deploy/", Depth: 2, Documents: 2, Bytes: 5},
				{Prefix: "notes/deploy/y/", Depth: 3, Documents: 1, Bytes: 3}, root[3]}},
			{store.TreeMaxDepth, nil}, // the deepest folder is three levels down: nothing more to name
			{99, nil},                 // a depth over the most is the most
			{0, root},                 // a depth under one is one
			{-2, root},
		} {
			got, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: tc.depth})
			require.NoError(t, err, "depth %d", tc.depth)
			if tc.want == nil {
				tc.want = []store.TreeRow{root[0], root[1], root[2], {Prefix: "notes/deploy/", Depth: 2, Documents: 2, Bytes: 5},
					{Prefix: "notes/deploy/y/", Depth: 3, Documents: 1, Bytes: 3}, root[3]}
			}
			assert.Equal(t, tc.want, got.Rows, "depth %d: in path order, a folder's documents those under it at any depth", tc.depth)
			assert.False(t, got.Truncated, "depth %d", tc.depth)
			assert.Empty(t, got.NextAfter, "depth %d: the last page names no cursor", tc.depth)
		}
	})

	t.Run("a prefix asked names its own row first, as it is written or with its slash", func(t *testing.T) {
		r := newStore(t)
		seedTree(t, r)
		want := []store.TreeRow{
			{Prefix: "notes/deploy/", Depth: 0, Documents: 2, Bytes: 5},
			{Prefix: "notes/deploy/y/", Depth: 1, Documents: 1, Bytes: 3},
		}
		for _, prefix := range []string{"notes/deploy", "notes/deploy/", "/notes/deploy/"} {
			got, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Prefix: prefix, Depth: 2})
			require.NoError(t, err, prefix)
			assert.Equal(t, want, got.Rows, "prefix %q", prefix)
		}
		leaf, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Prefix: "notes/deploy/y/", Depth: 1})
		require.NoError(t, err)
		assert.Equal(t, []store.TreeRow{{Prefix: "notes/deploy/y/", Depth: 0, Documents: 1, Bytes: 3}}, leaf.Rows,
			"a depth of one names the folder's children, and a folder that holds a document alone stands as its own row")

		// A folder is a whole segment: a prefix no document is under answers none, and so does a bundle that is not there.
		for _, q := range []store.TreeQuery{{Prefix: "note"}, {Prefix: "notes/n"}, {Prefix: "nowhere"}, {Prefix: "tasks"}} {
			got, err := r.BundleTree(t.Context(), "kb", q)
			require.NoError(t, err, q.Prefix)
			assert.Empty(t, got.Rows, "prefix %q", q.Prefix)
		}
		none, err := r.BundleTree(t.Context(), "nope", store.TreeQuery{Depth: 2})
		require.NoError(t, err)
		assert.Empty(t, none.Rows, "an unknown bundle answers no row")
		none, err = r.BundleTree(t.Context(), "", store.TreeQuery{})
		require.NoError(t, err)
		assert.Empty(t, none.Rows, "no bundle answers no row")
	})

	t.Run("the limit cuts the page, the cursor asks for the rest, in the listings' byte order", func(t *testing.T) {
		r := newStore(t)
		seedTree(t, r)
		got, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: store.TreeMaxDepth, Limit: 3})
		require.NoError(t, err)
		assert.Equal(t, []string{"/", "Zed/", "notes/"}, prefixesOf(got.Rows), "a capital letter sorts before a small one: the byte order")
		assert.True(t, got.Truncated)
		assert.Equal(t, "notes/", got.NextAfter, "the last prefix shown is the cursor")

		got, err = r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: store.TreeMaxDepth, Limit: 3, After: "notes/"})
		require.NoError(t, err)
		assert.Equal(t, []string{"notes/deploy/", "notes/deploy/y/", "shots/"}, prefixesOf(got.Rows))
		assert.False(t, got.Truncated)
		assert.Empty(t, got.NextAfter)

		got, err = r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: store.TreeMaxDepth, Limit: 3, After: "zzzz/"})
		require.NoError(t, err)
		assert.Empty(t, got.Rows, "a cursor past the end is an empty page")
		got, err = r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: store.TreeMaxDepth, Limit: 1})
		require.NoError(t, err)
		assert.Equal(t, []string{"/"}, prefixesOf(got.Rows), "a limit of one is one")
		got, err = r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: store.TreeMaxDepth, Limit: -5})
		require.NoError(t, err)
		assert.Len(t, got.Rows, 6, "a limit under one is the bound itself")
		got, err = r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: store.TreeMaxDepth, Limit: store.TreeLimit + 5})
		require.NoError(t, err)
		assert.Len(t, got.Rows, 6, "a limit over the bound is the bound")
	})

	t.Run("the row of the prefix asked is the first whatever the byte order says of its name, and the cursor after it keeps what sorts before it", func(t *testing.T) {
		r := newStore(t)
		kb := seedBundle(t, r, "kb")
		seedFull(t, r, kb, &conceptSpec{path: "-inbox/a", typ: typeNote, content: "a"})
		seedFull(t, r, kb, &conceptSpec{path: "notes/a", typ: typeNote, content: "b"})
		first, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: 1, Limit: 1})
		require.NoError(t, err)
		assert.Equal(t, []store.TreeRow{{Prefix: "/", Depth: 0, Documents: 2, Bytes: 2}}, first.Rows, `"-" sorts before "/" in the byte order, and the root is still the first row`)
		assert.True(t, first.Truncated)
		assert.Equal(t, "/", first.NextAfter)
		second, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: 1, Limit: 1, After: first.NextAfter})
		require.NoError(t, err)
		assert.Equal(t, []store.TreeRow{{Prefix: "-inbox/", Depth: 1, Documents: 1, Bytes: 1}}, second.Rows, "the page after the root holds the folder that sorts before it")
		assert.Equal(t, "-inbox/", second.NextAfter)
		third, err := r.BundleTree(t.Context(), "kb", store.TreeQuery{Depth: 1, Limit: 1, After: second.NextAfter})
		require.NoError(t, err)
		assert.Equal(t, []string{"notes/"}, prefixesOf(third.Rows), "and the root's row is not among those after it again")
		assert.False(t, third.Truncated)
	})

	t.Run("the rows of another bundle are never in the answer, a slug that has another as its prefix included", func(t *testing.T) {
		r := newStore(t)
		seedTree(t, r)
		for slug, want := range map[string][]string{
			"kb":  {"/", "Zed/", "notes/", "notes/deploy/", "notes/deploy/y/", "shots/"},
			"kb2": {"/", "notes/"},
			"zz":  {"/", "notes/"},
		} {
			got, err := r.BundleTree(t.Context(), slug, store.TreeQuery{Depth: store.TreeMaxDepth})
			require.NoError(t, err, slug)
			assert.Equal(t, want, prefixesOf(got.Rows), slug)
		}
	})
}

func prefixesOf(rows []store.TreeRow) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Prefix
	}
	return out
}

// Map is the suite of a bundle's map: the root, then the folders by depth and in path order down to the depth
// asked, each with the documents under it at any depth, their types and the day of the newest write among them;
// a document as the default listing counts it, so a Task, a deprecated concept and one in the trash are nowhere;
// and the rows of another bundle never in the answer.
func Map(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("the root, then its folders by depth and in path order, with their documents, types and last writes", func(t *testing.T) {
		r := newStore(t)
		seedTree(t, r)
		root := []store.MapRow{
			{Folder: "/", Depth: 0, Concepts: 6, Types: []string{okf.AssetType, typeNote}},
			{Folder: "Zed/", Depth: 1, Concepts: 1, Types: []string{typeNote}},
			{Folder: "notes/", Depth: 1, Concepts: 3, Types: []string{typeNote}},
			{Folder: "shots/", Depth: 1, Concepts: 1, Types: []string{okf.AssetType}},
		}
		deep := []store.MapRow{{Folder: "notes/deploy/", Depth: 2, Concepts: 2, Types: []string{typeNote}}}
		deeper := []store.MapRow{{Folder: "notes/deploy/y/", Depth: 3, Concepts: 1, Types: []string{typeNote}}}
		for _, tc := range []struct {
			depth int
			want  []store.MapRow
		}{
			{1, root},
			{2, slices.Concat(root, deep)},
			{3, slices.Concat(root, deep, deeper)},
			{store.TreeMaxDepth, slices.Concat(root, deep, deeper)},
			{99, slices.Concat(root, deep, deeper)}, // a depth over the most is the most
			{0, root},                               // a depth under one is one
			{-2, root},
		} {
			got, err := r.BundleMap(t.Context(), "kb", tc.depth)
			require.NoError(t, err, "depth %d", tc.depth)
			for i := range tc.want {
				tc.want[i].LastWrite = lastWriteOf(t, r, tc.want[i].Folder)
			}
			assert.Equal(t, tc.want, got.Rows, "depth %d: a folder's documents those under it at any depth, its types each once", tc.depth)
			assert.False(t, got.Truncated, "depth %d", tc.depth)
		}
	})

	t.Run("an unknown bundle, and no bundle, answer no row; another bundle's rows are never in the answer", func(t *testing.T) {
		r := newStore(t)
		seedTree(t, r)
		for slug, want := range map[string][]string{
			"kb":  {"/", "Zed/", "notes/", "shots/", "notes/deploy/"},
			"kb2": {"/", "notes/"},
			"zz":  {"/", "notes/"},
		} {
			got, err := r.BundleMap(t.Context(), slug, 2)
			require.NoError(t, err, slug)
			assert.Equal(t, want, foldersOf(got.Rows), slug)
		}
		for _, slug := range []string{"nope", ""} {
			got, err := r.BundleMap(t.Context(), slug, 2)
			require.NoError(t, err, slug)
			assert.Empty(t, got.Rows, "bundle %q", slug)
		}
	})

	t.Run("a type whose name carries a comma is one type, as it was written", func(t *testing.T) {
		r := newStore(t)
		kb := seedBundle(t, r, "kb")
		seedFull(t, r, kb, &conceptSpec{path: "notes/a", typ: "Research,Note", content: "a"})
		seedFull(t, r, kb, &conceptSpec{path: "notes/b", typ: typeNote, content: "b"})
		got, err := r.BundleMap(t.Context(), "kb", 1)
		require.NoError(t, err)
		require.Len(t, got.Rows, 2)
		assert.Equal(t, []string{typeNote, "Research,Note"}, got.Rows[0].Types, "the root's")
		assert.Equal(t, []string{typeNote, "Research,Note"}, got.Rows[1].Types, "the folder's: the name is not split at its comma")
	})
}

// lastWriteOf is the day of the newest write among the bundle's current concepts under the folder, as the
// listing stamps it: a day in UTC, as the map names it.
func lastWriteOf(t *testing.T, r store.Store, folder string) string {
	t.Helper()
	rows, err := r.ListConcepts(t.Context(), "kb", strings.Trim(folder, "/"), false)
	require.NoError(t, err, folder)
	require.NotEmpty(t, rows, folder)
	var newest time.Time
	for i := range rows {
		if rows[i].UpdatedAt.After(newest) {
			newest = rows[i].UpdatedAt
		}
	}
	return newest.UTC().Format(time.DateOnly)
}

// foldersOf is the folders of a map's rows, in their order.
func foldersOf(rows []store.MapRow) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Folder
	}
	return out
}
