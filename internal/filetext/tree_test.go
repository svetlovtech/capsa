package filetext

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// nestXML is a document part whose tree holds n elements under a root that is closed: nested one in the
// next when end is given, siblings when it is not.
func nestXML(open, end string, n int) string {
	return "<w:document>" + strings.Repeat(open, n) + strings.Repeat(end, n) + "</w:document>"
}

// allocated is the bytes the process allocated while f ran.
func allocated(t *testing.T, f func()) uint64 {
	t.Helper()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// readAllocated reads bytes as a document and answers the error and the bytes the read allocated.
func readAllocated(t *testing.T, name, mediaType string, data []byte) (size uint64, err error) {
	t.Helper()
	size = allocated(t, func() {
		_, err = New(Options{}).Read(t.Context(), name, mediaType, bytes.NewReader(data), int64(len(data)))
	})
	return size, err
}

// theReopeningPage is a page that makes the HTML parser's list of active formatting elements long — k
// elements of distinct attributes — and then rebuilds all of it m times: every row clears the open
// elements and the next font opens them again. Half a megabyte of it makes ten millions of nodes.
func theReopeningPage(k, m int) string {
	var page strings.Builder
	page.WriteString("<table>")
	for i := range k {
		fmt.Fprintf(&page, "<font color=#%06x><tr>", i)
	}
	page.WriteString(strings.Repeat("<font color=#ffffff><tr>", m))
	return page.String()
}

// A document's tree is bounded: a nest of 200,000 levels, a document of 2,000,000 elements and a nest
// deeper than the stack — 7,500,000 levels are 540 MB of frames in the walk that looks for the body, over
// the 512 MB a stack grows to — are refused by the bound and by what the reader had made when it refused:
// one over it. What the reader made to refuse them is held at the bound, not at the document's size.
func TestATreeNestedPastTheBoundIsRefused(t *testing.T) {
	cases := []struct {
		name string
		xml  string
		want treeError
	}{
		{"a nest of 200,000 levels", nestXML("<a>", "</a>", 200_000), treeError{what: "levels", got: maxTreeDepth + 1, max: maxTreeDepth}},
		{"a document of 2,000,000 elements", nestXML("<a/>", "", 2_000_000), treeError{what: "nodes", got: maxTreeNodes + 1, max: maxTreeNodes}},
		{"a nest of 7,500,000 levels, the stack's end", nestXML("<a>", "</a>", 7_500_000), treeError{what: "levels", got: maxTreeDepth + 1, max: maxTreeDepth}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := zipOf(t, "word/document.xml", c.xml)
			size, err := readAllocated(t, "x.docx", docxMediaType, data)
			require.Error(t, err)
			var over *treeError
			require.ErrorAs(t, err, &over)
			assert.Equal(t, c.want, *over)
			assert.Equal(t, fmt.Sprintf("the document's tree has %d %s, over the bound of %d %s", c.want.got, c.want.what, c.want.max, c.want.what), err.Error())
			assert.ErrorIs(t, err, ErrTreeBound)
			assert.Less(t, size, uint64(512<<20), "the bytes allocated to refuse it")
		})
	}
}

// The bound is a place: a tree at it stands whole, and one level or one node more is refused. The part's
// own root is the first level, so a nest of 255 under it is a tree of 256.
func TestATreeAtTheBoundStands(t *testing.T) {
	root, err := parseXML(t.Context(), []byte(nestXML("<a>", "</a>", maxTreeDepth-1)))
	require.NoError(t, err, "the bound's levels stand")
	assert.Equal(t, "a", deepest(root).name, "and the tree is walked to its last level")

	_, err = parseXML(t.Context(), []byte(nestXML("<a>", "</a>", maxTreeDepth)))
	require.Error(t, err, "one level more is refused")
	assert.EqualError(t, err, "the document's tree has 257 levels, over the bound of 256 levels")

	root, err = parseXML(t.Context(), []byte(nestXML("<a/>", "", maxTreeNodes-1)))
	require.NoError(t, err, "the bound's elements stand")
	assert.Len(t, root.kids[0].kids, maxTreeNodes-1)

	_, err = parseXML(t.Context(), []byte(nestXML("<a/>", "", maxTreeNodes)))
	require.Error(t, err, "one element more is refused")
	assert.EqualError(t, err, "the document's tree has 1000001 nodes, over the bound of 1000000 nodes")
}

