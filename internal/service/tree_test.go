package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A bundle's tree is read under the token — the folders with their documents and their bytes — and what is not
// asked is refused before anything is read: a depth outside 1 to 8, a prefix and a cursor outside the path's grammar.
func TestBundleTreeIsReadUnderTheTokenAndRefusesWhatIsNotAsked(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	writer := systemToken("cli")
	files := map[string]string{
		"readme":           "---\ntype: Note\n---\nr\n",
		"notes/deploy/x":   "---\ntype: Note\n---\nxx\n",
		"notes/deploy/y/z": "---\ntype: Note\n---\nzzz\n",
		"shots/one":        "---\ntype: Note\n---\nthe text\n",
	}
	for path, content := range files {
		_, _, err := svc.PutConcept(ctx, writer, "kb", path, content)
		require.NoError(t, err, path)
	}
	b, err := repo.GetBundle(ctx, "kb")
	require.NoError(t, err)

	t.Run("the folders under the prefix asked, to the depth asked, with their documents and bytes", func(t *testing.T) {
		tree, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 2})
		require.NoError(t, err)
		require.Len(t, tree.Rows, 4)
		assert.Equal(t, []string{"/", "notes/", "notes/deploy/", "shots/"}, []string{tree.Rows[0].Prefix, tree.Rows[1].Prefix, tree.Rows[2].Prefix, tree.Rows[3].Prefix})
		assert.Equal(t, []int{0, 1, 2, 1}, []int{tree.Rows[0].Depth, tree.Rows[1].Depth, tree.Rows[2].Depth, tree.Rows[3].Depth})
		assert.Equal(t, int64(4), tree.Rows[0].Documents, "every document of the bundle is under its root")
		assert.Equal(t, int64(2), tree.Rows[1].Documents, "a folder's documents are those under it at any depth")
		assert.Equal(t, int64(2), tree.Rows[2].Documents)
		stored := map[string]int64{}
		var whole int64
		for path := range files {
			c, err := repo.GetConcept(ctx, b.ID, path)
			require.NoError(t, err)
			stored[path] = int64(len(c.Content))
			whole += stored[path]
		}
		assert.Equal(t, whole, tree.Rows[0].Bytes, "a document's bytes are its content's as the database holds it")
		assert.Equal(t, stored["notes/deploy/x"]+stored["notes/deploy/y/z"], tree.Rows[1].Bytes, "a folder's bytes are its documents', its sub-folders' included")
		assert.Equal(t, tree.Rows[1].Bytes, tree.Rows[2].Bytes, "the folder under it holds all that its parent does")
		assert.Equal(t, stored["shots/one"], tree.Rows[3].Bytes)
		assert.False(t, tree.Truncated)
		assert.Empty(t, tree.NextAfter)

		tree, err = svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Prefix: "notes/deploy", Depth: 8})
		require.NoError(t, err)
		assert.Equal(t, []string{"notes/deploy/", "notes/deploy/y/"}, []string{tree.Rows[0].Prefix, tree.Rows[1].Prefix}, "the prefix as written, without its slash")
		tree, err = svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 8, Limit: 1})
		require.NoError(t, err)
		require.Len(t, tree.Rows, 1)
		assert.True(t, tree.Truncated)
		assert.Equal(t, "/", tree.NextAfter)
		tree, err = svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 8, Limit: 1, After: tree.NextAfter})
		require.NoError(t, err)
		require.Len(t, tree.Rows, 1)
		assert.Equal(t, "notes/", tree.Rows[0].Prefix, "the cursor asks for the page after")

		empty, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Prefix: "nowhere", Depth: 1})
		require.NoError(t, err)
		assert.Empty(t, empty.Rows)
	})

	t.Run("a bundle the token may not read answers as an unknown one", func(t *testing.T) {
		stranger := &store.Token{Name: "stranger", Scopes: []string{store.ScopeRead}, BundleIDs: []string{"another-base"}}
		_, err := svc.BundleTree(ctx, stranger, "kb", store.TreeQuery{Depth: 1})
		require.ErrorIs(t, err, ErrNoBundle)
		assert.EqualError(t, err, "capsa: bundle not found: kb", "the slug the caller gave, and nothing more")
		_, err = svc.BundleTree(ctx, stranger, "nope", store.TreeQuery{Depth: 1})
		require.ErrorIs(t, err, ErrNoBundle)
		assert.EqualError(t, err, "capsa: bundle not found: nope")
		_, err = svc.BundleTree(ctx, writer, "nope", store.TreeQuery{Depth: 1})
		require.ErrorIs(t, err, ErrNoBundle)
		member := &store.Token{Name: "member", Scopes: []string{store.ScopeRead}, BundleIDs: []string{b.ID}}
		tree, err := svc.BundleTree(ctx, member, "kb", store.TreeQuery{Depth: 1})
		require.NoError(t, err, "a token given the bundle reads it")
		require.Len(t, tree.Rows, 3)
	})

	t.Run("what is not asked is refused before anything is read", func(t *testing.T) {
		for _, depth := range []int{0, -1, store.TreeMaxDepth + 1, 99} {
			_, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: depth})
			require.ErrorIs(t, err, ErrInvalidDepth, "depth %d", depth)
		}
		for _, depth := range []int{1, store.TreeMaxDepth} {
			_, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: depth})
			require.NoError(t, err, "depth %d", depth)
		}
		for _, prefix := range []string{"../x", "notes/../x", ".hidden/x", "notes/.hidden", "/notes/../y"} {
			_, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 1, Prefix: prefix})
			require.ErrorIs(t, err, ErrInvalidPath, "prefix %q", prefix)
			assert.True(t, strings.HasPrefix(err.Error(), "capsa: invalid concept path: "), "the refusal names no content: %q", err.Error())
		}
		_, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 1, After: "../x/"})
		require.ErrorIs(t, err, ErrInvalidPath)
		_, err = svc.BundleTree(ctx, writer, "nope", store.TreeQuery{Depth: 0})
		require.ErrorIs(t, err, ErrInvalidDepth, "refused before the bundle is looked for")
		_, err = svc.BundleTree(ctx, writer, "nope", store.TreeQuery{Depth: 1, After: "notes"})
		require.ErrorIs(t, err, ErrInvalidPath, "a cursor of another shape is refused before the bundle is looked for, never the first page again")
		_, err = svc.BundleTree(ctx, writer, "nope", store.TreeQuery{Depth: 1, Limit: store.TreeLimit + 1})
		require.ErrorIs(t, err, ErrInvalidLimit, "a page over the bound is refused before the bundle is looked for, never cut to the bound")
		tree, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 1, Limit: -1})
		require.NoError(t, err, "a limit under one is the bound, the documented default")
		assert.LessOrEqual(t, len(tree.Rows), store.TreeLimit)
	})

	t.Run("a folder is not a document, and a cursor is a prefix as a page answers it", func(t *testing.T) {
		for _, path := range []string{"log/child", "index/inner/x"} {
			_, _, err := svc.PutConcept(ctx, writer, "kb", path, "---\ntype: Note\n---\nx\n")
			require.NoError(t, err, path)
		}
		for _, prefix := range []string{"log", "index/inner"} {
			tree, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Prefix: prefix, Depth: 1})
			require.NoError(t, err, "the folder %q is read: its name is reserved for a document, never for a folder", prefix)
			require.NotEmpty(t, tree.Rows)
			assert.Equal(t, prefix+"/", tree.Rows[0].Prefix)
		}
		page, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 1, Limit: 3, After: "index/"})
		require.NoError(t, err)
		prefixes := make([]string, 0, len(page.Rows))
		for _, row := range page.Rows {
			prefixes = append(prefixes, row.Prefix)
		}
		assert.Equal(t, []string{"log/", "notes/", "shots/"}, prefixes, "a cursor naming a folder of a reserved name is asked on: the level's rows after it")
		for _, after := range []string{"log", "notes", "hidden", ".hidden/", "notes//", "../x/"} {
			_, err := svc.BundleTree(ctx, writer, "kb", store.TreeQuery{Depth: 1, After: after})
			require.ErrorIs(t, err, ErrInvalidPath, "cursor %q", after)
		}
	})
}

