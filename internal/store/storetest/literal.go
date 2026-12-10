package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Literal is the suite of the literal search, through the store.
func Literal(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("the literal search pages in the order of the keys", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		ko := seedBundle(t, r, "ko")
		// Written out of the keys' order. The chunks say "a.b" on their second
		// line; the files say otherwise.
		seedConcept(t, r, kb, &concept{path: pathZMD, typ: typeNote, title: "z", content: "---\ntype: Note\ntitle: z\n---\na.b in z\n",
			chunks: []store.ChunkInput{{Ord: 0, Text: "a.b in z"}}})
		seedConcept(t, r, kb, &concept{path: pathAMD, typ: typeNote, title: "a", status: okf.StatusDeprecated,
			content: "---\ntype: Note\ntitle: a\nstatus: deprecated\n---\nline 0\na.b here (0)\nplain 0\nline 1\na.b here (1)\nplain 1\nline 2\na.b here (2)\nplain 2\n",
			chunks:  []store.ChunkInput{{Ord: 0, Text: "line\na.b here\nplain\n"}, {Ord: 1, Text: "line\na.b here\nplain\n"}, {Ord: 2, Text: "line\na.b here\nplain\n"}}})
		seedConcept(t, r, kb, &concept{path: pathMMD, typ: okf.TaskType, title: "m", status: okf.TaskInProgress,
			content: "---\ntype: Task\ntitle: m\nstatus: in_progress\n---\nnothing here\na.b in the second part\na.b twice\n",
			chunks:  []store.ChunkInput{{Ord: 0, Text: "nothing here"}, {Ord: 1, Text: "a.b in the second chunk\na.b twice\n"}}})
		seedConcept(t, r, kb, &concept{path: "x.md", typ: typeNote, title: "x", content: "---\ntype: Note\ntitle: x\n---\naxb is not it\nstar * here\n",
			chunks: []store.ChunkInput{{Ord: 0, Text: "axb is not it\nstar * here"}}})
		seedConcept(t, r, ko, &concept{path: pathAMD, typ: typeNote, title: "foreign", content: "---\n---\na.b in a foreign bundle\n",
			chunks: []store.ChunkInput{{Ord: 0, Text: "a.b in a foreign bundle"}}})

		one := func(path string, n int) [][2]any { return [][2]any{{path, n}} }
		whole := [][2]any{{pathAMD, 7}, {pathAMD, 10}, {pathAMD, 13}, {pathMMD, 7}, {pathMMD, 8}, {pathZMD, 5}}
		q := store.LiteralQuery{Needle: needleAB, IgnoreCase: true, Context: 1}
		in := &store.Filter{BundleID: kb.ID}

		// One page holds it all; nothing follows.
		page, err := r.SearchLiteral(ctx, kb.Slug, q, in, store.LiteralPos{}, 20)
		require.NoError(t, err)
		assert.Equal(t, whole, lines(page), "in the order of the keys, the file's numbers — the frontmatter's lines counted, never the chunks'")
		assert.Nil(t, page.Next)
		assert.Equal(t, "a.b here (0)", page.Matches[0].Text)
		assert.Equal(t, []string{"line 0"}, page.Matches[0].Before)
		assert.Equal(t, []string{"plain 0"}, page.Matches[0].After)

		// Two pages: the second starts behind the last line of the first —
		// inside a concept — and walks the bundle through.
		page, err = r.SearchLiteral(ctx, kb.Slug, q, in, store.LiteralPos{}, 4)
		require.NoError(t, err)
		assert.Equal(t, whole[:4], lines(page))
		require.NotNil(t, page.Next)
		assert.Equal(t, store.LiteralPos{Key: "kb/m.md", Lines: 1}, *page.Next)
		rest, err := r.SearchLiteral(ctx, kb.Slug, q, in, *page.Next, 4)
		require.NoError(t, err)
		assert.Equal(t, whole[4:], lines(rest))
		assert.Nil(t, rest.Next)

		// A line a page: six pages, none returned twice and none left out.
		var got [][2]any
		var skip store.LiteralPos
		for range 9 {
			p, err := r.SearchLiteral(ctx, kb.Slug, q, in, skip, 1)
			require.NoError(t, err)
			got = append(got, lines(p)...)
			if p.Next == nil {
				break
			}
			require.Len(t, p.Matches, 1)
			skip = *p.Next
		}
		assert.Equal(t, whole, got)

		// A literal is a literal: a dot is a dot, and the case is folded only
		// when asked.
		for _, tc := range []struct {
			needle string
			want   [][2]any
		}{
			{needleAB, whole},
			{"axb", one("x.md", 5)},
			{"A.B", whole},
			{"(", whole[:3]},
			{"*", one("x.md", 6)},
			{"zz", nil},
			{"IN Z", one(pathZMD, 5)},
			{okf.StatusDeprecated, one(pathAMD, 4)},
		} {
			page, err := r.SearchLiteral(ctx, kb.Slug, store.LiteralQuery{Needle: tc.needle, IgnoreCase: true}, in, store.LiteralPos{}, 20)
			require.NoError(t, err, tc.needle)
			assert.Equal(t, tc.want, lines(page), "%q", tc.needle)
			assert.Nil(t, page.Next, "%q", tc.needle)
		}

		page, err = r.SearchLiteral(ctx, kb.Slug, store.LiteralQuery{Needle: "A.B"}, in, store.LiteralPos{}, 20)
		require.NoError(t, err)
		assert.Empty(t, page.Matches, "the case is the case when the folding is not asked")

		// The restriction: a bundle outside the token's is not searched — no
		// request, an empty page; inside it, the bundle asked for alone.
		foreign := &store.Filter{BundleID: kb.ID, BundleIDs: []string{ko.ID}}
		page, err = r.SearchLiteral(ctx, kb.Slug, q, foreign, store.LiteralPos{}, 20)
		require.NoError(t, err)
		assert.Empty(t, page.Matches)
		page, err = r.SearchLiteral(ctx, ko.Slug, q, &store.Filter{BundleID: ko.ID, BundleIDs: []string{ko.ID}}, store.LiteralPos{}, 20)
		require.NoError(t, err)
		assert.Equal(t, [][2]any{{pathAMD, 3}}, lines(page))

		// A cursor is not signed: a position naming another bundle's concept
		// answers nothing of it.
		page, err = r.SearchLiteral(ctx, ko.Slug, q, &store.Filter{BundleID: ko.ID}, store.LiteralPos{Key: "kb/a.md"}, 20)
		require.NoError(t, err)
		assert.Equal(t, [][2]any{{pathAMD, 3}}, lines(page))
	})
	t.Run("the literal search reads the stored source", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		ko := seedBundle(t, r, "ko")
		// The concept of the review: a first heading, then ordinary text. Its
		// chunk holds the text without the heading, as the chunker leaves it,
		// and the frontmatter names a dependency.
		seedConcept(t, r, kb, &concept{path: pathUMD, typ: typeNote, title: "u",
			content: "---\ntype: Note\ntitle: u\nx-capsa-depends-on: ops/backup\n---\n# UniqueSetting\nOrdinary text under it.\n",
			chunks:  []store.ChunkInput{{Ord: 0, Text: "Ordinary text under it."}}})
		// One heading and nothing else: no chunk at all.
		seedConcept(t, r, kb, &concept{path: "h.md", typ: typeNote, title: "h", content: "---\ntype: Note\ntitle: h\n---\n# OnlyHeading\n"})
		// A line two chunks share.
		seedConcept(t, r, kb, &concept{path: "c.md", typ: typeNote, title: "c", content: "---\ntype: Note\n---\nalpha beta\ngamma delta\nepsilon\n",
			chunks: []store.ChunkInput{{Ord: 0, Text: "alpha beta\ngamma "}, {Ord: 1, Text: "delta\nepsilon"}}})
		seedConcept(t, r, ko, &concept{path: "f.md", typ: typeNote, title: "f", content: "---\n---\n# UniqueSetting\nforeign\n"})

		for _, tc := range []struct {
			needle     string
			path       string
			line       int
			text       string
			before     []string
			after      []string
			restricted bool
		}{
			{"UniqueSetting", pathUMD, 6, "# UniqueSetting", []string{"x-capsa-depends-on: ops/backup", yamlDivider}, []string{"Ordinary text under it."}, true},
			{"OnlyHeading", "h.md", 5, "# OnlyHeading", []string{"title: h", yamlDivider}, nil, false},
			{"ops/backup", pathUMD, 4, "x-capsa-depends-on: ops/backup", []string{"type: Note", "title: u"}, []string{yamlDivider, "# UniqueSetting"}, false},
			{"gamma delta", "c.md", 5, "gamma delta", []string{yamlDivider, "alpha beta"}, []string{"epsilon"}, false},
		} {
			page, err := r.SearchLiteral(ctx, kb.Slug, store.LiteralQuery{Needle: tc.needle, Context: 2}, &store.Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID, ko.ID}}, store.LiteralPos{}, 20)
			require.NoError(t, err, tc.needle)
			require.Len(t, page.Matches, 1, "%q: one line, in the token's bundle alone", tc.needle)
			m := page.Matches[0]
			assert.Equal(t, tc.path, m.Path, "%q", tc.needle)
			assert.Equal(t, tc.line, m.Line, "%q", tc.needle)
			assert.Equal(t, tc.text, m.Text, "%q", tc.needle)
			assert.Equal(t, tc.before, m.Before, "%q: the file's lines before it", tc.needle)
			assert.Equal(t, tc.after, m.After, "%q: the file's lines after it", tc.needle)
			assert.Nil(t, page.Next, "%q", tc.needle)
			if tc.restricted {
				// The same heading, in a bundle the token may not read.
				page, err = r.SearchLiteral(ctx, kb.Slug, store.LiteralQuery{Needle: tc.needle}, &store.Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID}}, store.LiteralPos{}, 20)
				require.NoError(t, err)
				require.Len(t, page.Matches, 1, "the token's own line alone")
				assert.Equal(t, tc.line, page.Matches[0].Line)
				page, err = r.SearchLiteral(ctx, kb.Slug, store.LiteralQuery{Needle: tc.needle}, &store.Filter{BundleID: kb.ID, BundleIDs: []string{ko.ID}}, store.LiteralPos{}, 20)
				require.NoError(t, err)
				assert.Empty(t, page.Matches, "a bundle outside the restriction: no request, no line")
			}
		}
	})
	t.Run("the literal search is narrowed to a path prefix", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		plain := "---\ntype: Note\n---\nneedle here\n"
		for _, spec := range []struct{ path, content string }{
			{"facts-old.md", plain},
			{"facts/alpha.md", plain},
			{"facts0/after.md", plain},
			{"runbooks/restore.md", plain},
		} {
			seedConcept(t, r, kb, &concept{path: spec.path, typ: typeNote, title: spec.path, content: spec.content})
		}
		// A malformed stale_after is stale, as one that has passed.
		seedConcept(t, r, kb, &concept{path: "facts/omega.md", typ: typeNote, title: "omega", content: plain, staleMalformed: true})
		// Two full batches behind the prefix: the walk ends with the prefix.
		for i := range 256 {
			seedConcept(t, r, kb, &concept{path: fmt.Sprintf("late/%03d.md", i), typ: typeNote, title: "late", content: plain})
		}
		q := store.LiteralQuery{Needle: "needle"}
		line := func(path string) [2]any { return [2]any{path, 4} } // the line of the body
		for _, tc := range []struct {
			prefix string
			want   [][2]any
		}{
			{"", nil},
			{"facts/", [][2]any{line("facts/alpha.md"), line("facts/omega.md")}},
			{"facts/o", [][2]any{line("facts/omega.md")}},
			{"facts", [][2]any{line("facts-old.md"), line("facts/alpha.md"), line("facts/omega.md"), line("facts0/after.md")}},
			{"notes/", nil},
		} {
			page, err := r.SearchLiteral(ctx, kb.Slug, q, &store.Filter{BundleID: kb.ID, PathPrefix: tc.prefix}, store.LiteralPos{}, 20)
			require.NoError(t, err, tc.prefix)
			if tc.prefix == "" {
				assert.Len(t, page.Matches, 20, "every concept is the walk's: the page is cut at the limit")
				require.NotNil(t, page.Next, "and more follow")
				continue
			}
			assert.Equal(t, tc.want, lines(page), "%q", tc.prefix)
			assert.Nil(t, page.Next, "%q: nothing follows the prefix", tc.prefix)
		}

		// A page cut at the limit under a prefix continues inside the prefix.
		in := &store.Filter{BundleID: kb.ID, PathPrefix: "facts/"}
		first, err := r.SearchLiteral(ctx, kb.Slug, q, in, store.LiteralPos{}, 1)
		require.NoError(t, err)
		require.Len(t, first.Matches, 1)
		require.NotNil(t, first.Next)
		assert.Equal(t, store.LiteralPos{Key: "kb/facts/alpha.md", Lines: 1}, *first.Next)
		rest, err := r.SearchLiteral(ctx, kb.Slug, q, in, *first.Next, 5)
		require.NoError(t, err)
		assert.Equal(t, [][2]any{line("facts/omega.md")}, lines(rest))
		assert.Nil(t, rest.Next)

		now := time.Now()
		assert.False(t, first.Matches[0].StaleAt(now), "no stale_after: not stale")
		assert.True(t, rest.Matches[0].StaleAt(now), "a malformed stale_after")
	})
}

// lines is a page as the suite reads it: each line's path and number.
func lines(page *store.LiteralPage) [][2]any {
	if len(page.Matches) == 0 {
		return nil
	}
	out := make([][2]any, len(page.Matches))
	for i := range page.Matches {
		out[i] = [2]any{page.Matches[i].Path, page.Matches[i].Line}
	}
	return out
}
