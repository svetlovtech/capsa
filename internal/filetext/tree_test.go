package filetext

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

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

// A page is counted to the bound, one over it: the tokens that make a node — four here, the end tag
// makes none — and the four the parser implies, the document and its html, head and body.
func TestAPageIsCountedToTheBound(t *testing.T) {
	const page = "<p>a<!--c--><br/></p>"

	count, err := countPage(t.Context(), []byte(page), 8)
	require.NoError(t, err, "eight stand at the bound of eight")
	assert.Equal(t, pageTokens{tokens: 4, rebuilt: 4}, count)

	_, err = countPage(t.Context(), []byte(page), 7)
	var over *treeError
	require.ErrorAs(t, err, &over)
	assert.Equal(t, treeError{what: "nodes", got: 8, max: 7}, *over, "the count stops at one over the bound")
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
			assert.Equal(t, c.want.what, over.what)
			assert.Equal(t, c.want.max, over.max)
			if c.want.got == 0 {
				assert.Greater(t, over.got, over.max, "the count stands over the bound")
			} else {
				assert.Equal(t, c.want.got, over.got)
			}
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
// the count may count more than the parser makes, never fewer.
func TestTheRebuiltCountIsNotBelowTheParsers(t *testing.T) {
	reopening := []struct{ k, m int }{{3, 50}, {10, 50}, {3, 3}, {1, 20}, {1, 0}}
	pages := make([]string, 0, 2+len(reopening))
	pages = append(pages, "<table><tr><td>a</td><td>b<tr><td>c", "<table><tbody><tr><td>a</td></tr><tr><td>b</table>",
		theColumnPage(100), theBrPage(20, 100), theBrPage(3, 5))
	for _, c := range reopening {
		pages = append(pages, theReopeningPage(c.k, c.m))
	}
	for _, page := range pages {
		data := []byte(page)
		count, err := countPage(t.Context(), data, maxTreeNodes)
		require.NoError(t, err)
		estimate := count.tokens + count.rebuilt
		doc, err := html.Parse(bytes.NewReader(data))
		require.NoError(t, err)
		made, _ := htmlBounds(doc)
		assert.LessOrEqual(t, made, estimate, "a page of %d bytes: the parser made %d nodes, the count allows %d", len(page), made, estimate)
	}
}

// theColumnPage is a table whose one column group holds n columns, each under the group it found open.
func theColumnPage(n int) string {
	return "<table><colgroup>" + strings.Repeat("<col>", n) + "</colgroup></table>"
}

// theBrPage is a table that gathers kinds formatting elements on its list, off the stack — one before each
// of kinds rows — and then makes the parser remake them all times times: </br> is taken as a br's start
// tag, which remakes the open formatting elements before anything else.
func theBrPage(kinds, times int) string {
	var b strings.Builder
	b.WriteString("<table>")
	for i := range kinds {
		fmt.Fprintf(&b, "<font color=%d><tr>", i)
	}
	b.WriteString(strings.Repeat("</br><tr>", times))
	return b.String()
}

// A column group is counted once, whatever the columns under it: the parser keeps the group open for
// every column in it — 600,000 columns made 600,006 nodes — where a group counted for each column refused
// the page at twice its nodes. A page of 100 columns is counted at the parser's 106, under a limit that
// a group a column does not stand under.
func TestAColumnGroupIsCountedOnce(t *testing.T) {
	data := []byte(theColumnPage(100))
	count, err := countPage(t.Context(), data, 150)
	require.NoError(t, err, "100 columns in one group: %d tokens, %d implied", count.tokens, count.rebuilt)
	doc, err := html.Parse(bytes.NewReader(data))
	require.NoError(t, err)
	made, _ := htmlBounds(doc)
	assert.Equal(t, 106, made)
	assert.Equal(t, made, count.tokens+count.rebuilt, "the group is the parser's one")
}

// The count asks the caller's context, as the parse does: a page of a hundred thousand tokens, counted
// under a context that has ended, answers the context's error and not the count.
func TestTheCountAsksTheCallersContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := countPage(ctx, []byte(strings.Repeat("<div>", 100_000)), maxTreeNodes)
	require.ErrorIs(t, err, context.Canceled)
}