// deepest is the last element of a tree's first branch, by a walk that keeps its own stack.
func deepest(root *xnode) *xnode {
	n := root
	for len(n.kids) > 0 {
		n = n.kids[0]
	}
	return n
}

// The tokens of a page that make a node are counted to the bound, one over it, and the longest is
// measured: a page at the bound is counted whole, one token more is refused with the count at the bound.
func TestTheTokensOfAPageAreCountedToTheBound(t *testing.T) {
	const page = "<p>a<!--c--><br/></p>"

	tokens, err := countHTML([]byte(page), 4)
	require.NoError(t, err, "four tokens that make a node stand at the bound of four")
	assert.Equal(t, htmlTokens{nodes: 4, longest: 8}, tokens, "the end tag makes none, and the comment is the longest token")

	_, err = countHTML([]byte(page), 3)
	var over *treeError
	require.ErrorAs(t, err, &over)
	assert.Equal(t, treeError{what: "nodes", got: 4, max: 3}, *over, "the count stops at one over the bound")
}

// An HTML page's tree is bounded as a document's: a page of more tokens than the bound is refused before
// a node is made; a page that makes the parser rebuild its formatting elements until the tree is ten
// times the bound — from three elements as from five hundred — is refused before a node is made too, by
// the count of the rebuilt elements; a nest between the package's bound and the parser's own is measured
// and refused; a nest past the parser's own limit is the parser's error, and no walk.
func TestAnHTMLTreeIsBoundedInNodesAndDepth(t *testing.T) {
	cases := []struct {
		name string
		page string
		want treeError
	}{
		{"a page of 1,200,000 elements", strings.Repeat("<p>a", 600_000), treeError{what: "nodes", got: maxTreeNodes + 1, max: maxTreeNodes}},
		{"a page that rebuilds 3 formatting elements 200,000 times", theReopeningPage(3, 200_000), treeError{what: "nodes", max: maxTreeNodes}},
		{"a page that rebuilds 10 formatting elements 100,000 times", theReopeningPage(10, 100_000), treeError{what: "nodes", max: maxTreeNodes}},
		{"a page that rebuilds 500 formatting elements 20,000 times", theReopeningPage(500, 20_000), treeError{what: "nodes", max: maxTreeNodes}},
		{"a nest of 300 levels", strings.Repeat("<b>", 300) + "x", treeError{what: "levels", got: 303, max: maxTreeDepth}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := []byte(c.page)
			size, err := readAllocated(t, "x.html", "text/html", data)
			require.Error(t, err)
			var over *treeError
			require.ErrorAs(t, err, &over)
			assert.Equal(t, c.want, *over)
			assert.Less(t, size, uint64(512<<20), "the bytes allocated to refuse it")
		})
	}

	nest := []byte(strings.Repeat("<b>", 2_000) + "x")
	_, err := New(Options{}).Read(t.Context(), "x.html", "text/html", bytes.NewReader(nest), int64(len(nest)))
	require.Error(t, err, "a nest past the parser's own limit of 512 is refused")
	assert.ErrorContains(t, err, "cannot be parsed")
}

// A reader asks the caller's context as it reads. The door asks once before it hands the bytes over; a
// context that has ended by then stops the read inside the reader — in a document's part and in an HTML
// page alike — with the context's error: a reader that never asks reads a document to its end.
func TestAReaderAsksTheCallersContextAsItReads(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	docx := zipOf(t, "word/document.xml", nestXML("<a>", "</a>", 200_000))
	_, err := readDOCX(ctx, nil, &source{name: "x", data: docx, size: int64(len(docx))})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)

	page := strings.Repeat("<p>a", 100_000)
	_, err = readHTML(ctx, nil, &source{name: "x", mediaType: "text/html", data: []byte(page), size: int64(len(page))})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

