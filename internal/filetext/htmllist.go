package filetext

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A pass of the tokenizer models the two lists the parser keeps beside the tree — the open elements and
// the active formatting elements — and counts the elements the parser makes for no token of its own:
// before a text or an element that is not a block the parser remakes every formatting element the page
// left open and has since closed; at the end tag of a formatting element its adoption agency remakes it
// once for each block above it, and every formatting element between; and the document and its html, head
// and body, a table's body, row and column group are made where no token names them. Each is a node no
// count of tokens sees, and the remake is the one work of a page that grows with the page's shape and
// not with its size: half a megabyte of reopened elements made ten millions of nodes (2027-01-01).
//
// The model follows the parser's rules for where an element is pushed, where it is popped and in what
// scope, where the list is cleared to its marker, and the Noah's Ark clause of three alike. Its state is
// the parser's, and a remake counts what the parser clones — the elements off the stack —; the margin
// the count has is in the elements made for no token: a body for every row, and a run of the agency for
// every special element and every formatting element between. On pages of ordinary tags the count is
// not below the parser's (TestTheSeededPagesAreNotBelowTheParsers). On long pages of shuffled tags — a
// table in a caption in a template, formatting under a column group — it can be below by a few nodes in
// some hundreds: of 300,000 pages of at most 120 tokens 64 are below the parser, by at most 33 nodes on
// a page, in the worst case by 1.97 times (2027-01-02); the whole tail after the marker, once counted for
// a remake, was below on 54 of them — the open ancestors charged again made the model no truer. The tree
// that stands is measured exactly before any walk (readHTML); what the count misses is held for the
// length of one parse.
type htmlList struct {
	// oe is the open elements, the top last.
	oe []atom.Atom
	// afe is the active formatting elements.
	afe []afeItem
	// rebuilt is what the model has counted as remade.
	rebuilt int
	// implied is the elements the parser makes for no token: the document and its html, head and body
	// (four, the most a page's own tokens for them add up to with them), and the table's body and row it
	// makes for a cell or a row that comes without one.
	implied int
	// templates is, for each template open on the stack, the mode its rules left the parser in: fresh
	// (templateFresh), where a table's tag sets a table's mode for it and nothing is made before the tag;
	// the body's (templateBody), set by a token of another kind, where a table's tag is ignored; and a
	// table's (templateTable), from the first table tag or from the close of a table's element, where the
	// table makes a body and a row as under a table.
	templates []uint8
	// foreignRun is, for each element on the stack, whether it is in SVG or MathML: a foreign element
	// ends no scope of the body's, and the body's end tags do not close it.
	foreignRun []bool
	// quirks is the document's mode when no doctype opens it: there a table does not close a paragraph.
	// The model takes a page for quirky only when no doctype came before its first tag: where one came,
	// it leaves the paragraph to be closed, which counts more.
	quirks  bool
	doctype bool
	// slots is, for each tag and namespace — HTML, or foreign, in SVG or MathML —, the slots of its
	// elements on the stack, the top last; special and blockers are the slots of the special elements —
	// the second, of those that are not an address, a div or a paragraph —; runStarts is the lowest slot
	// of each foreign run. A cut takes the cut slots off their key's slots, and the three stacks of
	// their tops, at once: each element is noted once and taken off once, and no stale entry stays to
	// read as a new element's. A lookup is no walk of the stack: on forty thousand unclosed divs the
	// walks took fifteen seconds (2027-01-02).
	slots                        map[int][]int
	special, blockers, runStarts []int
	// keys is, for each slot, its key in slots: a cut takes the cut slots off their key's slots at once.
	keys []int
}

// The modes of a template's rules.
const (
	templateFresh uint8 = iota
	templateInBody
	templateInTable
)

// afeItem is an element of the list of active formatting elements, or the marker the parser puts there
// at a cell, a caption, an applet, a marquee, an object and a template. An element is on the stack while
// its on is under the stack's length: the stack is only ever taken off its top.
type afeItem struct {
	tag  atom.Atom
	mark bool
	// key is the tag's attributes: what the Noah's Ark clause counts by.
	key string
	on  int
}

// formattingTags are the elements the parser keeps on the list of active formatting elements.
var formattingTags = map[atom.Atom]bool{
	atom.A: true, atom.B: true, atom.Big: true, atom.Code: true, atom.Em: true, atom.Font: true, atom.I: true,
	atom.Nobr: true, atom.S: true, atom.Small: true, atom.Strike: true, atom.Strong: true, atom.Tt: true,
	atom.U: true,
}

// voidTags make no element to close: the parser pushes one and pops it at once.
var voidTags = map[atom.Atom]bool{
	atom.Area: true, atom.Base: true, atom.Basefont: true, atom.Bgsound: true, atom.Br: true, atom.Col: true,
	atom.Embed: true, atom.Frame: true, atom.Hr: true, atom.Img: true, atom.Input: true, atom.Keygen: true,
	atom.Link: true, atom.Meta: true, atom.Param: true, atom.Source: true, atom.Track: true, atom.Wbr: true,
}

// blockTags are the start tags the parser inserts without remaking the open formatting elements. A text
// and every other start tag remake first, each after what it closes.
var blockTags = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Center: true,
	atom.Details: true, atom.Dialog: true, atom.Dir: true, atom.Div: true, atom.Dl: true, atom.Fieldset: true,
	atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Header: true, atom.Hgroup: true,
	atom.Main: true, atom.Menu: true, atom.Nav: true, atom.Ol: true, atom.P: true, atom.Section: true,
	atom.Summary: true, atom.Ul: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Pre: true, atom.Listing: true, atom.Form: true, atom.Li: true, atom.Dd: true, atom.Dt: true,
	atom.Plaintext: true, atom.Table: true, atom.Hr: true, atom.Iframe: true, atom.Noembed: true,
	atom.Textarea: true, atom.Param: true, atom.Source: true, atom.Track: true, atom.Frameset: true,
	atom.Rb: true, atom.Rp: true, atom.Rt: true, atom.Rtc: true,
	atom.Head: true, atom.Base: true, atom.Basefont: true, atom.Bgsound: true, atom.Link: true,
	atom.Meta: true, atom.Noframes: true, atom.Script: true, atom.Style: true, atom.Template: true,
	atom.Title: true, atom.Noscript: true,
}

