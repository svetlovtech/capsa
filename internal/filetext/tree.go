package filetext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/metrics"

	"golang.org/x/net/html"
)

// A document's tree is bounded in depth and in nodes, a document's part and an HTML page alike: the tree
// is made from the bytes before the bound of the text cuts anything, and a small document names a huge
// tree — a part of 6 MB names 2,000,000 elements, at 340 bytes a node (2027-01-01).
const (
	// maxTreeDepth is the levels a tree may nest. The documents of the fixtures nest 16 at most — the DOM
	// Standard page, a navigation of four nested lists — and a walk that recurses a level holds 232 bytes
	// a level at most, the paragraph's: 256 levels are 59 KB of a stack that ends at 512 MB.
	maxTreeDepth = 256

	// maxTreeNodes is the nodes a tree may hold: an element in a document's part; an element, a text or
	// a comment in an HTML page. The DOM Standard page (2.7 MB) holds 69,920 and a node costs 120 to 270
	// bytes to make, so a tree at the bound is 320 MB allocated and about 130 MB held: what a small host
	// spares for one document. A sheet is a table to look at, and a cell with a value is two elements at
	// the least: a sheet of more than 500,000 of them is refused, not read.
	maxTreeNodes = 1_000_000
)

// An HTML node costs, allocated, at most nodeAlloc bytes on the shapes measured — the DOM Standard page
// 267, a page of links 263, a page of paragraphs 120 (2027-01-01) — and the tokenizer holds one token at
// a time in tokenAlloc times its bytes (a text of 20 MB in one token: 176 MB).
const (
	nodeAlloc  = 320
	tokenAlloc = 9

	// backstopAt is how many trees at the bound the process may allocate while one page is parsed before
	// the parse is stopped as over the bound. The page's own size is known before the parse — its tokens
	// and the elements it rebuilds are counted from its bytes — so the allocation is the host's last line
	// for a shape the count does not follow, at a level a neighbour does not reach inside one parse: it
	// would have to allocate 1.3 GB there to be taken for the page.
	backstopAt = 4
)

// ErrTreeBound is answered for a document whose tree is over one of the package's bounds: its depth or its
// count of nodes. Nothing of the document is read past it.
var ErrTreeBound = errors.New("the document's tree is over its bound")

// treeError names the bound a document's tree is over and what was measured of the tree. Got is 0 when the
// tree was stopped before it could be counted.
type treeError struct {
	// What is over the bound: "levels" or "nodes".
	what string
	got  int
	max  int
}

func (e *treeError) Error() string {
	if e.got == 0 {
		return fmt.Sprintf("the document's tree is over the bound of %d %s", e.max, e.what)
	}
	return fmt.Sprintf("the document's tree has %d %s, over the bound of %d %s", e.got, e.what, e.max, e.what)
}

func (e *treeError) Unwrap() error { return ErrTreeBound }

// htmlTokens is what a pass of the tokenizer alone finds of an HTML page: the tokens that make a node —
// a start tag, a text, a comment — and the longest of them. No node is made.
type htmlTokens struct {
	nodes   int
	longest uint64
}

// countHTML counts the tokens of a page that make a node and stops at limit, one over it: the parser
// rebuilds elements a page reopens, so the count is the least the tree holds, never its whole size.
func countHTML(data []byte, limit int) (htmlTokens, error) {
	var t htmlTokens
	tk := html.NewTokenizer(bytes.NewReader(data))
	for {
		switch tk.Next() {
		case html.ErrorToken:
			return t, nil
		case html.StartTagToken, html.SelfClosingTagToken, html.TextToken, html.CommentToken:
			t.nodes++
			t.longest = max(t.longest, uint64(len(tk.Raw())))
			if t.nodes > limit {
				return t, &treeError{what: "nodes", got: t.nodes, max: limit}
			}
		default:
			// An end tag and a doctype make no node.
		}
	}
}

// parseReader is the page as the HTML parser reads it. Between the parser's reads it asks the caller's
// context, and it stops the parser — by the error the parser answers as it is — when the process has
// allocated backstopAt trees at the bound, the page's longest token held beside each. A page is bounded
// before its parse (readHTML): its tokens and the elements it rebuilds are counted from its bytes, and
// the parse is what makes the nodes the count allowed. The count is a model of the parser's common
// shapes; a shape it does not follow can rebuild more — 492 KB of a page made 10,225,750 nodes that
// way (2026-01-01) — and the allocation is what stops that. It is the process's, so it is not the page's
// measure: a neighbour that allocates inside one read is counted with the page, and backstopAt is what
// keeps a neighbour's tree's budget from being taken for the page's.
type parseReader struct {
	// ask is the caller's context's Err.
	ask    func() error
	data   []byte
	at     int
	budget uint64
	start  uint64
	sample []metrics.Sample
}

// newParseReader makes the reader of a page for the parser.
func newParseReader(ctx context.Context, data []byte, longest uint64) *parseReader {
	p := &parseReader{ask: ctx.Err, data: data, budget: backstopAt * (uint64(maxTreeNodes)*nodeAlloc + longest*uint64(tokenAlloc)), sample: []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}}
	metrics.Read(p.sample)
	p.start = p.sample[0].Value.Uint64()
	return p
}

func (p *parseReader) Read(b []byte) (int, error) {
	if err := p.ask(); err != nil {
		return 0, fmt.Errorf("the document was not read: %w", err)
	}
	metrics.Read(p.sample)
	if p.sample[0].Value.Uint64()-p.start > p.budget {
		return 0, &treeError{what: "nodes", max: maxTreeNodes}
	}
	n := copy(b, p.data[p.at:])
	p.at += n
	if n == 0 && len(b) > 0 {
		return 0, io.EOF
	}
	return n, nil
}

// htmlBounds is the count of an HTML tree's nodes and its depth — the root's children are the first
// level — by a walk that keeps its own stack: it is asked before any walk that recurses.
func htmlBounds(root *html.Node) (nodes, depth int) {
	type level struct {
		next  *html.Node
		depth int
	}
	st := []level{{next: root}}
	for len(st) > 0 {
		top := &st[len(st)-1]
		n := top.next
		if n == nil {
			st = st[:len(st)-1]
			continue
		}
		top.next = n.NextSibling
		nodes++
		depth = max(depth, top.depth)
		if n.FirstChild != nil {
			st = append(st, level{next: n.FirstChild, depth: top.depth + 1})
		}
	}
	return nodes, depth
}
