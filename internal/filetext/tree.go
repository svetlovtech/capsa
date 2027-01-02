package filetext

import (
	"context"
	"errors"
	"fmt"
	"io"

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
	//
	// For an HTML page the bound is asked of the page's own count before its parse (countPage,
	// htmllist.go): its tokens that make a node and the elements the parser would make for none — the
	// ones it remakes and the ones it implies. A page whose count is over the bound is refused before a
	// node is made, and the tree that stands after the parse is measured against the bound again.
	maxTreeNodes = 1_000_000
)

// ErrTreeBound is answered for a document whose tree is over one of the package's bounds — its depth or
// its count of nodes — and for nothing else. An HTML page is judged by its own bytes: by the count of its
// tokens and of the elements the parser would remake and imply, before its parse, and by the tree that
// stands, after it. Nothing of the process — what it allocates, what it carries — is a page's measure,
// and the same page answers the same on a busy server as on an idle one. Nothing of the document is read
// past the bound.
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

// parseReader is the page as the HTML parser reads it. Between the parser's reads it asks the caller's
// context, and nothing of the process is its measure: the page's bounds are decided by its own bytes
// before the parse (readHTML), and the tree that stands is measured after it.
type parseReader struct {
	// ask is the caller's context's Err.
	ask  func() error
	data []byte
	at   int
}

// newParseReader makes the reader of a page for the parser.
func newParseReader(ctx context.Context, data []byte) *parseReader {
	return &parseReader{ask: ctx.Err, data: data}
}

func (p *parseReader) Read(b []byte) (int, error) {
	if err := p.ask(); err != nil {
		return 0, fmt.Errorf("the document was not read: %w", err)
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