// closesPTags are the start tags that close an open paragraph first.
var closesPTags = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Center: true,
	atom.Details: true, atom.Dialog: true, atom.Dir: true, atom.Div: true, atom.Dl: true,
	atom.Fieldset: true, atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Header: true,
	atom.Hgroup: true, atom.Main: true, atom.Menu: true, atom.Nav: true, atom.Ol: true, atom.Section: true,
	atom.Summary: true, atom.Ul: true,
	atom.P: true, atom.Pre: true, atom.Listing: true, atom.Plaintext: true, atom.Form: true, atom.Hr: true,
	atom.Xmp: true, atom.Table: true, atom.Li: true, atom.Dd: true, atom.Dt: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
}

// markerTags are the elements at which the parser puts a marker on the list, and whose end clears the
// list to it. A cell and a caption get theirs only where the table's rules insert them.
var markerTags = map[atom.Atom]bool{
	atom.Applet: true, atom.Marquee: true, atom.Object: true, atom.Template: true, atom.Td: true,
	atom.Th: true, atom.Caption: true,
}

// tableTags are the tags the table's insertion modes answer.
var tableTags = map[atom.Atom]bool{
	atom.Caption: true, atom.Col: true, atom.Colgroup: true, atom.Tbody: true, atom.Tfoot: true,
	atom.Thead: true, atom.Tr: true, atom.Td: true, atom.Th: true,
}

// off is the stack slot of a formatting element that is off the stack for good: the stack may grow past
// the slot it had, and the element is not back on it.
const off = int(^uint(0) >> 1)

// specialTags are the parser's special elements — the adoption agency runs once for each one a
// formatting element has above it on the stack — with SVG's and MathML's, that are so in their namespace.
var specialTags = map[atom.Atom]bool{
	atom.Address: true, atom.Applet: true, atom.Area: true, atom.Article: true, atom.Aside: true,
	atom.Base: true, atom.Basefont: true, atom.Bgsound: true, atom.Blockquote: true, atom.Body: true,
	atom.Br: true, atom.Button: true, atom.Caption: true, atom.Center: true, atom.Col: true,
	atom.Colgroup: true, atom.Dd: true, atom.Details: true, atom.Dialog: true, atom.Dir: true,
	atom.Div: true, atom.Dl: true, atom.Dt: true, atom.Embed: true, atom.Fieldset: true,
	atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Form: true, atom.Frame: true,
	atom.Frameset: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true,
	atom.H6: true, atom.Head: true, atom.Header: true, atom.Hgroup: true, atom.Hr: true, atom.Html: true,
	atom.Iframe: true, atom.Img: true, atom.Input: true, atom.Keygen: true, atom.Li: true,
	atom.Link: true, atom.Listing: true, atom.Main: true, atom.Marquee: true, atom.Menu: true,
	atom.Meta: true, atom.Nav: true, atom.Noembed: true, atom.Noframes: true, atom.Noscript: true,
	atom.Object: true, atom.Ol: true, atom.P: true, atom.Param: true, atom.Plaintext: true,
	atom.Pre: true, atom.Script: true, atom.Section: true, atom.Select: true, atom.Source: true,
	atom.Style: true, atom.Summary: true, atom.Table: true, atom.Tbody: true, atom.Td: true,
	atom.Template: true, atom.Textarea: true, atom.Tfoot: true, atom.Th: true, atom.Thead: true,
	atom.Title: true, atom.Tr: true, atom.Track: true, atom.Ul: true, atom.Wbr: true, atom.Xmp: true,
	atom.Desc: true, atom.Foreignobject: true, atom.Mi: true, atom.Mo: true, atom.Mn: true,
	atom.Ms: true, atom.Mtext: true, atom.AnnotationXml: true,
}

// scopeStops are the elements that end the scope in which an end tag looks for its element: a formatting
// element under one of them is out of the scope of its end tag, and the adoption agency leaves it.
var scopeStops = []atom.Atom{atom.Applet, atom.Caption, atom.Html, atom.Table, atom.Td, atom.Th, atom.Marquee, atom.Object, atom.Template, atom.Select}

// breakoutTags are the start tags that take the parser out of SVG or MathML: the foreign elements above
// the root go off the stack, and the tag is handled as HTML.
var breakoutTags = map[atom.Atom]bool{
	atom.B: true, atom.Big: true, atom.Blockquote: true, atom.Body: true, atom.Br: true, atom.Center: true,
	atom.Code: true, atom.Dd: true, atom.Div: true, atom.Dl: true, atom.Dt: true, atom.Em: true,
	atom.Embed: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true,
	atom.H6: true, atom.Head: true, atom.Hr: true, atom.I: true, atom.Img: true, atom.Li: true,
	atom.Listing: true, atom.Menu: true, atom.Meta: true, atom.Nobr: true, atom.Ol: true, atom.P: true,
	atom.Pre: true, atom.Ruby: true, atom.S: true, atom.Small: true, atom.Span: true, atom.Strong: true,
	atom.Strike: true, atom.Sub: true, atom.Sup: true, atom.Table: true, atom.Tt: true, atom.U: true,
	atom.Ul: true, atom.Var: true,
}

// headTags are the start tags the body's rules hand to the head's: they change no mode.
var headTags = map[atom.Atom]bool{
	atom.Base: true, atom.Basefont: true, atom.Bgsound: true, atom.Link: true, atom.Meta: true,
	atom.Noframes: true, atom.Script: true, atom.Style: true, atom.Template: true, atom.Title: true,
}

