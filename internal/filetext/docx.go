package filetext

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// readDOCX reads a DOCX document as Markdown, in the document's order: a
// heading by its style's outline level, a paragraph, a list by its numbering, a
// table, a code block by a style of a monospace font. What stands in the
// document and Markdown does not hold — a footnote's mark, a text box, a
// picture, a symbol — is counted, and said once; a footnote's text, in a part
// of its own, is not read.
func readDOCX(ctx context.Context, _ *Reader, src *source) (*draft, error) {
	zr, err := openArchive(src.data)
	if err != nil {
		return nil, err
	}
	data, err := part(zr, "word/document.xml")
	if err != nil {
		return nil, err
	}
	doc, err := parseXML(ctx, data)
	if err != nil {
		return nil, err
	}
	w := &docxWriter{unread: map[string]int{}}
	if err := w.open(ctx, zr); err != nil {
		return nil, err
	}
	body := doc.find("body")
	if body == nil {
		return nil, errors.New("the document has no body")
	}
	w.blocks(body.kids)
	w.flushCode()
	d := &draft{reader: "docx", text: strings.TrimRight(w.sb.String(), "\n"), warnings: unreadWarnings(w.unread)}
	return d, nil
}

// What a paragraph is by its style.
const (
	styleText    = "text"
	styleHeading = "heading"
	styleQuote   = "quote"
	styleCode    = "code"
)

// listBlock marks a list as the block that stands open, as a quote's name does its.
const listBlock = "list"

// codeNames and quoteNames are the names — in lower case, no space — of the
// styles a code block and a quote are written in.
var codeNames = []string{"code", "codeblock", "htmlcode", "htmlpreformatted", "listing", "monospace", "preformatted", "sourcecode", "verbatim"}
var quoteNames = []string{"blocktext", "blockquote", "citation", "intensequote", "quote"}

// monoFonts are the words a monospace font's name holds.
var monoFonts = []string{"code", "consolas", "console", "courier", "menlo", "mono", "typewriter"}

// docxStyle is a style of a document: its name in lower case, the style it is
// based on, the outline level a paragraph of the style has (-1 when none) and
// whether its font is a monospace one.
type docxStyle struct {
	name    string
	base    string
	outline int
	mono    bool
}

// docxStyles are a document's styles by their id.
type docxStyles map[string]*docxStyle

// readStyles reads a document's styles as they are written; what a base gives
// is read from the chain when it is asked of.
func readStyles(root *xnode) docxStyles {
	out := docxStyles{}
	for _, s := range root.find("styles").all("style") {
		id := s.attr("styleId")
		if id == "" {
			continue
		}
		st := &docxStyle{
			name:    strings.ToLower(s.child("name").attr("val")),
			base:    s.attr("basedOn"),
			outline: -1,
			mono:    monospace(s.child("rPr").child("rFonts")),
		}
		if lvl := s.child("pPr").child("outlineLvl"); lvl != nil {
			st.outline, _ = strconv.Atoi(lvl.attr("val"))
		}
		out[id] = st
	}
	return out
}

// monospace reports whether a fonts element names a monospace font.
func monospace(fonts *xnode) bool {
	for _, key := range []string{"ascii", "hAnsi", "cs"} {
		name := strings.ToLower(fonts.attr(key))
		if slices.ContainsFunc(monoFonts, func(word string) bool { return strings.Contains(name, word) }) {
			return true
		}
	}
	return false
}

// kind is what a paragraph of a style is: a heading, a quote, a code block or a text.
func (ss docxStyles) kind(id string) string {
	switch {
	case slices.Contains(codeNames, ss.nameOf(id)) || ss.monoOf(id):
		return styleCode
	case slices.Contains(quoteNames, ss.nameOf(id)):
		return styleQuote
	case ss.level(id) > 0:
		return styleHeading
	}
	return styleText
}

// nameOf is a style's name, or its id in lower case when the document does not define it.
func (ss docxStyles) nameOf(id string) string {
	if st := ss[id]; st != nil && st.name != "" {
		return strings.ReplaceAll(st.name, " ", "")
	}
	return strings.ReplaceAll(strings.ToLower(id), " ", "")
}

// level is the heading's level a style gives — 1 to 9, 0 when none: the outline
// level, read along the chain of the styles it is based on, or the "heading N"
// of its name.
func (ss docxStyles) level(id string) int {
	name := ss.nameOf(id)
	for seen := map[string]bool{}; id != "" && !seen[id]; seen[id] = true {
		st := ss[id]
		if st == nil {
			break
		}
		if st.outline >= 0 {
			return min(st.outline+1, 9)
		}
		id = st.base
	}
	return levelOfName(name)
}

