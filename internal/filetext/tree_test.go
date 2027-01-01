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
// times the bound is stopped at the bound's memory; a nest between the package's bound and the parser's
// own is measured and refused; a nest past the parser's own limit is the parser's error, and no walk.
func TestAnHTMLTreeIsBoundedInNodesAndDepth(t *testing.T) {
	cases := []struct {
		name string
		page string
		want treeError
	}{
		{"a page of 1,200,000 elements", strings.Repeat("<p>a", 600_000), treeError{what: "nodes", got: maxTreeNodes + 1, max: maxTreeNodes}},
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