// headingTags are the headings: an end tag of one closes whichever is open, and a start tag of one closes
// the heading that is the current node.
var headingTags = map[atom.Atom]bool{
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
}

// blockEndTags are the elements whose end tag takes the stack down to them when they are in the scope of
// the end tag, whatever stands above them that does not end the scope.
var blockEndTags = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Button: true,
	atom.Center: true, atom.Details: true, atom.Dialog: true, atom.Dir: true, atom.Div: true,
	atom.Dl: true, atom.Fieldset: true, atom.Figcaption: true, atom.Figure: true, atom.Footer: true,
	atom.Header: true, atom.Hgroup: true, atom.Listing: true, atom.Main: true, atom.Menu: true,
	atom.Nav: true, atom.Ol: true, atom.Pre: true, atom.Section: true, atom.Select: true,
	atom.Summary: true, atom.Ul: true,
}

// rawTextTags are the start tags after which the tokenizer reads text to the matching end tag — except
// inside SVG or MathML, where the parser keeps it tokenizing and the content makes elements.
var rawTextTags = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Title: true, atom.Textarea: true, atom.Xmp: true,
	atom.Iframe: true, atom.Noembed: true, atom.Noframes: true, atom.Plaintext: true, atom.Noscript: true,
}

// cut takes the stack of open elements down to n, and puts every formatting element at or above n off
// the stack for good.
func (l *htmlList) cut(n int) {
	for _, at := range l.oe[n:] {
		if at == atom.Template && len(l.templates) > 0 {
			l.templates = l.templates[:len(l.templates)-1]
		}
	}
	for i := n; i < len(l.oe); i++ {
		// The slot is the top of its key's slots: pushed last of them.
		k := l.keys[i]
		l.slots[k] = l.slots[k][:len(l.slots[k])-1]
	}
	l.oe, l.foreignRun, l.keys = l.oe[:n], l.foreignRun[:n], l.keys[:n]
	// The three stacks are in the slots' order: the cut slots are their tops. A lazy drop at a lookup
	// would let a stale entry below a regrown stack read as the new element's (seeds 2172, 29352, 31668
	// of the seeded pages, 2027-01-02).
	l.special, l.blockers, l.runStarts = offTheStack(l.special, n), offTheStack(l.blockers, n), offTheStack(l.runStarts, n)
	for i := range l.afe {
		if !l.afe[i].mark && l.afe[i].on >= n {
			l.afe[i].on = off
		}
	}
}

// key is the slots' key of a tag in its namespace: HTML, or foreign.
func key(tag atom.Atom, foreign bool) int {
	if foreign {
		return int(tag)*2 + 1
	}
	return int(tag) * 2
}

// offTheStack takes the slots at or above n off a stack of slots and answers the rest: the stacks are
// in the slots' order, so the cut slots are their tops, each noted once and taken off once.
func offTheStack(s []int, n int) []int {
	for len(s) > 0 && s[len(s)-1] >= n {
		s = s[:len(s)-1]
	}
	return s
}

// topOf is the top of a stack of slots, or -1.
func topOf(s []int) int {
	if len(s) == 0 {
		return -1
	}
	return s[len(s)-1]
}

// top is the topmost slot of the tag in its namespace, or -1.
func (l *htmlList) top(tag atom.Atom, foreign bool) int {
	return topOf(l.slots[key(tag, foreign)])
}

// topAny is the topmost slot of the tag in either namespace, or -1.
func (l *htmlList) topAny(tag atom.Atom) int {
	return max(l.top(tag, false), l.top(tag, true))
}

// topOfTags is the topmost slot of the tags in either namespace, or -1.
func (l *htmlList) topOfTags(tags ...atom.Atom) int {
	t := -1
	for _, tag := range tags {
		t = max(t, l.topAny(tag))
	}
	return t
}

// topOfStops is the topmost slot of an HTML element among the stops — a foreign one ends no scope —,
// or -1.
func (l *htmlList) topOfStops(stops []atom.Atom) int {
	t := -1
	for _, stop := range stops {
		t = max(t, l.top(stop, false))
	}
	return t
}

// above is the topmost slot of a tag, in either namespace, or -1.
func (l *htmlList) above(tag atom.Atom) int {
	return l.topAny(tag)
}

// topmost is the slot of the topmost of the tags, in either namespace, or -1.
func (l *htmlList) topmost(tags ...atom.Atom) int {
	return l.topOfTags(tags...)
}

// popTo takes the stack of open elements down to and including the topmost of the tags; it says whether
// there was one. The formatting elements the page left open stay on the list, off the stack, to be rebuilt.
func (l *htmlList) popTo(tags ...atom.Atom) bool {
	if i := l.topOfTags(tags...); i >= 0 {
		l.cut(i)
		return true
	}
	return false
}

// popCell closes a cell or a caption: the elements down to and including the topmost cell or caption above
// the top table or template go off the stack, and the list is cleared to its marker. With none, nothing
// moves.
func (l *htmlList) popCell() {
	if c := l.topOfTags(atom.Td, atom.Th, atom.Caption); c > l.topOfTags(atom.Table, atom.Template) {
		l.cut(c)
		l.clearToMarker()
	}
}

// foreign is the slot of the lowest SVG or MathML root of the foreign run the stack's top is in — where
// a start tag is inserted as a foreign element and one of breakoutTags takes the parser out first, the
// whole run with it — or -1: the top is of HTML, or an integration point, where the HTML rules hold.
func (l *htmlList) foreign() int {
	top := len(l.oe) - 1
	if top < 0 || !l.foreignRun[top] {
		return -1
	}
	switch l.oe[top] {
	case atom.Foreignobject, atom.Desc, atom.Title, atom.AnnotationXml, atom.Mi, atom.Mo, atom.Mn, atom.Ms, atom.Mtext:
		// An integration point: the HTML rules hold inside it.
		return -1
	default:
		// Foreign content: the top's run began at the topmost live run start.
	}
	return max(topOf(l.runStarts), 0)
}