// countTook is the time the count took over page(n), of its faster run of two: a preemption of one
// run is nobody's.
func countTook(t *testing.T, page func(n int) string, n int) time.Duration {
	t.Helper()
	run := func() time.Duration {
		data := []byte(page(n))
		started := time.Now()
		_, err := countPage(t.Context(), data, maxTreeNodes)
		require.NoError(t, err)
		return time.Since(started)
	}
	return min(run(), run())
}

// The count's lookups are no walk of the stack: a page of forty thousand unclosed divs took fifteen
// seconds while every token scanned the stack, and a thousand nested forms — where the model's stack is
// taller than the parser's, and no limit of its own refuses it — were counted in the same walk. What
// is pinned is the shape of the work, not the clock: a page eight times as long is counted in eight
// times the time — at most in three times that, twenty-four — and not in sixty-four times, as the walks
// grew; a slow machine slows both pages alike, under -race or not (a bound of two seconds on the divs
// was broken on the runner under -race at 2.13, 2027-01-02). Each page is counted twice and its faster
// run is taken, so a preemption of one run is nobody's, and no interval is bounded. On deeper pages
// than the seeded ones the count stays at or above the parser's: three thousand pages of up to six
// hundred tokens, those the parser refuses past its own limit aside.
func TestTheCountIsNoWalkOfTheStack(t *testing.T) {
	const eight = 8
	for _, c := range []struct {
		name  string
		page  func(n int) string
		big   int
		small int
	}{
		{"unclosed divs", func(n int) string { return strings.Repeat("<div>", n) }, 40_000, 40_000 / eight},
		{"nested forms", func(n int) string { return strings.Repeat("<form>", n) }, 8_000, 8_000 / eight},
	} {
		t.Run(c.name, func(t *testing.T) {
			big, small := countTook(t, c.page, c.big), countTook(t, c.page, c.small)
			t.Logf("%d tokens in %s, %d in %s: %2.1f times the work for %d times the page", c.big, big, c.small, small, float64(big)/float64(small), eight)
			assert.Lessf(t, big, 3*eight*small, "%d tokens took %s and %d took %s: the work grew %2.1f times for %d times the page, as a walk of the stack would", c.big, big, c.small, small, float64(big)/float64(small), eight)
		})
	}
	for seed := range 3_000 {
		r := rand.New(rand.NewPCG(uint64(seed), 7))
		toks := make([]string, 1+r.IntN(600))
		for i := range toks {
			toks[i] = soupPieces[r.IntN(len(soupPieces))]
		}
		data := []byte(strings.Join(toks, ""))
		count, err := countPage(t.Context(), data, maxTreeNodes)
		if err != nil {
			continue
		}
		doc, err := html.Parse(bytes.NewReader(data))
		if err != nil {
			continue
		}
		made, _ := htmlBounds(doc)
		assert.LessOrEqualf(t, made, count.tokens+count.rebuilt, "seed %d: the parser made %d nodes, the count allows %d", seed, made, count.tokens+count.rebuilt)
	}
}

// The real page stands under the count: the DOM Standard's tokens and its rebuilt elements are under the
// bound, as its 69,920 nodes are.
func TestTheRealPageStandsUnderTheCount(t *testing.T) {
	data := theRealPage(t)
	count, err := countPage(t.Context(), data, maxTreeNodes)
	require.NoError(t, err)
	t.Logf("the DOM Standard page: %d tokens that make a node, %d elements counted as rebuilt or implied", count.tokens, count.rebuilt)
	assert.LessOrEqual(t, count.tokens+count.rebuilt, maxTreeNodes)
}

// theChargingPage is a page that keeps kinds formatting elements open on the list and on the stack —
// nested — and then remakes one element times times: an emphas is closed by its paragraph's end tag,
// and the text after the tag remakes it. The remake is the emphas alone.
func theChargingPage(kinds, times int) string {
	var b strings.Builder
	for i := range kinds {
		fmt.Fprintf(&b, "<font size=%d>", i+1)
	}
	b.WriteString(strings.Repeat("<p><em>x</p>y</em>", times))
	return b.String()
}