// levelOfName is the level a style's name gives: "heading N" gives N, "title" 1 and any other name 0.
func levelOfName(name string) int {
	if name == "title" {
		return 1
	}
	if digits, found := strings.CutPrefix(name, "heading"); found && len(digits) == 1 && digits[0] >= '1' && digits[0] <= '9' {
		return int(digits[0] - '0')
	}
	return 0
}

// monoOf reports whether a style's font is a monospace one, read along the chain of the styles it is based on.
func (ss docxStyles) monoOf(id string) bool {
	for seen := map[string]bool{}; id != "" && !seen[id]; seen[id] = true {
		st := ss[id]
		if st == nil {
			break
		}
		if st.mono {
			return true
		}
		id = st.base
	}
	return false
}

// readNumbering reads a document's numbering: each list's abstract numbering
// by the list's id, and for each of those whether a level writes numbers —
// "<abstract id>/<level>"; a level that says none is a bullet's.
func readNumbering(root *xnode) (nums map[string]string, levels map[string]bool) {
	nums, levels = map[string]string{}, map[string]bool{}
	for _, a := range root.find("numbering").all("abstractNum") {
		for _, lvl := range a.all("lvl") {
			format := lvl.child("numFmt").attr("val")
			levels[a.attr("abstractNumId")+"/"+lvl.attr("ilvl")] = format != "" && format != "bullet"
		}
	}
	for _, n := range root.find("numbering").all("num") {
		nums[n.attr("numId")] = n.child("abstractNumId").attr("val")
	}
	return nums, levels
}

// span is a run of a text of one formatting: bold, italic, a monospace style —
// code — and a link's target.
type span struct {
	text   string
	bold   bool
	italic bool
	code   bool
	href   string
}

// same reports whether two runs are formatted alike.
func (a span) same(b span) bool {
	return a.bold == b.bold && a.italic == b.italic && a.code == b.code && a.href == b.href
}

// run is the formatting a run adds to what it inherits.
func (s span) run(r *xnode, ss docxStyles) span {
	pr := r.child("rPr")
	s.bold = s.bold || on(pr.child("b"))
	s.italic = s.italic || on(pr.child("i"))
	s.code = s.code || ss.monoOf(pr.child("rStyle").attr("val")) || monospace(pr.child("rFonts"))
	return s
}

// on reports whether a formatting element is switched on: absent, "0" and "false" are off.
func on(n *xnode) bool {
	if n == nil {
		return false
	}
	v := n.attr("val")
	return v != "0" && v != "false" && v != "off"
}

// add appends a piece of text to the last run when its formatting is the same, and to a new run when it is not.
func add(dst *[]span, text string, s span) {
	if text == "" {
		return
	}
	if n := len(*dst); n > 0 && (*dst)[n-1].same(s) {
		(*dst)[n-1].text += text
		return
	}
	*dst = append(*dst, s)
	(*dst)[len(*dst)-1].text = text
}