// The ends of the scopes an end tag or a start tag's close looks for its element in: the default one, and
// the button's, the list item's and the table's, each named for what it adds to the default or leaves out.
var (
	buttonStops   = append(slices.Clone(scopeStops), atom.Button)
	listItemStops = append(slices.Clone(scopeStops), atom.Ol, atom.Ul)
	tableStops    = []atom.Atom{atom.Html, atom.Table, atom.Template}
)

// clearToMarker takes the list of active formatting elements off up to and including its last marker;
// with no marker, the whole list goes.
func (l *htmlList) clearToMarker() {
	for i, it := range slices.Backward(l.afe) {
		if it.mark {
			l.afe = l.afe[:i]
			return
		}
	}
	l.afe = l.afe[:0]
}

// reconstruct is what the parser does before it inserts a text or an element that is not a block: when
// the last of the active formatting elements is off the stack, every element after the list's last
// marker is remade and is back on the stack.
func (l *htmlList) reconstruct() {
	n := len(l.afe)
	if n == 0 {
		return
	}
	if last := l.afe[n-1]; last.mark || last.on < len(l.oe) {
		return
	}
	// Down from the top while the elements are off the stack: the first still open, or the marker, ends it.
	i := n - 1
	for i > 0 && !l.afe[i].mark && l.afe[i-1].on >= len(l.oe) {
		i--
	}
	// The count is the suffix the parser clones — the elements off the stack — and not the open ones
	// before it: charged as the whole tail after the marker, forty open fonts under 25,000 remade
	// emphas refused a page of 125,044 nodes at 1,000,034 (2027-01-02).
	l.rebuilt += n - i
	for ; i < n; i++ {
		l.afe[i].on = len(l.oe)
		l.push(l.afe[i].tag, false)
	}
}

// addFormatting puts a formatting element on the list as the parser does: three alike — of one tag and
// one set of attributes — stay after a marker, and the oldest go when the fourth comes (the Noah's Ark
// clause).
func (l *htmlList) addFormatting(tag atom.Atom, key string) {
	alike := 0
	for i := len(l.afe) - 1; i >= 0 && !l.afe[i].mark; i-- {
		if it := l.afe[i]; it.tag == tag && it.key == key {
			alike++
			if alike >= 3 {
				l.afe = append(l.afe[:i], l.afe[i+1:]...)
			}
		}
	}
	l.afe = append(l.afe, afeItem{tag: tag, key: key, on: len(l.oe) - 1})
}

// scopeEndAbove says whether an HTML element that ends the body's scope stands above the slot.
func (l *htmlList) scopeEndAbove(slot int) bool {
	return l.topOfStops(scopeStops) > slot
}

// between is the count of formatting elements on the list whose slots are from a up to b, none of it.
func (l *htmlList) between(a, b int) int {
	n := 0
	for _, it := range l.afe {
		if !it.mark && it.on >= a && it.on < b {
			n++
		}
	}
	return n
}

// endFormatting is what the parser's adoption agency does to the end tag of a formatting element — the
// last of the tag after the list's last marker:
//
//   - Off the stack, it leaves the list, and nothing else moves.
//   - On the stack under the end of a scope — a table, a cell, a caption, an applet, a marquee, an
//     object, a template —, the parser leaves the list and the stack as they are.
//   - On the stack with no special element above it, the stack goes down to it and it alone leaves the
//     list: the formatting elements opened after it stay on the list, off the stack, to be rebuilt.
//   - With special elements above it, the agency runs once for each of the first eight. A run remakes
//     the element, and the first remakes every formatting element between it and the block the run is
//     for: each a node no token names. Under eight, the last run ends with the stack down to the last
//     block and the element gone from the list; at eight the remake stays, on the list and on the stack
//     above the eighth block.
//
// With no element of the tag on the list, the tag is any other end tag: the stack goes down to its element.
func (l *htmlList) endFormatting(tag atom.Atom) {
	for i := len(l.afe) - 1; i >= 0; i-- {
		it := l.afe[i]
		if it.mark {
			break
		}
		if it.tag != tag {
			continue
		}
		if it.on >= len(l.oe) {
			l.afe = append(l.afe[:i], l.afe[i+1:]...)
			return
		}
		if l.scopeEndAbove(it.on) {
			return
		}
		runs, remade, last := 0, 0, it.on
		for j, at := range l.oe[it.on+1:] {
			if !specialTags[at] {
				continue
			}
			runs++
			remade += l.between(last+1, len(l.oe))
			last = it.on + 1 + j
			if runs == 8 {
				break
			}
		}
		l.rebuilt += runs + remade
		if runs >= 8 {
			l.afe[i].on = last + 1
			return
		}
		if runs > 0 {
			l.cut(last + 1)
		} else {
			l.cut(it.on)
		}
		l.afe = append(l.afe[:i], l.afe[i+1:]...)
		return
	}
	l.endOther(tag)
}

// inScopeOf says whether an element of the tag is open with no end of a scope above it.
func (l *htmlList) inScopeOf(tag atom.Atom) bool {
	t := l.top(tag, false)
	return t >= 0 && t >= l.topOfStops(scopeStops)
}

// popScoped takes the stack of open elements down to and including the topmost of the tags that has no
// end of the scope above it — stops are the scope's ends; it says whether there was one.
func (l *htmlList) popScoped(stops []atom.Atom, tags ...atom.Atom) bool {
	// An element that is both the tag and a stop is found first, as the walk from the top read it.
	if t := l.topOfTags(tags...); t >= 0 && t >= l.topOfStops(stops) {
		l.cut(t)
		return true
	}
	return false
}

// endOther is any other end tag: the stack goes down to the topmost element of the tag when no special
// element stands above it — the parser's walk stops at a special element and ignores the tag — and it says
// whether there was one.
func (l *htmlList) endOther(tag atom.Atom) {
	if t := l.top(tag, false); t >= 0 && t >= topOf(l.special) {
		l.cut(t)
	}
}

