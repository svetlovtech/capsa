package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/okf"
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

// SearchLiteral walks one bundle's stored source, paged in the order of the
// concepts' keys: the index's order is the order the cursor continues by,
// whatever order the concepts were written in. A line is the file's — the
// chunks' texts are not what is read — a literal is a literal, a match has
// no status or type, and the token's restriction holds as in every search.
func TestSearchLiteralPagesInKeyOrder(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ko := seedBundle(t, r, "ko")
	// Written out of the keys' order. The chunks say "a.b" on their second
	// line; the files say otherwise.
	z := seedFull(t, r, kb, &conceptSpec{path: pathZMD, typ: typeNote, title: "z", content: "---\ntype: Note\ntitle: z\n---\na.b in z\n"})
	a := seedFull(t, r, kb, &conceptSpec{path: pathAMD, typ: typeNote, title: "a", status: okf.StatusDeprecated,
		content: "---\ntype: Note\ntitle: a\nstatus: deprecated\n---\nline 0\na.b here (0)\nplain 0\nline 1\na.b here (1)\nplain 1\nline 2\na.b here (2)\nplain 2\n"})
	m := seedFull(t, r, kb, &conceptSpec{path: pathMMD, typ: okf.TaskType, title: "m", status: okf.TaskInProgress,
		content: "---\ntype: Task\ntitle: m\nstatus: in_progress\n---\nnothing here\na.b in the second part\na.b twice\n"})
	x := seedFull(t, r, kb, &conceptSpec{path: "x.md", typ: typeNote, title: "x", content: "---\ntype: Note\ntitle: x\n---\naxb is not it\nstar * here\n"})
	for i := range 3 {
		seedChunk(t, r, a, &chunkSpec{ord: i, text: "line\na.b here\nplain\n"})
	}
	seedChunk(t, r, m, &chunkSpec{ord: 0, text: "nothing here"})
	seedChunk(t, r, m, &chunkSpec{ord: 1, text: "a.b in the second chunk\na.b twice\n"})
	seedChunk(t, r, z, &chunkSpec{ord: 0, text: "a.b in z"})
	seedChunk(t, r, x, &chunkSpec{ord: 0, text: "axb is not it\nstar * here"})
	o := seedFull(t, r, ko, &conceptSpec{path: pathAMD, typ: typeNote, title: "foreign", content: "---\n---\na.b in a foreign bundle\n"})
	seedChunk(t, r, o, &chunkSpec{ord: 0, text: "a.b in a foreign bundle"})

	one := func(path string, n int) [][2]any { return [][2]any{{path, n}} }
	whole := [][2]any{{pathAMD, 7}, {pathAMD, 10}, {pathAMD, 13}, {pathMMD, 7}, {pathMMD, 8}, {pathZMD, 5}}
	q := LiteralQuery{Needle: needleAB, IgnoreCase: true, Context: 1}
	in := &Filter{BundleID: kb.ID}

	// One page holds it all; nothing follows.
	page, err := r.SearchLiteral(ctx, kb.Slug, q, in, LiteralPos{}, 20)
	require.NoError(t, err)
	assert.Equal(t, whole, lines(page), "in the order of the keys, the file's numbers — the frontmatter's lines counted, never the chunks'")
	assert.Nil(t, page.Next)
	assert.Equal(t, "a.b here (0)", page.Matches[0].Text)
	assert.Equal(t, []string{"line 0"}, page.Matches[0].Before)
	assert.Equal(t, []string{"plain 0"}, page.Matches[0].After)

	// Two pages: the second starts behind the last line of the first —
	// inside a concept — and walks the bundle through.
	page, err = r.SearchLiteral(ctx, kb.Slug, q, in, LiteralPos{}, 4)
	require.NoError(t, err)
	assert.Equal(t, whole[:4], lines(page))
	require.NotNil(t, page.Next)
	assert.Equal(t, LiteralPos{Key: "kb/m.md", Lines: 1}, *page.Next)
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
		{needleAB, whole},
		{"axb", one("x.md", 5)},
		{"A.B", whole},
		{"(", whole[:3]},
		{"*", one("x.md", 6)},
		{"zz", nil},
		{"IN Z", one(pathZMD, 5)},
		{okf.StatusDeprecated, one(pathAMD, 4)},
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
	assert.Equal(t, [][2]any{{pathAMD, 3}}, lines(page))

	// A cursor is not signed: a position naming another bundle's concept
	// answers nothing of it.
	page, err = r.SearchLiteral(ctx, ko.Slug, q, &Filter{BundleID: ko.ID}, LiteralPos{Key: "kb/a.md"}, 20)
	require.NoError(t, err)
	assert.Equal(t, [][2]any{{pathAMD, 3}}, lines(page))
}

