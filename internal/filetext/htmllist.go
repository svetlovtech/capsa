package filetext

import (
	"bytes"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A pass of the tokenizer models the two lists the parser keeps beside the tree — the open elements and
// the active formatting elements — and counts the elements the parser makes for no token of its own:
// before a text or an element that is not a block the parser remakes every formatting element the page
// left open and has since closed, and a remake is a node no count of tokens sees; the document and its
// html, head and body, and a table's body and row are made where no token names them. The model follows
// the parser's rules for the common shapes — where an element is pushed, where it is popped, where the
// list is cleared to its marker, and the Noah's Ark clause of three alike — and errs towards the larger
// count where it does not: a pop the model makes that the parser does not leaves more elements off the
// stack to be rebuilt, and a remake counts every element after the last marker, the most the parser
// remakes, which stops at the nearest one still open. The count is an upper bound of those shapes; a
// shape the model does not follow — a table nested in a cell, the contents of a select — can rebuild more
// than it counts (a cell outside a row puts no marker on the list, as in the parser), and that is what
// the reader's last line is for (parseReader).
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
}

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

// blockTags are the start tags the parser inserts without remaking anything. A text and every other
// start tag remake first.
var blockTags = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Center: true,
	atom.Details: true, atom.Dialog: true, atom.Dir: true, atom.Div: true, atom.Dl: true, atom.Fieldset: true,
	atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Header: true, atom.Hgroup: true,
	atom.Main: true, atom.Menu: true, atom.Nav: true, atom.Ol: true, atom.P: true, atom.Section: true,
	atom.Summary: true, atom.Ul: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Pre: true, atom.Listing: true, atom.Form: true, atom.Li: true, atom.Dd: true, atom.Dt: true,
	atom.Plaintext: true, atom.Table: true, atom.Hr: true, atom.Iframe: true, atom.Select: true,
	atom.Optgroup: true, atom.Option: true, atom.Textarea: true, atom.Param: true, atom.Source: true,
	atom.Track: true, atom.Frameset: true,
	atom.Head: true, atom.Base: true, atom.Basefont: true, atom.Bgsound: true, atom.Link: true,
	atom.Meta: true, atom.Noframes: true, atom.Script: true, atom.Style: true, atom.Template: true,
	atom.Title: true, atom.Noscript: true,
}