// endMarker is an end tag of an element that put a marker on the list: with the element in the scope of
// its end tag, the stack goes down to it and the list is cleared to its marker; under the end of the
// scope — a table above it — the parser ignores the tag, and so does the model.
func (l *htmlList) endMarker(tag atom.Atom) {
	if l.popScoped(scopeStops, tag) {
		l.clearToMarker()
	}
}

// tableRoot is the slot of the table the table's insertion modes hold for — inside a template, of the
// template, where they hold with it for the table — or -1 where they hold for none.
func (l *htmlList) tableRoot() int {
	return l.topOfTags(atom.Table, atom.Template)
}

// tableTag is a start tag of the table's insertion modes: the elements above the table go off the
// stack, a cell's close clearing the list to its marker; a row is made under an implied body, and a
// cell made in a row puts a marker on the list; a column gets its group. Inside a template a body and a
// row are implied as under a table. With no table and no template open the parser ignores the tag.
func (l *htmlList) tableTag(tag atom.Atom) {
	if l.tableRoot() < 0 {
		return
	}
	l.popCell()
	if t := l.tableRoot(); t < 0 {
		return
	}
	t := l.tableRoot()
	// What the parser makes before the element: in "in table" a row gets a body (one element) and a cell
	// a body and a row (two); in "in table body" a cell gets a row; in a row nothing — the cell's close
	// leaves the row on top, and an element that is neither a row nor a body keeps the table's mode.
	top := l.oe[len(l.oe)-1]
	inBody := top == atom.Tbody || top == atom.Thead || top == atom.Tfoot
	inRow := top == atom.Tr
	if l.oe[t] == atom.Template {
		// Inside a template the table's modes hold only while its rules take a table's tag as the
		// table's: a token of another kind has set the body's mode for it, and the tag is ignored.
		mode := templateInTable
		if len(l.templates) > 0 {
			mode = l.templates[len(l.templates)-1]
		}
		if mode == templateInBody {
			return
		}
		if mode == templateFresh && top == atom.Template {
			switch tag {
			case atom.Tr, atom.Td, atom.Th, atom.Tbody, atom.Tfoot, atom.Thead:
				// The template's rules set the mode for the tag — a row's, a cell's or a body's — and
				// the table makes no body and no row before it.
				inBody, inRow = true, tag == atom.Td || tag == atom.Th
			default:
				// A caption, a column group or a column: as under a table.
			}
		}
		if len(l.templates) > 0 {
			l.templates[len(l.templates)-1] = templateInTable
		}
	}
	// A column goes into the group that is open: the group's rules answer a column alone, and the group
	// stays open under it; every other tag of the table's modes closes the group first.
	if tag == atom.Col && l.onTop(atom.Colgroup) {
		return
	}
	l.cut(t + 1)
	switch tag {
	case atom.Tr:
		if !inBody {
			l.implied++
		}
		l.push(atom.Tbody, false)
		l.push(atom.Tr, false)
	case atom.Td, atom.Th:
		if !inRow {
			l.implied++
		}
		if !inRow && !inBody {
			l.implied++
		}
		l.push(tag, false)
		// A cell puts a marker on the list in every mode it is made in.
		l.afe = append(l.afe, afeItem{mark: true})
	case atom.Caption:
		l.push(tag, false)
		l.afe = append(l.afe, afeItem{mark: true})
	case atom.Col:
		// The parser makes a column group for a column that comes without one; a column under an open
		// group stays in it, as above.
		l.implied++
		l.push(atom.Colgroup, false)
	default:
		if !voidTags[tag] {
			l.push(tag, false)
		}
	}
}

// tableMode is the element the table's modes are in — a caption, a column group, a cell, a row, a body —
// above the innermost table, or the template, they hold for: the topmost of them, or -1 at the table itself.
func (l *htmlList) tableMode() int {
	m := l.topmost(atom.Caption, atom.Colgroup, atom.Td, atom.Th, atom.Tr, atom.Tbody, atom.Tfoot, atom.Thead)
	if m < l.tableRoot() {
		return -1
	}
	return m
}

// endTableTag is an end tag of the table's parts, by the mode above the table: in a caption it is ignored;
// in a column group it closes the group; in a cell, a row or a body it closes the cell, and then the row
// for the tag of a row, and the body for the tag of a body. A caption's, a column's and a column group's
// end tag close no cell.
func (l *htmlList) endTableTag(tag atom.Atom) {
	if m := l.tableMode(); m >= 0 {
		switch l.oe[m] {
		case atom.Caption:
			// The caption's rules answer its own end tag and the table's alone.
			return
		case atom.Colgroup:
			l.cut(m)
			return
		default:
			// A cell, a row or a body.
		}
	}
	switch tag {
	case atom.Col, atom.Colgroup:
		// Ignored in a cell, a row, a body and at the table.
	default:
		l.popCell()
		switch tag {
		case atom.Tr:
			l.popScoped(tableStops, atom.Tr)
		case atom.Tbody, atom.Tfoot, atom.Thead:
			l.popScoped(tableStops, atom.Tbody, atom.Tfoot, atom.Thead)
		default:
			// A cell's own end tag closed the cell and nothing more moves.
		}
	}
}

// closeColumnGroup closes a column group that is the table's mode: the group's rules answer anything but
// a column, a template and its own end tag by closing it, and a text by keeping its leading whitespace
// and closing it for the rest.
func (l *htmlList) closeColumnGroup(text []byte) {
	if m := l.tableMode(); m >= 0 && l.oe[m] == atom.Colgroup {
		if text != nil && strings.TrimLeft(string(text), " \t\n\f\r") == "" {
			return
		}
		l.cut(m)
	}
}

// inTableScope says whether an element of the tag is open inside the table's scope: no template and no
// table above it but itself.
func (l *htmlList) inTableScope(tag atom.Atom) bool {
	t := l.top(tag, false)
	return t >= 0 && t >= l.topOfStops(tableStops)
}