// A bundle's map is read under the token — the root and the folders two levels down, with their documents, their
// types and the day of the last write — and a bundle the token may not read answers as an unknown one.
func TestBundleMapIsReadUnderTheToken(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	writer := systemToken("cli")
	for path, content := range map[string]string{
		"readme":           "---\ntype: Note\n---\nr\n",
		"notes/deploy/x":   "---\ntype: Decision\n---\nxx\n",
		"notes/deploy/y/z": "---\ntype: Note\n---\nzzz\n",
		"shots/one":        "---\ntype: Asset\n---\nthe text\n",
	} {
		_, _, err := svc.PutConcept(ctx, writer, "kb", path, content)
		require.NoError(t, err, path)
	}
	b, err := repo.GetBundle(ctx, "kb")
	require.NoError(t, err)

	m, err := svc.BundleMap(ctx, writer, "kb")
	require.NoError(t, err)
	require.Len(t, m.Rows, 4)
	assert.Equal(t, []string{"/", "notes/", "shots/", "notes/deploy/"}, []string{m.Rows[0].Folder, m.Rows[1].Folder, m.Rows[2].Folder, m.Rows[3].Folder},
		"the root, then the folders by depth and in path order")
	assert.Equal(t, []int{0, 1, 1, 2}, []int{m.Rows[0].Depth, m.Rows[1].Depth, m.Rows[2].Depth, m.Rows[3].Depth})
	assert.Equal(t, []int64{4, 2, 1, 2}, []int64{m.Rows[0].Concepts, m.Rows[1].Concepts, m.Rows[2].Concepts, m.Rows[3].Concepts},
		"a folder's documents are those under it at any depth")
	assert.Equal(t, []string{"Asset", "Decision", "Note"}, m.Rows[0].Types, "the types met, each once, in byte order")
	assert.Equal(t, []string{"Decision", "Note"}, m.Rows[1].Types)
	assert.Equal(t, []string{"Asset"}, m.Rows[2].Types)
	// Each row's day is the newest write among its own documents, read from the listing — never one
	// document's day for every row: writes that cross midnight UTC differ by a day.
	for _, row := range m.Rows {
		assert.Regexp(t, `^\d{4}-\d{2}-\d{2}$`, row.LastWrite, "%s: a day", row.Folder)
		assert.Equal(t, newestWrite(t, repo, b.Slug, row.Folder), row.LastWrite, "%s: the day of the newest write among its documents", row.Folder)
	}
	assert.False(t, m.Truncated)

	t.Run("a bundle the token may not read answers as an unknown one", func(t *testing.T) {
		stranger := &store.Token{Name: "stranger", Scopes: []string{store.ScopeRead}, BundleIDs: []string{"another-base"}}
		_, err := svc.BundleMap(ctx, stranger, "kb")
		require.ErrorIs(t, err, ErrNoBundle)
		assert.EqualError(t, err, "capsa: bundle not found: kb", "the slug the caller gave, and nothing more")
		_, err = svc.BundleMap(ctx, stranger, "nope")
		require.ErrorIs(t, err, ErrNoBundle)
		_, err = svc.BundleMap(ctx, writer, "nope")
		require.ErrorIs(t, err, ErrNoBundle)
		member := &store.Token{Name: "member", Scopes: []string{store.ScopeRead}, BundleIDs: []string{b.ID}}
		got, err := svc.BundleMap(ctx, member, "kb")
		require.NoError(t, err, "a token given the bundle reads it")
		require.Len(t, got.Rows, 4)
	})
}

// newestWrite is the day of the newest write among the bundle's current concepts under the folder, in UTC, as the
// map names it: the listing stamps the documents, and no write's timing can make the expectation differ.
func newestWrite(t *testing.T, repo store.Store, slug, folder string) string {
	t.Helper()
	rows, err := repo.ListConcepts(t.Context(), slug, strings.Trim(folder, "/"), false)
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