// markdown writes runs as Markdown: the text escaped, its emphasis around it,
// a link by its target, a span of code as it is written. A run's spaces at its
// ends stand outside its marks.
func markdown(spans []span) string {
	var sb strings.Builder
	for _, s := range spans {
		left := strings.TrimLeft(s.text, " \t\n")
		core := strings.TrimRight(left, " \t\n")
		if core == "" {
			if s.text != "" {
				sb.WriteByte(' ')
			}
			continue
		}
		lead, trail := len(left) < len(s.text), len(core) < len(left)
		if s.code {
			core = codeSpan(collapse(core))
		} else {
			core = escapeText(core)
			if s.bold {
				core = wrap(core, "**")
			}
			if s.italic {
				core = wrap(core, "*")
			}
			if s.href != "" {
				core = "[" + core + "](" + target(s.href) + ")"
			}
		}
		if lead {
			sb.WriteByte(' ')
		}
		sb.WriteString(core)
		if trail {
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}

// allCode reports whether every run of a paragraph that holds text is code — and one does.
func allCode(spans []span) bool {
	some := false
	for _, s := range spans {
		if strings.TrimSpace(s.text) == "" {
			continue
		}
		if !s.code {
			return false
		}
		some = true
	}
	return some
}

// rawLine writes runs as they are: the text of a code block, escaped nowhere.
func rawLine(spans []span) string {
	var sb strings.Builder
	for _, s := range spans {
		sb.WriteString(s.text)
	}
	return sb.String()
}

// docxWriter writes a document as Markdown, block by block.
type docxWriter struct {
	sb     strings.Builder
	styles docxStyles
	// nums names each list's abstract numbering by the list's id; levels says whether an abstract numbering's level writes numbers.
	nums   map[string]string
	levels map[string]bool
	rels   map[string]string
	unread map[string]int
	// code holds the lines of the code block being read, written when it ends.
	code []string
	// last is the kind of the block that stands open — a list's or a quote's: its line ends with one line break, where another block ends with two.
	last string
	// list, level, wasOrdered and count are the list, the level, the kind and
	// the number of the last item written; the count stands from one in a list.
	list       string
	level      int
	wasOrdered bool
	count      int
}

// open reads the parts a document refers to: its styles, its numbering and the targets of its links.
func (w *docxWriter) open(ctx context.Context, zr *zip.Reader) error {
	w.styles, w.nums, w.levels = docxStyles{}, map[string]string{}, map[string]bool{}
	styles, err := optionalPart(zr, "word/styles.xml")
	if err != nil {
		return err
	}
	numbering, err := optionalPart(zr, "word/numbering.xml")
	if err != nil {
		return err
	}
	w.rels, err = relationships(ctx, zr, "word/_rels/document.xml.rels")
	if err != nil {
		return err
	}
	if styles != nil {
		root, err := parseXML(ctx, styles)
		if err != nil {
			return fmt.Errorf("the document's styles cannot be read: %w", err)
		}
		w.styles = readStyles(root)
	}
	if numbering != nil {
		root, err := parseXML(ctx, numbering)
		if err != nil {
			return fmt.Errorf("the document's numbering cannot be read: %w", err)
		}
		w.nums, w.levels = readNumbering(root)
	}
	return nil
}

// blocks writes the elements of a body in its order: a paragraph, a table, the content of a control. A
// control's content is a level of its own: the walk keeps a stack of the levels it has open.
func (w *docxWriter) blocks(kids []*xnode) {
	levels := [][]*xnode{kids}
	for len(levels) > 0 {
		rest := levels[len(levels)-1]
		if len(rest) == 0 {
			levels = levels[:len(levels)-1]
			continue
		}
		k := rest[0]
		levels[len(levels)-1] = rest[1:]
		switch k.name {
		case "p":
			w.paragraph(k)
		case "tbl":
			w.table(k)
		case "sdt":
			if c := k.child("sdtContent"); c != nil {
				levels = append(levels, c.kids)
			}
		case "altChunk":
			w.unread["embedded documents"]++
		}
	}
}

// paragraph writes a paragraph as what its style makes it: a line of a code
// block, a list item, a heading, a quote or a text.
func (w *docxWriter) paragraph(p *xnode) {
	pr := p.child("pPr")
	spans := w.spans(p)
	kind := w.styles.kind(pr.child("pStyle").attr("val"))
	switch {
	case kind == styleCode || allCode(spans):
		w.code = append(w.code, rawLine(spans))
	case pr.child("numPr") != nil:
		if w.last != listBlock {
			w.flushCode()
		}
		w.listItem(pr.child("numPr"), markdown(spans))
	default:
		w.block(pr, kind, markdown(spans))
	}
}

// block writes a paragraph of a kind as one block: a heading under its marks, a
// quote under ">", a text as it is. A paragraph that holds no text is nothing.
func (w *docxWriter) block(pr *xnode, kind, text string) {
	if text == "" {
		w.flushCode()
		return
	}
	if w.last != kind {
		w.flushCode()
	}
	switch kind {
	case styleHeading:
		fmt.Fprintf(&w.sb, "%s %s\n\n", strings.Repeat("#", w.styles.level(pr.child("pStyle").attr("val"))), text)
	case styleQuote:
		w.sb.WriteString("> " + text + "\n")
		w.last = styleQuote
	default:
		w.sb.WriteString(text + "\n\n")
	}
}

// listItem writes an item of a list: under its level's indent, a number when
// the list writes numbers — counted from one in the list — and a bullet when it
// writes none. Two lists of another kind stand apart: an empty line between
// their items, or Markdown reads the second as the first's.
func (w *docxWriter) listItem(num *xnode, text string) {
	id, ilvl := num.child("numId").attr("val"), num.child("ilvl").attr("val")
	level, _ := strconv.Atoi(ilvl)
	ordered := w.ordered(id, ilvl)
	if w.last == listBlock && level <= w.level && ordered != w.wasOrdered {
		w.end()
	}
	if ordered && (w.list != id || w.level != level) {
		w.count = 0
	}
	w.list, w.level, w.wasOrdered = id, level, ordered
	marker := "-"
	if ordered {
		w.count++
		marker = strconv.Itoa(w.count) + "."
	}
	fmt.Fprintf(&w.sb, "%s%s %s\n", strings.Repeat("  ", min(level, 8)), marker, text)
	w.last = listBlock
}

// ordered reports whether a list writes numbers at a level: by the format of
// that level, and by the first level's when that one says none.
func (w *docxWriter) ordered(numID, ilvl string) bool {
	if numID == "" || numID == "0" {
		return false
	}
	base := w.nums[numID] + "/"
	if ordered, ok := w.levels[base+ilvl]; ok {
		return ordered
	}
	return w.levels[base+"0"]
}

// table writes a table as a Markdown table: each row a line, the first row the header.
func (w *docxWriter) table(t *xnode) {
	w.flushCode()
	rows := make([][]string, 0, len(t.kids))
	for _, tr := range t.all("tr") {
		cells := make([]string, 0, len(tr.kids))
		for _, tc := range tr.all("tc") {
			cells = append(cells, cell(w.cell(tc)))
		}
		rows = append(rows, cells)
	}
	if out := mdTable(rows); out != "" {
		w.sb.WriteString(out + "\n\n")
	}
}

// cell is a table cell's text: its paragraphs, one after another.
func (w *docxWriter) cell(tc *xnode) string {
	parts := make([]string, 0, len(tc.kids))
	for _, p := range tc.all("p") {
		if text := markdown(w.spans(p)); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " ")
}

// flushCode writes the lines of the code block that stood as one fenced block, and closes what stood before it.
func (w *docxWriter) flushCode() {
	w.end()
	if len(w.code) == 0 {
		return
	}
	text := strings.Join(w.code, "\n")
	fence := fenceFor(text)
	fmt.Fprintf(&w.sb, "%s\n%s\n%s\n\n", fence, text, fence)
	w.code = nil
}

// end closes the block that stands open: a list's or a quote's last line gets the empty line after it.
func (w *docxWriter) end() {
	if w.last == listBlock || w.last == styleQuote {
		w.sb.WriteByte('\n')
	}
	w.last, w.list, w.count = "", "", 0
}

// spans reads what flows inside a paragraph, run by run.
func (w *docxWriter) spans(p *xnode) []span {
	var out []span
	w.inline(&out, p, span{})
	return out
}

// inline appends what flows inside an element: the text of each run under its
// formatting. An insertion under a revision is the text; a deletion is not. An
// element's kids are a level of the walk, each under the formatting it
// inherits: the walk keeps a stack of the levels it has open, whatever the depth.
func (w *docxWriter) inline(dst *[]span, n *xnode, in span) {
	type open struct {
		kids []*xnode
		next int
		in   span
	}
	st := []open{{kids: n.kids, in: in}}
	for len(st) > 0 {
		f := &st[len(st)-1]
		if f.next == len(f.kids) {
			st = st[:len(st)-1]
			continue
		}
		k := f.kids[f.next]
		f.next++
		s := f.in
		switch k.name {
		case "r":
			s = s.run(k, w.styles)
			for _, t := range k.kids {
				w.piece(dst, t, s)
			}
		case "hyperlink":
			s.href = w.href(k)
			st = append(st, open{kids: k.kids, in: s})
		case "ins", "smartTag", "fldSimple":
			st = append(st, open{kids: k.kids, in: s})
		case "sdt":
			if c := k.child("sdtContent"); c != nil {
				st = append(st, open{kids: c.kids, in: s})
			}
		}
	}
}

// piece appends what a run holds — its text, a tab, a line break — and counts
// what it holds that Markdown does not.
func (w *docxWriter) piece(dst *[]span, t *xnode, s span) {
	switch t.name {
	case "t":
		add(dst, t.text.String(), s)
	case "tab", "ptab":
		add(dst, "\t", s)
	case "br", "cr":
		add(dst, "\n", s)
	case "noBreakHyphen":
		add(dst, "-", s)
	case "drawing", "pict", "object":
		w.unread["pictures"]++
	case "txbxContent":
		w.unread["text boxes"]++
	case "footnoteReference", "endnoteReference":
		w.unread["footnotes"]++
	case "sym":
		w.unread["symbols"]++
	}
}

// href is where a link leads: the target of its relationship, or its anchor in the document.
func (w *docxWriter) href(link *xnode) string {
	if id := link.attr("id"); id != "" {
		return w.rels[id]
	}
	if anchor := link.attr("anchor"); anchor != "" {
		return "#" + anchor
	}
	return ""
}