// tableRulesHold says whether the table's rules are the parser's: a table is open, or a template is and
// its rules are in a table's mode.
func (l *htmlList) tableRulesHold() bool {
	t := l.tableRoot()
	if t < 0 {
		return false
	}
	if l.oe[t] == atom.Table {
		return true
	}
	return len(l.templates) > 0 && l.templates[len(l.templates)-1] == templateInTable
}

// token is one token of the page, and answers the tag of a start tag — 0 for any other token.
func (l *htmlList) token(tk *html.Tokenizer, typ html.TokenType) atom.Atom {
	var started atom.Atom
	switch typ {
	case html.ErrorToken, html.CommentToken, html.DoctypeToken:
		// Counted among the tokens that make a node, or made nothing of here.
	case html.TextToken:
		l.closeColumnGroup(tk.Raw())
		l.reconstruct()
	case html.StartTagToken, html.SelfClosingTagToken:
		tag, attrs := tagOf(tk)
		if tag == atom.Image {
			tag = atom.Img
		}
		started = tag
		if f := l.foreign(); f >= 0 {
			if !breakoutTags[tag] && (tag != atom.Font || !fontAttribute(attrs)) {
				// A foreign element: no rule of the body touches it, and it closes by its own end tag.
				l.push(tag, true)
				if typ == html.SelfClosingTagToken {
					l.cut(len(l.oe) - 1)
				}
				return started
			}
			l.cut(f)
		}
		if tableTags[tag] {
			l.tableTag(tag)
			return started
		}
		l.closeColumnGroup(nil)
		if !headTags[tag] {
			l.templateBody()
		}
		switch tag {
		case atom.Html, atom.Head, atom.Body, atom.Frameset:
			// The first three are merged into the document's own; a frameset is taken only while the page
			// may still be one, and nothing is inserted under one to be rebuilt: the model keeps the stack.
			return started
		case atom.Table:
			if l.inTemplateTable() {
				// Inside a template whose rules are in a table's mode the tag finds no table to close, and
				// the parser ignores it.
				return started
			}
			if !l.quirks {
				l.popScoped(buttonStops, atom.P)
			}
			if m := l.tableMode(); m >= 0 && !l.foreignRun[m] && (l.oe[m] == atom.Caption || l.oe[m] == atom.Td || l.oe[m] == atom.Th) {
				// Inside a caption or a cell the body's rules hold: the table goes in there, and the
				// table's modes hold for it from its own tag.
				l.push(tag, false)
				return started
			}
			if l.above(atom.Table) >= 0 {
				// A table inside a table: the cells and the bodies above it go first, then the table.
				l.popCell()
				l.popScoped(tableStops, atom.Tbody, atom.Tfoot, atom.Thead)
				l.popTo(atom.Table)
			}
			l.push(tag, false)
			return started
		case atom.Col:
			// Outside a table the parser ignores the tag.
			return started
		default:
			// An element of the body: what follows.
		}
		// What the tag closes first, as the body's rules have it.
		if closesPTags[tag] {
			l.popScoped(buttonStops, atom.P)
		}
		switch tag {
		case atom.Li:
			l.popKind(atom.Li)
			l.popScoped(buttonStops, atom.P)
		case atom.Dd, atom.Dt:
			l.popKind(atom.Dd, atom.Dt)
			l.popScoped(buttonStops, atom.P)
		case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
			if len(l.oe) > 0 && headingTags[l.oe[len(l.oe)-1]] {
				l.cut(len(l.oe) - 1)
			}
		case atom.Option:
			if l.inScopeOf(atom.Select) {
				l.generateImplied(atom.Optgroup)
			} else if l.onTop(atom.Option) {
				l.cut(len(l.oe) - 1)
			}
		case atom.Optgroup:
			if l.inScopeOf(atom.Select) {
				l.generateImplied()
			} else if l.onTop(atom.Option) {
				l.cut(len(l.oe) - 1)
			}
		case atom.Rb, atom.Rtc:
			if l.inScopeOf(atom.Ruby) {
				l.generateImplied()
			}
		case atom.Rp, atom.Rt:
			if l.inScopeOf(atom.Ruby) {
				l.generateImplied(atom.Rtc)
			}
		case atom.Button:
			if l.inScopeOf(atom.Button) {
				l.generateImplied()
				l.popScoped(scopeStops, atom.Button)
			}
		case atom.Input:
			l.popScoped(scopeStops, atom.Select)
		case atom.Select:
			if l.popScoped(scopeStops, atom.Select) {
				// A select inside a select: the tag closes it and inserts nothing.
				return started
			}
		case atom.Nobr:
			l.reconstruct()
			if l.inScopeOf(atom.Nobr) {
				l.endFormatting(atom.Nobr)
			}
		case atom.A:
			l.endFormatting(atom.A)
		default:
			// Nothing to close first.
		}
		if !blockTags[tag] {
			// The parser remakes the open formatting elements before it inserts, except before a block.
			l.reconstruct()
		}
		if voidTags[tag] || tag == atom.Form && l.inTableMode() {
			// A form inside a table's modes is made and closed at once: it stays on nobody's stack.
			return started
		}
		l.push(tag, false)
		if tag == atom.Math || tag == atom.Svg {
			// A root of foreign content, from this element up.
			l.goForeign()
		}
		// A formatting element or a marker goes on the list only where the body's rules hold: inside
		// SVG or MathML the element is a foreign one, and neither does.
		if l.foreign() < 0 {
			switch {
			case formattingTags[tag]:
				l.addFormatting(tag, attrsKey(attrs))
			case markerTags[tag]:
				l.afe = append(l.afe, afeItem{mark: true})
			}
		}
		if tag == atom.Template {
			l.templates = append(l.templates, templateFresh)
		}
		if typ == html.SelfClosingTagToken && l.foreign() >= 0 {
			// In foreign content a self-closing tag closes its element; in HTML it closes none.
			l.cut(len(l.oe) - 1)
		}
	case html.EndTagToken:
		tag, _ := tagOf(tk)
		if tag == atom.Image {
			tag = atom.Img
		}
		if voidTags[tag] && (l.foreign() < 0 || tag == atom.Br) {
			// An end tag of an element that cannot be open: the parser makes a br of </br> alone, as of a
			// br's start tag — in SVG or MathML it takes the parser out of the run first — and before that
			// br a column group is closed and the open formatting elements remade, as before any element
			// that is not a block.
			if f := l.foreign(); f >= 0 {
				l.cut(f)
			}
			if tag == atom.Br {
				l.closeColumnGroup(nil)
				l.reconstruct()
				l.implied++
			}
			return 0
		}
		if f := l.foreign(); f >= 0 {
			// In foreign content the tag closes the top element when it is its own, and else the nearest
			// element of its name inside the run; otherwise it is for the HTML rules, which take the
			// foreign run with what they close.
			if i := l.topmost(tag); i >= f && (i == len(l.oe)-1 || l.foreignRun[i]) {
				l.cut(i)
				return 0
			}
		}
		inTable := l.tableRulesHold()
		if !tableTags[tag] && tag != atom.Table && tag != atom.Template {
			l.closeColumnGroup(nil)
		}
		switch {
		case tag == atom.Caption && inTable:
			// In a caption the tag closes it and clears the list to its marker; in a cell, a row, a body
			// and at the table it is ignored.
			if m := l.tableMode(); m >= 0 && l.oe[m] == atom.Caption {
				l.popCell()
				l.templateTable()
			}
		case tag == atom.Table && inTable:
			// A column group or a caption above goes first. A cell goes, with a body of the table and the
			// table itself, where a table is in the table's scope: without one — a template ends it — a
			// row and a cell stay, and only a body above the template goes.
			m := l.tableMode()
			if m >= 0 {
				switch l.oe[m] {
				case atom.Colgroup:
					l.cut(m)
				case atom.Caption:
					l.popCell()
				default:
					// A cell, a row or a body.
				}
			}
			if l.inTableScope(atom.Table) {
				l.popCell()
				l.popScoped(tableStops, atom.Tbody, atom.Tfoot, atom.Thead)
				l.popScoped(tableStops, atom.Table)
			} else {
				l.popScoped(tableStops, atom.Tbody, atom.Tfoot, atom.Thead)
			}
			l.templateTable()
		case tableTags[tag] && inTable:
			l.endTableTag(tag)
			l.templateTable()
		case tag == atom.P:
			if !l.popScoped(buttonStops, atom.P) {
				// No paragraph above a button's scope: the parser inserts an empty one for the tag.
				l.implied++
			}
		case blockEndTags[tag]:
			l.popScoped(scopeStops, tag)
		case tag == atom.Li:
			l.popScoped(listItemStops, tag)
		case tag == atom.Dd, tag == atom.Dt:
			l.popScoped(scopeStops, tag)
		case headingTags[tag]:
			// The end tag of a heading closes whichever heading is open.
			l.popScoped(scopeStops, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6)
		case formattingTags[tag]:
			l.endFormatting(tag)
		case tag == atom.Template:
			if l.popTo(tag) {
				l.clearToMarker()
			}
		case markerTags[tag]:
			l.endMarker(tag)
		default:
			l.endOther(tag)
		}
	}
	return started
}