// The literal search reads the stored source and never the chunks' text: a
// first heading is matched as the line it is, a concept that is one heading
// is searched, the frontmatter's lines are searched, and a line two chunks
// share is found whole — with the file's lines around it. A token's
// restriction keeps a foreign bundle's heading out.
func TestSearchLiteralReadsTheStoredSource(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ko := seedBundle(t, r, "ko")
	// The concept of the review: a first heading, then ordinary text. Its
	// chunk holds the text without the heading, as the chunker leaves it,
	// and the frontmatter names a dependency.
	u := seedFull(t, r, kb, &conceptSpec{path: pathUMD, typ: typeNote, title: "u",
		content: "---\ntype: Note\ntitle: u\nx-capsa-depends-on: ops/backup\n---\n# UniqueSetting\nOrdinary text under it.\n"})
	seedChunk(t, r, u, &chunkSpec{ord: 0, text: "Ordinary text under it."})
	// One heading and nothing else: no chunk at all.
	seedFull(t, r, kb, &conceptSpec{path: "h.md", typ: typeNote, title: "h", content: "---\ntype: Note\ntitle: h\n---\n# OnlyHeading\n"})
	// A line two chunks share.
	c := seedFull(t, r, kb, &conceptSpec{path: "c.md", typ: typeNote, title: "c", content: "---\ntype: Note\n---\nalpha beta\ngamma delta\nepsilon\n"})
	seedChunk(t, r, c, &chunkSpec{ord: 0, text: "alpha beta\ngamma "})
	seedChunk(t, r, c, &chunkSpec{ord: 1, text: "delta\nepsilon"})
	seedFull(t, r, ko, &conceptSpec{path: "f.md", typ: typeNote, title: "f", content: "---\n---\n# UniqueSetting\nforeign\n"})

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
		page, err := r.SearchLiteral(ctx, kb.Slug, LiteralQuery{Needle: tc.needle, Context: 2}, &Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID, ko.ID}}, LiteralPos{}, 20)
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
			page, err = r.SearchLiteral(ctx, kb.Slug, LiteralQuery{Needle: tc.needle}, &Filter{BundleID: kb.ID, BundleIDs: []string{kb.ID}}, LiteralPos{}, 20)
			require.NoError(t, err)
			require.Len(t, page.Matches, 1, "the token's own line alone")
			assert.Equal(t, tc.line, page.Matches[0].Line)
			page, err = r.SearchLiteral(ctx, kb.Slug, LiteralQuery{Needle: tc.needle}, &Filter{BundleID: kb.ID, BundleIDs: []string{ko.ID}}, LiteralPos{}, 20)
			require.NoError(t, err)
			assert.Empty(t, page.Matches, "a bundle outside the restriction: no request, no line")
		}
	}
}

// SearchLiteral is narrowed to a path prefix: the walk starts at the prefix's
// bound, ends at the first concept not under it — a full batch behind it
// included — and a prefix nothing is under answers an empty page, not an
// error. Each line says whether its concept is stale, for the service's
// filter.
func TestSearchLiteralIsNarrowedToAPathPrefix(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	plain := "---\ntype: Note\n---\nneedle here\n"
	for _, spec := range []struct{ path, content string }{
		{"facts-old.md", plain},
		{"facts/alpha.md", plain},
		{"facts0/after.md", plain},
		{"runbooks/restore.md", plain},
	} {
		seedFull(t, r, kb, &conceptSpec{path: spec.path, typ: typeNote, title: spec.path, content: spec.content})
	}
	// A malformed stale_after is stale, as one that has passed.
	seedFull(t, r, kb, &conceptSpec{path: "facts/omega.md", typ: typeNote, title: "omega", content: plain, staleMalformed: true})
	// A full batch behind the prefix: the walk ends with the prefix.
	for i := range literalBatch {
		seedFull(t, r, kb, &conceptSpec{path: fmt.Sprintf("late/%03d.md", i), typ: typeNote, title: "late", content: plain})
	}
	q := LiteralQuery{Needle: "needle"}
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
		page, err := r.SearchLiteral(ctx, kb.Slug, q, &Filter{BundleID: kb.ID, PathPrefix: tc.prefix}, LiteralPos{}, 20)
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
	in := &Filter{BundleID: kb.ID, PathPrefix: "facts/"}
	first, err := r.SearchLiteral(ctx, kb.Slug, q, in, LiteralPos{}, 1)
	require.NoError(t, err)
	require.Len(t, first.Matches, 1)
	require.NotNil(t, first.Next)
	assert.Equal(t, LiteralPos{Key: "kb/facts/alpha.md", Lines: 1}, *first.Next)
	rest, err := r.SearchLiteral(ctx, kb.Slug, q, in, *first.Next, 5)
	require.NoError(t, err)
	assert.Equal(t, [][2]any{line("facts/omega.md")}, lines(rest))
	assert.Nil(t, rest.Next)

	now := time.Now()
	assert.False(t, first.Matches[0].StaleAt(now), "no stale_after: not stale")
	assert.True(t, rest.Matches[0].StaleAt(now), "a malformed stale_after")
}