// closesPTags are the start tags that close an open paragraph first.
var closesPTags = map[atom.Atom]bool{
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

// push puts an element on the stack of open elements.
func (l *htmlList) push(tag atom.Atom) { l.oe = append(l.oe, tag) }

// above is the topmost slot of a tag with none of stop above it, or -1.
func (l *htmlList) above(tag atom.Atom, stop ...atom.Atom) int {
	for i, at := range slices.Backward(l.oe) {
		if slices.Contains(stop, at) {
			return -1
		}
		if at == tag {
			return i
		}
	}
	return -1
}

// popTo takes the stack of open elements down to and including the topmost of the tags; it says whether
// there was one. The formatting elements the page left open stay on the list, off the stack, to be rebuilt.
func (l *htmlList) popTo(tags ...atom.Atom) bool {
	for i, at := range slices.Backward(l.oe) {
		if slices.Contains(tags, at) {
			l.oe = l.oe[:i]
			return true
		}
	}
	return false
}

// popCell closes a cell: the elements down to and including the topmost cell or caption above the top
// table go off the stack, and the list is cleared to its marker. With none, nothing moves.
func (l *htmlList) popCell() {
	for i, at := range slices.Backward(l.oe) {
		switch at {
		case atom.Table:
			return
		case atom.Td, atom.Th, atom.Caption:
			l.oe = l.oe[:i]
			l.clearToMarker()
			return
		default:
			// Above the cell: off with it.
		}
	}
}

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
	i := n - 1
	for i > 0 && !l.afe[i].mark {
		i--
	}
	if l.afe[i].mark {
		i++
	}
	for ; i < n; i++ {
		l.afe[i].on = len(l.oe)
		l.push(l.afe[i].tag)
		l.rebuilt++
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

// endFormatting takes the topmost formatting element of the tag off the list — the parser's adoption
// agency does — with every element opened after it, and takes the stack down to it.
func (l *htmlList) endFormatting(tag atom.Atom) {
	for i := len(l.afe) - 1; i >= 0 && !l.afe[i].mark; i-- {
		it := l.afe[i]
		if it.tag != tag {
			continue
		}
		if it.on >= len(l.oe) {
			l.afe = append(l.afe[:i], l.afe[i+1:]...)
			return
		}
		l.oe = l.oe[:it.on]
		kept := l.afe[:0]
		for _, o := range l.afe {
			if o.mark || o.on < it.on {
				kept = append(kept, o)
			}
		}
		l.afe = kept
		return
	}
	l.popTo(tag)
}

// endMarker is an end tag of an element that put a marker on the list: with the element on the stack,
// the stack goes down to it and the list is cleared to its marker.
func (l *htmlList) endMarker(tag atom.Atom) {
	if l.popTo(tag) {
		l.clearToMarker()
	}
}

// tableTag is a start tag of the table's insertion modes: the elements above the table go off the
// stack, a cell's close clearing the list to its marker; a row is made under an implied body, and a
// cell made in a row puts a marker on the list. With no table open the tag is an ordinary element.
func (l *htmlList) tableTag(tag atom.Atom) {
	t := l.above(atom.Table)
	if t < 0 {
		l.reconstruct()
		if !voidTags[tag] {
			l.push(tag)
		}
		return
	}
	l.popCell()
	// What the parser makes before the element: in "in table" a row gets a body (one element) and a cell
	// a body and a row (two); in "in table body" a cell gets a row; in a row nothing — the cell's close
	// leaves the row on top, and an element that is neither a row nor a body keeps the table's mode.
	top := l.oe[len(l.oe)-1]
	inBody := top == atom.Tbody || top == atom.Thead || top == atom.Tfoot
	inRow := top == atom.Tr
	l.oe = l.oe[:t+1]
	switch tag {
	case atom.Tr:
		if !inBody {
			l.implied++
		}
		l.push(atom.Tbody)
		l.push(atom.Tr)
	case atom.Td, atom.Th:
		if !inRow {
			l.implied++
		}
		if !inRow && !inBody {
			l.implied++
		}
		l.push(tag)
		if inRow || !inBody {
			l.afe = append(l.afe, afeItem{mark: true})
		}
	case atom.Caption:
		l.push(tag)
		l.afe = append(l.afe, afeItem{mark: true})
	default:
		if !voidTags[tag] {
			l.push(tag)
		}
	}
}

// token is one token of the page.
func (l *htmlList) token(tk *html.Tokenizer, typ html.TokenType) {
	switch typ {
	case html.ErrorToken, html.CommentToken, html.DoctypeToken:
		// Nothing is made of them here.
	case html.TextToken:
		l.reconstruct()
	case html.StartTagToken, html.SelfClosingTagToken:
		tag, attrs := tagOf(tk)
		if !blockTags[tag] {
			l.reconstruct()
		}
		if tableTags[tag] {
			l.tableTag(tag)
			return
		}
		switch tag {
		case atom.Html, atom.Head, atom.Body:
			return
		case atom.Frameset:
			l.oe = l.oe[:0]
			return
		case atom.Table:
			l.popTo(atom.P)
			l.push(tag)
			return
		default:
			// An ordinary element: what follows.
		}
		if closesPTags[tag] {
			l.popTo(atom.P)
		}
		switch tag {
		case atom.Li:
			l.popTo(atom.Li)
		case atom.Dd, atom.Dt:
			l.popTo(atom.Dd, atom.Dt)
		case atom.Option:
			l.popTo(atom.Option)
		case atom.Optgroup:
			l.popTo(atom.Option, atom.Optgroup)
		case atom.Rb, atom.Rp, atom.Rt, atom.Rtc:
			l.popTo(atom.Rb, atom.Rt, atom.Rtc)
		case atom.Button:
			l.popTo(atom.Button)
		case atom.Nobr:
			l.popTo(atom.Nobr)
			l.endFormatting(atom.Nobr)
		case atom.A:
			l.endFormatting(atom.A)
		default:
			// Nothing to close first.
		}
		if voidTags[tag] {
			return
		}
		l.push(tag)
		switch {
		case formattingTags[tag]:
			l.addFormatting(tag, attrsKey(attrs))
		case markerTags[tag]:
			l.afe = append(l.afe, afeItem{mark: true})
		}
		if typ == html.SelfClosingTagToken {
			l.oe = l.oe[:len(l.oe)-1]
		}
	case html.EndTagToken:
		tag, _ := tagOf(tk)
		if voidTags[tag] {
			return
		}
		inTable := l.above(atom.Table) >= 0
		switch {
		case tableTags[tag] && inTable:
			l.popCell()
			l.popTo(atom.Table)
		case tag == atom.Table && inTable:
			l.popCell()
			l.popTo(atom.Table)
		case tag == atom.Caption && l.above(atom.Caption, atom.Table) >= 0:
			l.popCell()
			l.popTo(atom.Table)
		case formattingTags[tag]:
			l.endFormatting(tag)
		case markerTags[tag]:
			l.endMarker(tag)
		default:
			l.popTo(tag)
		}
	}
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

// rebuiltHTML counts the elements the parser makes for no token of its own on the page — the ones it
// rebuilds and the ones it implies — by the model of a pass of the tokenizer, and stops at room, one
// over it. No node is made.
func rebuiltHTML(data []byte, room int) int {
	l := &htmlList{implied: 4}
	tk := html.NewTokenizer(bytes.NewReader(data))
	for {
		switch typ := tk.Next(); typ {
		case html.ErrorToken:
			return l.rebuilt + l.implied
		case html.CommentToken, html.DoctypeToken:
			// Neither makes an element.
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken, html.TextToken:
			l.token(tk, typ)
			if l.rebuilt+l.implied > room {
				return l.rebuilt + l.implied
			}
		}
	}
}