// A remake counts the elements the parser clones — the off-stack suffix of the list — and not the open
// ancestors before it: forty open fonts under 25,000 remade emphas were charged as 1,000,034 nodes, and
// a page of 450 KB — 125,044 nodes by the parser — was refused. The small shape is counted at the
// parser's, and the page is read.
func TestARemakeCountsTheOffStackSuffixAlone(t *testing.T) {
	data := []byte(theChargingPage(40, 200))
	count, err := countPage(t.Context(), data, maxTreeNodes)
	require.NoError(t, err)
	doc, err := html.Parse(bytes.NewReader(data))
	require.NoError(t, err)
	made, _ := htmlBounds(doc)
	assert.LessOrEqual(t, made, count.tokens+count.rebuilt, "the count is not below the parser's %d", made)
	assert.LessOrEqual(t, count.tokens+count.rebuilt, made, "and the open fonts are not charged at every remake: %d nodes allowed", count.tokens+count.rebuilt)

	page := theChargingPage(40, 25_000)
	_, err = New(Options{}).Read(t.Context(), "x.html", "text/html", strings.NewReader(page), int64(len(page)))
	require.NoError(t, err, "forty open fonts under 25,000 remade emphas are read")
}

// aNeighbourAllocates makes the bytes the process has allocated grow by n, as a busy neighbour does: in
// chunks dropped as they are made, so nothing is held.
func aNeighbourAllocates(n uint64) {
	for ; n > 0; n -= min(n, 32<<20) {
		chunk := make([]byte, min(n, 32<<20))
		chunk[0] = 1
		runtime.KeepAlive(chunk)
	}
}

// fourTrees is what the reader once took as its last line: four trees at the bound, 320 bytes a node —
// 1.28 GB of allocation between two of the parser's reads. More than any page under the reader's bounds
// costs, and nothing of it the page's.
const fourTrees = 4 * uint64(maxTreeNodes) * 320

// A neighbour's allocation is never the page's measure. The page is bounded before its parse, by its own
// tokens and by the elements the parser would rebuild for it; what the process allocates meanwhile is
// nobody's here: between two of the parser's reads a neighbour allocates four trees at the bound — past
// what the reader once stopped the parse at — and the reads go on to the page's end. The reader asks the
// caller's context between its reads and nothing else.
func TestANeighbourSAllocationIsNotThePages(t *testing.T) {
	const page = "<p>a paragraph</p>\n"
	data := []byte(strings.Repeat(page, 5_000))

	p := newParseReader(t.Context(), data)
	buf, at := make([]byte, 4096), 0
	read := func(why string) {
		n, err := p.Read(buf)
		require.NoError(t, err, why)
		assert.Equal(t, data[at:at+n], buf[:n], "the page's next bytes, in their order")
		at += n
	}
	read("the parser's first read")
	aNeighbourAllocates(fourTrees)
	read("four trees at the bound beside it are the neighbour's, not the page's")
	aNeighbourAllocates(fourTrees)
	read("and again")

	whole, err := io.ReadAll(p)
	require.NoError(t, err, "the page is read to its end beside the neighbour")
	assert.Equal(t, data[at:], whole, "from where the three reads left it")
}

// A valid page under every bound is parsed whole beside a busy neighbour: a goroutine allocates tens of
// megabytes in a loop until the parse ends, and the parser answers the tree it answers with no neighbour —
// not the error of a page over its bound.
func TestAValidPageIsParsedBesideABusyNeighbour(t *testing.T) {
	data := []byte(strings.Repeat("<p>a paragraph</p>\n", 300_000))
	count, err := countPage(t.Context(), data, maxTreeNodes)
	require.NoError(t, err, "the page is under the bound by its count")
	require.LessOrEqual(t, count.tokens+count.rebuilt, maxTreeNodes, "and by its rebuilt elements")

	stop, done := make(chan struct{}), make(chan uint64)
	go func() {
		var spent uint64
		defer func() { done <- spent }()
		for {
			select {
			case <-stop:
				return
			default:
			}
			aNeighbourAllocates(32 << 20)
			spent += 32 << 20
		}
	}()
	doc, err := html.Parse(newParseReader(t.Context(), data))
	close(stop)
	spent := <-done
	require.NoError(t, err, "a valid page parsed beside a neighbour that allocated %d MB meanwhile", spent>>20)
	quiet, err := html.Parse(bytes.NewReader(data))
	require.NoError(t, err)
	got, _ := htmlBounds(doc)
	want, _ := htmlBounds(quiet)
	assert.Equal(t, want, got, "the tree is the page's own")
}