// push puts an element on the stack of open elements, foreign — in SVG or MathML — or of HTML, and
// notes its slot where the lookups read it.
func (l *htmlList) push(tag atom.Atom, foreign bool) {
	l.oe = append(l.oe, tag)
	l.foreignRun = append(l.foreignRun, foreign)
	slot := len(l.oe) - 1
	k := key(tag, foreign)
	l.keys = append(l.keys, k)
	l.slots[k] = append(l.slots[k], slot)
	if specialTags[tag] {
		l.special = append(l.special, slot)
		if tag != atom.Address && tag != atom.Div && tag != atom.P {
			l.blockers = append(l.blockers, slot)
		}
	}
	if foreign {
		l.runStart(slot)
	}
}

// runStart notes that the foreign element at the slot begins a foreign run when the element below it
// is not of one; else the element is of the run below.

func (l *htmlList) runStart(slot int) {
	if slot == 0 || !l.foreignRun[slot-1] {
		l.runStarts = append(l.runStarts, slot)
	}
}

// goForeign makes the element on the top of the stack a foreign one — a root of SVG or MathML, from
// this element up.
func (l *htmlList) goForeign() {
	top := len(l.oe) - 1
	l.foreignRun[top] = true
	l.slots[l.keys[top]] = l.slots[l.keys[top]][:len(l.slots[l.keys[top]])-1]
	l.keys[top] = key(l.oe[top], true)
	l.slots[l.keys[top]] = append(l.slots[l.keys[top]], top)
	l.runStart(top)
}

// onTop says whether the element on the top of the stack is of the tag.
func (l *htmlList) onTop(tag atom.Atom) bool {
	return len(l.oe) > 0 && l.oe[len(l.oe)-1] == tag
}

// popKind is what the tag of a list's item or of a definition closes first: the stack goes down to the
// topmost element of the tags, unless a special element that is not an address, a div or a paragraph
// stands above it — there the parser stops and closes nothing.
func (l *htmlList) popKind(tags ...atom.Atom) {
	if t := l.topOfTags(tags...); t >= 0 && t >= topOf(l.blockers) {
		l.cut(t)
	}
}

// impliedEndTags are the elements the parser closes on its own before it closes another: the top of the
// stack, one after another.
var impliedEndTags = map[atom.Atom]bool{
	atom.Dd: true, atom.Dt: true, atom.Li: true, atom.Optgroup: true, atom.Option: true, atom.P: true,
	atom.Rb: true, atom.Rp: true, atom.Rt: true, atom.Rtc: true, atom.Tbody: true, atom.Td: true,
	atom.Tfoot: true, atom.Th: true, atom.Thead: true, atom.Tr: true,
}

