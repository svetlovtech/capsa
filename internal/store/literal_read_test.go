package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lines is a page as a test reads it: each line's path and number.
func lines(page *LiteralPage) [][2]any {
	if len(page.Matches) == 0 {
		return nil
	}
	out := make([][2]any, len(page.Matches))
	for i := range page.Matches {
		out[i] = [2]any{page.Matches[i].Path, page.Matches[i].Line}
	}
	return out
}

// SearchLiteral is the engine's grep over one bundle's chunks, paged in the
// order of the concepts' keys: the stream the engine cuts is the order the
// cursor continues by, whatever order the concepts were written in. A
// literal is a literal, a match has no status or type, and the token's
// restriction holds as in every search.
func TestSearchLiteralPagesInKeyOrder(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ko := seedBundle(t, r, "ko")
	// Written out of the keys' order.
	z := seedFull(t, r, kb, &conceptSpec{path: "z.md", typ: "Note", title: "z"})
	a := seedFull(t, r, kb, &conceptSpec{path: "a.md", typ: "Note", title: "a", status: "deprecated"})
	m := seedFull(t, r, kb, &conceptSpec{path: "m.md", typ: "Task", title: "m", status: "in_progress"})
	x := seedFull(t, r, kb, &conceptSpec{path: "x.md", typ: "Note", title: "x"})
	for i := range 3 {
		seedChunk(t, r, a, &chunkSpec{ord: i, text: fmt.Sprintf("line %d\na.b here (%d)\nplain %d\n", i, i, i)})
	}
	seedChunk(t, r, m, &chunkSpec{ord: 0, text: "nothing here"})
	seedChunk(t, r, m, &chunkSpec{ord: 1, text: "a.b in the second chunk\na.b twice\n"})
	seedChunk(t, r, z, &chunkSpec{ord: 0, text: "a.b in z"})
	seedChunk(t, r, x, &chunkSpec{ord: 0, text: "axb is not it\nstar * here"})
	o := seedFull(t, r, ko, &conceptSpec{path: "a.md", typ: "Note", title: "foreign"})
	seedChunk(t, r, o, &chunkSpec{ord: 0, text: "a.b in a foreign bundle"})

	one := func(path string, n int) [][2]any { return [][2]any{{path, n}} }
	whole := [][2]any{{"a.md", 2}, {"a.md", 2}, {"a.md", 2}, {"m.md", 1}, {"m.md", 2}, {"z.md", 1}}
	q := LiteralQuery{Needle: "a.b", IgnoreCase: true, Context: 1}
	in := &Filter{BundleID: kb.ID}

	// One page holds it all; nothing follows.
	page, err := r.SearchLiteral(ctx, kb.Slug, q, in, LiteralPos{}, 20)
	require.NoError(t, err)
	assert.Equal(t, whole, lines(page), "in the order of the keys, chunks by their place")
	assert.Nil(t, page.Next)
	assert.Equal(t, []string{"plain 0"}, page.Matches[0].After)
	assert.Equal(t, []string{"line 0"}, page.Matches[0].Before)

	// Two pages: the second starts behind the last line of the first —
	// inside a chunk — and walks the bundle through.
	page, err = r.SearchLiteral(ctx, kb.Slug, q, in, LiteralPos{}, 4)
	require.NoError(t, err)
	assert.Equal(t, whole[:4], lines(page))
	require.NotNil(t, page.Next)
	assert.Equal(t, LiteralPos{Key: "kb/m.md", Ord: 1, Lines: 1}, *page.Next)
	rest, err := r.SearchLiteral(ctx, kb.Slug, q, in, *page.Next, 4)
	require.NoError(t, err)
	assert.Equal(t, whole[4:], lines(rest))
	assert.Nil(t, rest.Next)

	// A line a page: six pages, none returned twice and none left out.
	var got [][2]any
	var skip LiteralPos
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
		{"a.b", whole},
		{"axb", one("x.md", 1)},
		{"A.B", whole},
		{"(", whole[:3]},
		{"*", one("x.md", 2)},
		{"zz", nil},
		{"IN Z", one("z.md", 1)},
	} {
		page, err := r.SearchLiteral(ctx, kb.Slug, LiteralQuery{Needle: tc.needle, IgnoreCase: true}, in, LiteralPos{}, 20)
		require.NoError(t, err, tc.needle)
		assert.Equal(t, tc.want, lines(page), "%q", tc.needle)
		assert.Nil(t, page.Next, "%q", tc.needle)
	}

	page, err = r.SearchLiteral(ctx, kb.Slug, LiteralQuery{Needle: "A.B"}, in, LiteralPos{}, 20)
	require.NoError(t, err)
	assert.Empty(t, page.Matches, "the case is the case when the folding is not asked")

	// The restriction: a bundle outside the token's is not searched — no
	// request, an empty page; inside it, the bundle asked for alone.
	foreign := &Filter{BundleID: kb.ID, BundleIDs: []string{ko.ID}}
	page, err = r.SearchLiteral(ctx, kb.Slug, q, foreign, LiteralPos{}, 20)
	require.NoError(t, err)
	assert.Empty(t, page.Matches)
	page, err = r.SearchLiteral(ctx, ko.Slug, q, &Filter{BundleID: ko.ID, BundleIDs: []string{ko.ID}}, LiteralPos{}, 20)
	require.NoError(t, err)
	assert.Equal(t, [][2]any{{"a.md", 1}}, lines(page))

	// A cursor is not signed: a position naming another bundle's concept
	// answers nothing of it.
	page, err = r.SearchLiteral(ctx, ko.Slug, q, &Filter{BundleID: ko.ID}, LiteralPos{Key: "kb/a.md"}, 20)
	require.NoError(t, err)
	assert.Equal(t, [][2]any{{"a.md", 1}}, lines(page))
}