// The count is not below the parser's: on a reopening page, a table of rows and cells, and a page of
// blocks, the nodes the parser makes stand at or under the tokens plus the count, whatever the sizes —
// the count may count more than the parser makes, never fewer, or a page would pass the door and be
// left to the allocation.
func TestTheRebuiltCountIsNotBelowTheParsers(t *testing.T) {
	reopening := []struct{ k, m int }{{3, 50}, {10, 50}, {3, 3}, {1, 20}, {1, 0}}
	pages := make([]string, 0, 2+len(reopening))
	pages = append(pages, "<table><tr><td>a</td><td>b<tr><td>c", "<table><tbody><tr><td>a</td></tr><tr><td>b</table>")
	for _, c := range reopening {
		pages = append(pages, theReopeningPage(c.k, c.m))
	}
	for _, page := range pages {
		data := []byte(page)
		tokens, err := countHTML(data, maxTreeNodes)
		require.NoError(t, err)
		estimate := tokens.nodes + rebuiltHTML(data, maxTreeNodes)
		doc, err := html.Parse(bytes.NewReader(data))
		require.NoError(t, err)
		made, _ := htmlBounds(doc)
		assert.LessOrEqual(t, made, estimate, "a page of %d bytes: the parser made %d nodes, the count allows %d", len(page), made, estimate)
	}
}

// The real page stands under the count: the DOM Standard's tokens and its rebuilt elements are under the
// bound, as its 69,920 nodes are.
func TestTheRealPageStandsUnderTheCount(t *testing.T) {
	data := theRealPage(t)
	tokens, err := countHTML(data, maxTreeNodes)
	require.NoError(t, err)
	rebuilt := rebuiltHTML(data, maxTreeNodes)
	t.Logf("the DOM Standard page: %d tokens that make a node, %d elements counted as rebuilt", tokens.nodes, rebuilt)
	assert.LessOrEqual(t, tokens.nodes+rebuilt, maxTreeNodes)
}

// aNeighbourAllocates makes the bytes the process has allocated grow by n, as a busy neighbour does: in
// chunks dropped as they are made, so nothing is held.
func aNeighbourAllocates(n uint64) {
	for ; n > 0; n -= min(n, 1<<20) {
		chunk := make([]byte, min(n, 1<<20))
		chunk[0] = 1
		runtime.KeepAlive(chunk)
	}
}

// A neighbour's allocation is not the page's. The page is bounded before its parse, by its own tokens
// and its rebuilt elements; what the process allocates meanwhile is the host's last line, at backstopAt
// trees at the bound: a neighbour that allocates two trees' budgets between two of the parser's reads —
// more than the page costs, and enough to have refused it when the allocation was the page's measure —
// stops nothing, and one that allocates past backstopAt trees stops the parse. A valid page read beside
// the first is read whole.
func TestANeighbourSAllocationIsNotThePages(t *testing.T) {
	const page = "<p>a paragraph</p>\n"
	data := []byte(strings.Repeat(page, 5_000))
	room := uint64(maxTreeNodes) * nodeAlloc

	p := newParseReader(t.Context(), data, 0)
	buf := make([]byte, 4096)
	_, err := p.Read(buf)
	require.NoError(t, err, "the parser's first read")
	aNeighbourAllocates(2 * room)
	_, err = p.Read(buf)
	require.NoError(t, err, "two trees at the bound beside it are the neighbour's, not the page's")
	if rest := int64(backstopAt)*int64(room) + 1<<20 - int64(2*room); rest > 0 {
		aNeighbourAllocates(uint64(rest))
	}
	_, err = p.Read(buf)
	var over *treeError
	require.ErrorAs(t, err, &over, "the last line: past backstopAt trees the parse is stopped")
	assert.Equal(t, treeError{what: "nodes", max: maxTreeNodes}, *over)

	ctx := &allocatingContext{Context: t.Context(), bytes: 2 * room}
	d, err := New(Options{}).Read(ctx, "x.html", "text/html", bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err, "a valid page beside a neighbour is read")
	assert.Equal(t, uint64(2)*room, ctx.spent, "and the neighbour allocated inside the parse, after the door's ask")
	assert.GreaterOrEqual(t, ctx.asks, 3, "the reader asked inside the parse")
	assert.True(t, strings.HasPrefix(d.Text, "a paragraph"), "and the text was read")
}

// allocatingContext is a caller's context that stands for a neighbour: the door asks it once before the
// read and the reader asks it between the parser's reads; on the second ask — inside the parse, where
// the reader measures the process — it allocates its bytes.
type allocatingContext struct {
	//nolint:containedctx // a context that stands for a neighbour is the reader's only door into its parse
	context.Context
	bytes uint64
	spent uint64
	asks  int
}

func (c *allocatingContext) Err() error {
	c.asks++
	if c.asks >= 2 && c.spent < c.bytes {
		aNeighbourAllocates(c.bytes - c.spent)
		c.spent = c.bytes
	}
	return c.Context.Err()
}