// soupPieces are the tokens a seeded page is made of: formatting tags, blocks and their end tags, the
// table's and the template's tags, SVG, text, a doctype.
var soupPieces = []string{
	"<b>", "</b>", "<i>", "</i>", "<u>", "</u>", "<s>", "</s>", "<em>", "</em>", "<font color=#1>", "<font color=#2>", "</font>",
	"<a href=x>", "<a href=y>", "</a>", "<nobr>", "</nobr>", "<code>", "</code>", "<b class=1>", "<b class=2>",
	"<p>", "</p>", "<div>", "</div>", "<span>", "</span>", "<ul>", "</ul>", "<li>", "<ol>", "<dl>", "<dt>", "<dd>",
	"<table>", "</table>", "<tr>", "</tr>", "<td>", "</td>", "<th>", "<tbody>", "<tfoot>", "<thead>", "<caption>", "</caption>", "<colgroup>", "<col>",
	"<select>", "</select>", "<option>", "<optgroup>", "<button>", "</button>", "<form>", "</form>", "<input>", "<hr>", "<br>", "</br>", "<img>", "<plaintext>",
	"<template>", "</template>", "<object>", "</object>", "<applet>", "</applet>", "<marquee>", "</marquee>",
	"<h1>", "</h1>", "<h2>", "</h2>", "<pre>", "</pre>", "<blockquote>", "</blockquote>", "<html>", "<head>", "<body>", "</body>", "</html>", "<frameset>",
	"<script>", "</script>", "<style>", "</style>", "<title>", "<svg>", "</svg>", "<math>", "<textarea>", "<rt>", "<rp>", "<ruby>", "<fieldset>", "<legend>",
	"x", " ", "\n", "<!--c-->", "<!doctype html>", "<b/>", "<p/>", "<div/>",
}

// A stack of slots takes its cut tops off at the cut, not lazily at the lookup: once the open elements
// have grown past a cut, a stale entry below their top reads as the new element's — of the special
// elements in an end tag's walk, of the blockers above a list item's, or of a run of SVG or MathML —
// and the tag closes what the parser does not, or leaves what it closes. Of 400,000 pages of ten to
// thirty tokens the two models' counts differ on 95, and the lazy drop is below the parser's on 13;
// the two shortest of those stand here: the parser made 19 and 20 nodes for them, the lazy drop
// allowed 17 for each (2027-01-02).
func TestAClosedElementLeavesTheStacksOfSlots(t *testing.T) {
	for _, page := range []string{
		"</span><h1><li><svg><input><th><em><svg><!--c--><em></i><li></svg><select><b class=2></u><i>",
		"<b/><dd><b/></marquee><h2></em><hr></h1><rt><b class=2></select><code><i></pre></table><p/><dd>x<tfoot>",
	} {
		data := []byte(page)
		count, err := countPage(t.Context(), data, maxTreeNodes)
		require.NoErrorf(t, err, "%s", page)
		doc, err := html.Parse(bytes.NewReader(data))
		require.NoErrorf(t, err, "%s", page)
		made, _ := htmlBounds(doc)
		assert.LessOrEqualf(t, made, count.tokens+count.rebuilt, "%s: the parser made %d nodes, the count allows %d", page, made, count.tokens+count.rebuilt)
	}
}

// The count is not below the parser's on seeded pages: 40,000 pages of at most sixty tokens, each from its
// own seed over soupPieces — a nest, a misnest, a table in a template, a select in SVG, a doctype or none —
// are read by the parser and by the pass, and the nodes the parser makes stand at or under the count. The
// count may count more than the parser makes, never fewer. A page below is the test's failure, with its
// tokens: a rule of the model's to follow.
func TestTheSeededPagesAreNotBelowTheParsers(t *testing.T) {
	for seed := range 40_000 {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		toks := make([]string, 1+r.IntN(60))
		for i := range toks {
			toks[i] = soupPieces[r.IntN(len(soupPieces))]
		}
		page := strings.Join(toks, "")
		data := []byte(page)
		count, err := countPage(t.Context(), data, maxTreeNodes)
		require.NoErrorf(t, err, "seed %d: %s", seed, page)
		doc, err := html.Parse(bytes.NewReader(data))
		require.NoErrorf(t, err, "seed %d: %s", seed, page)
		made, _ := htmlBounds(doc)
		assert.LessOrEqualf(t, made, count.tokens+count.rebuilt, "seed %d: the parser made %d nodes, the count allows %d: %s", seed, made, count.tokens+count.rebuilt, page)
	}
}