// generateImplied closes the elements the parser closes on its own from the top of the stack, except the
// tags.
func (l *htmlList) generateImplied(except ...atom.Atom) {
	for len(l.oe) > 0 {
		top := l.oe[len(l.oe)-1]
		if !impliedEndTags[top] || slices.Contains(except, top) {
			return
		}
		l.cut(len(l.oe) - 1)
	}
}

// fontAttribute says whether a font tag names a colour, a face or a size: then it is a formatting element.
func fontAttribute(attrs []html.Attribute) bool {
	for _, a := range attrs {
		switch a.Key {
		case "color", "face", "size":
			return true
		}
	}
	return false
}

// inTemplateTable says whether the innermost template's rules are in a table's mode with no table above
// it: there a table's tag finds no table to close, and the parser ignores it.
func (l *htmlList) inTemplateTable() bool {
	if len(l.templates) == 0 || l.templates[len(l.templates)-1] != templateInTable {
		return false
	}
	t := l.tableRoot()
	return t >= 0 && l.oe[t] == atom.Template
}

// inTableMode says whether the parser is in one of the table's modes: a table, or a template whose rules
// are in a table's mode, is open, and no cell and no caption stands above it.
func (l *htmlList) inTableMode() bool {
	return l.tableRulesHold() && l.topmost(atom.Td, atom.Th, atom.Caption) < l.tableRoot()
}

// templateBody is a start tag of another kind than a table's while the innermost template's rules are
// still the mode: they set the body's mode for it.
func (l *htmlList) templateBody() {
	if len(l.templates) > 0 && l.templates[len(l.templates)-1] == templateFresh {
		l.templates[len(l.templates)-1] = templateInBody
	}
}

// templateTable is the close of a table's element inside a template, or a table's tag inside it: the
// parser's mode there is a table's, where the table makes a body and a row as under a table.
func (l *htmlList) templateTable() {
	if len(l.templates) > 0 {
		l.templates[len(l.templates)-1] = templateInTable
	}
}

// inForeign says whether an SVG or MathML root is open: there the parser keeps the tokenizer from reading
// raw text after a start tag, and the content of a script, a style or a title makes elements.
func (l *htmlList) inForeign() bool {
	return l.above(atom.Svg) >= 0 || l.above(atom.Math) >= 0
}

// tagOf is a start or an end tag's name and its attributes, as the tokenizer reads them.
func tagOf(tk *html.Tokenizer) (atom.Atom, []html.Attribute) {
	name, hasAttr := tk.TagName()
	var attrs []html.Attribute
	for hasAttr {
		var key, val []byte
		key, val, hasAttr = tk.TagAttr()
		attrs = append(attrs, html.Attribute{Key: string(key), Val: string(val)})
	}
	return atom.Lookup(name), attrs
}

// attrsKey is a formatting element's identity for the Noah's Ark clause: its attributes, sorted.
func attrsKey(attrs []html.Attribute) string {
	slices.SortFunc(attrs, func(x, y html.Attribute) int {
		if c := strings.Compare(x.Key, y.Key); c != 0 {
			return c
		}
		if c := strings.Compare(x.Namespace, y.Namespace); c != 0 {
			return c
		}
		return strings.Compare(x.Val, y.Val)
	})
	var key strings.Builder
	for _, attr := range attrs {
		key.WriteString(attr.Namespace)
		key.WriteByte(0)
		key.WriteString(attr.Key)
		key.WriteByte(0)
		key.WriteString(attr.Val)
		key.WriteByte(1)
	}
	return key.String()
}

// leadsWithSpace says whether a text begins with whitespace and goes on.
func leadsWithSpace(raw []byte) bool {
	i := 0
	for i < len(raw) && isSpace(raw[i]) {
		i++
	}
	return i > 0 && i < len(raw)
}

func isSpace(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	}
	return false
}

// pageTokens is what one pass of the tokenizer counts of an HTML page, no node made: the tokens that make
// a node, and the elements the parser makes for no token of its own — rebuilt and implied.
type pageTokens struct {
	tokens  int
	rebuilt int
}

// countPage makes the pass and stops at limit, one over it: the tokens that make a node are counted as they
// come, the rebuilt and the implied by the model of the parser's two lists. The caller's context is asked
// every thousand and twenty-fourth token, as parseXML asks it: a count the caller has left ends there.
func countPage(ctx context.Context, data []byte, limit int) (pageTokens, error) {
	var t pageTokens
	l := &htmlList{implied: 4, slots: make(map[int][]int)}
	tk := html.NewTokenizer(bytes.NewReader(data))
	for seen := 0; ; seen++ {
		if seen&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return t, fmt.Errorf("the document was not read: %w", err)
			}
		}
		typ := tk.Next()
		if typ == html.DoctypeToken {
			l.doctype = true
		}
		if typ == html.StartTagToken || typ == html.TextToken || typ == html.EndTagToken {
			l.quirks = !l.doctype
		}
		if typ != html.ErrorToken {
			if typ != html.EndTagToken {
				t.tokens++
				if typ == html.TextToken && l.onTop(atom.Colgroup) && leadsWithSpace(tk.Raw()) {
					// Under a column group the leading whitespace is one text node and the rest another.
					t.tokens++
				}
			}
			if tag := l.token(tk, typ); rawTextTags[tag] && l.inForeign() {
				// Inside SVG or MathML the parser keeps the tokenizer reading tags.
				tk.NextIsNotRawText()
			}
		}
		t.rebuilt = l.rebuilt + l.implied
		if typ == html.ErrorToken {
			return t, nil
		}
		if t.tokens+t.rebuilt > limit {
			return t, &treeError{what: "nodes", got: t.tokens + t.rebuilt, max: limit}
		}
	}
}
