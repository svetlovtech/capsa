package filetext

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// readHTML reads an HTML document as Markdown, in the document's order: headings,
// paragraphs, lists, code, links, emphasis, quotes and tables. The head is not
// read. An element no Markdown holds — a frame, a control of a form, a drawing —
// is counted, and said once.
//
// The page's tree is bounded as any document's (tree.go): its tokens are counted
// before a node is made, and so are the elements the parser would rebuild — from
// the tokens alone, by a model of the parser's open elements and of its list of
// active formatting elements; a page whose tree is over the bound with them is
// refused before its parse, and no allocation elsewhere in the process is its
// measure. What the parse allocates is the host's last line, at backstopAt trees
// at the bound, for a shape the model does not follow; the tree that stands is
// measured — nodes and depth — before a walk of this file goes into it. The
// walks recurse a level; none goes deeper than maxTreeDepth, and the text a nest
// of inline elements rebuilds a level is bounded with it.
func readHTML(ctx context.Context, _ *Reader, src *source) (*draft, error) {
	tokens, err := countHTML(src.data, maxTreeNodes)
	if err != nil {
		return nil, err
	}
	// The elements the parser would rebuild are counted before the parse, from the tokens: with them the
	// tree is over its bound, and nothing is made.
	if room := maxTreeNodes - tokens.nodes; rebuiltHTML(src.data, room) > room {
		return nil, &treeError{what: "nodes", max: maxTreeNodes}
	}
	doc, err := html.Parse(newParseReader(ctx, src.data, tokens.longest))
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("the document was not read: %w", ctx.Err())
		}
		return nil, fmt.Errorf("the HTML document cannot be parsed: %w", err)
	}
	nodes, depth := htmlBounds(doc)
	switch {
	case depth > maxTreeDepth:
		return nil, &treeError{what: "levels", got: depth, max: maxTreeDepth}
	case nodes > maxTreeNodes:
		return nil, &treeError{what: "nodes", got: nodes, max: maxTreeNodes}
	}
	m := &toMarkdown{unread: map[string]int{}}
	m.children(bodyOf(doc))
	d := &draft{reader: "html", text: strings.TrimRight(m.sb.String(), "\n")}
	for _, tag := range sortedKeys(m.unread) {
		d.warnings = append(d.warnings, fmt.Sprintf("not read: %d element(s) %s", m.unread[tag], tag))
	}
	return d, nil
}

// toMarkdown writes an HTML document as Markdown, block by block.
type toMarkdown struct {
	sb     strings.Builder
	indent string
	unread map[string]int
	inItem bool
}

// skipped are the elements whose content is not the page: the head's, a script's, a style's.
var skipped = map[string]bool{
	"base": true, "head": true, "link": true, "meta": true, "noscript": true,
	"script": true, "style": true, "template": true, "title": true,
}

// notRead are the elements no Markdown holds: counted, and said in a warning.
var notRead = map[string]bool{
	"audio": true, "button": true, "canvas": true, "embed": true, "iframe": true, "input": true,
	"math": true, "object": true, "select": true, "svg": true, "textarea": true, "video": true,
}

// inlineTags are the elements that flow with the text around them.
var inlineTags = map[string]bool{
	"a": true, "abbr": true, "b": true, "bdi": true, "bdo": true, "br": true, "cite": true,
	"code": true, "data": true, "del": true, "dfn": true, "em": true, "font": true, "i": true,
	"img": true, "ins": true, "kbd": true, "label": true, "mark": true, "output": true, "q": true,
	"s": true, "samp": true, "small": true, "span": true, "strike": true, "strong": true,
	"sub": true, "sup": true, "time": true, "tt": true, "u": true, "var": true, "wbr": true,
}

// children writes what stands under a node: a run of inline children as one
// paragraph, each block as itself.
func (m *toMarkdown) children(n *html.Node) {
	var run []*html.Node
	flush := func() {
		if len(run) > 0 {
			m.paragraph(inlineRun(run))
			run = nil
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.TextNode, c.Type == html.ElementNode && inlineTags[c.Data]:
			run = append(run, c)
		default:
			flush()
			m.blockNode(c)
		}
	}
	flush()
}

// blockNode writes one block element.
func (m *toMarkdown) blockNode(n *html.Node) {
	if n.Type != html.ElementNode {
		return
	}
	switch {
	case skipped[n.Data]:
	case notRead[n.Data]:
		m.unread[n.Data]++
	case n.Data == "li":
	case n.Data[0] == 'h' && len(n.Data) == 2 && n.Data[1] >= '1' && n.Data[1] <= '6':
		m.block(strings.Repeat("#", int(n.Data[1]-'0')) + " " + heading(n))
	case n.Data == "ul", n.Data == "ol":
		m.list(n, n.Data == "ol")
	case n.Data == "pre":
		m.block(codeBlock(n))
	case n.Data == "blockquote":
		m.quote(n)
	case n.Data == "table":
		m.block(table(n))
	case n.Data == "hr":
		m.block("---")
	default:
		m.children(n)
	}
}

// block writes a block of lines, apart from the last by a blank line, each line under the indent.
func (m *toMarkdown) block(text string) {
	if text == "" {
		return
	}
	m.before()
	for line := range strings.Lines(text) {
		if line = strings.TrimSuffix(line, "\n"); line != "" {
			m.sb.WriteString(m.indent)
		}
		m.sb.WriteString(line)
		m.sb.WriteByte('\n')
	}
}

// paragraph writes inline text as a block, a character that would open a block of its own escaped.
func (m *toMarkdown) paragraph(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	m.block(blockOpeners.ReplaceAllStringFunc(text, escapeOpener))
}

// escapeOpener puts a backslash before a character that would open a block: before the dot of "1. ".
func escapeOpener(opener string) string {
	if opener[0] >= '0' && opener[0] <= '9' {
		return opener[:len(opener)-2] + "\\" + opener[len(opener)-2:]
	}
	return "\\" + opener
}

// blockOpeners is what opens a heading, a quote, a list item or a rule at the start of a line.
var blockOpeners = regexp.MustCompile(`(?m)^(?:#{1,6}|>|[-+*] |(?:\d+[.)] )|[-=]{3,})`)

// list writes an ordered or a bulleted list; an item's nested blocks are indented under its marker.
func (m *toMarkdown) list(n *html.Node, ordered bool) {
	m.beforeList()
	i := 1
	if ordered {
		if start, err := strconv.Atoi(attr(n, "start")); err == nil {
			i = start
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Data != "li" {
			continue
		}
		if value, err := strconv.Atoi(attr(c, "value")); ordered && err == nil {
			i = value
		}
		marker := "- "
		if ordered {
			marker = strconv.Itoa(i) + ". "
		}
		inner := &toMarkdown{unread: m.unread, inItem: true}
		inner.children(c)
		m.under(strings.TrimRight(inner.sb.String(), "\n"), marker)
		i++
	}
}

// quote writes a blockquote, a line at a time behind ">".
func (m *toMarkdown) quote(n *html.Node) {
	inner := &toMarkdown{unread: m.unread}
	inner.children(n)
	text := strings.TrimRight(inner.sb.String(), "\n")
	if text == "" {
		return
	}
	m.before()
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		m.sb.WriteString(m.indent + ">")
		if line != "" {
			m.sb.WriteString(" " + line)
		}
		m.sb.WriteByte('\n')
	}
}

// before opens a blank line above a block, unless one stands there.
func (m *toMarkdown) before() {
	if text := m.sb.String(); text != "" && !strings.HasSuffix(text, "\n\n") {
		m.sb.WriteByte('\n')
	}
}

// beforeList is before, except inside a list item: a nested list follows its item's text at once.
func (m *toMarkdown) beforeList() {
	if !m.inItem {
		m.before()
	}
}

// under writes text whose first line follows a marker and whose other lines are indented as far.
func (m *toMarkdown) under(text, marker string) {
	if text == "" {
		return
	}
	base, first := m.indent, true
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		switch {
		case first:
			m.sb.WriteString(base + marker)
			first = false
		case line != "":
			m.sb.WriteString(base + strings.Repeat(" ", len(marker)))
		default:
			m.sb.WriteString(base)
		}
		m.sb.WriteString(line)
		m.sb.WriteByte('\n')
	}
}

// inlineRun writes nodes that flow together as one run of Markdown.
func inlineRun(nodes []*html.Node) string {
	var sb strings.Builder
	for _, n := range nodes {
		inlineNode(&sb, n)
	}
	return tidySpaces(sb.String())
}

// inlineNode writes a text node or an inline element.
func inlineNode(dst *strings.Builder, n *html.Node) {
	switch {
	case n.Type == html.TextNode:
		dst.WriteString(escapeText(n.Data))
	case n.Type != html.ElementNode || skipped[n.Data]:
	case n.Data == "br":
		dst.WriteString("\n")
	case n.Data == "img":
		fmt.Fprintf(dst, "![%s](%s)", escapeText(attr(n, "alt")), target(attr(n, "src")))
	default:
		inlineElement(dst, n)
	}
}

// inlineElement wraps what an inline element holds: emphasis, a link, a span of code.
func inlineElement(dst *strings.Builder, n *html.Node) {
	if n.Data == "code" || n.Data == "kbd" || n.Data == "samp" || n.Data == "tt" {
		dst.WriteString(codeSpan(collapse(rawText(n))))
		return
	}
	var inner strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		inlineNode(&inner, c)
	}
	text := tidySpaces(inner.String())
	lead, trail := strings.HasPrefix(text, " "), strings.HasSuffix(text, " ")
	text = strings.TrimSpace(text)
	switch n.Data {
	case "a":
		text = link(text, n)
	case "strong", "b":
		text = wrap(text, "**")
	case "em", "i", "cite", "dfn", "var":
		text = wrap(text, "*")
	case "del", "s", "strike":
		text = wrap(text, "~~")
	case "sub":
		text = wrap(text, "~")
	case "sup":
		text = wrap(text, "^")
	case "q":
		text = wrap(text, "\"")
	}
	if text == "" {
		return
	}
	if lead {
		dst.WriteByte(' ')
	}
	dst.WriteString(text)
	if trail {
		dst.WriteByte(' ')
	}
}

// wrap puts a text between a marker and its other end; an empty text stays empty.
func wrap(text, marker string) string {
	if text == "" {
		return ""
	}
	return marker + text + marker
}

// link writes a link: [its text](its target), or the target alone in angle brackets when the text is empty.
func link(text string, n *html.Node) string {
	href := target(attr(n, "href"))
	if href == "" {
		return text
	}
	if title := escapeText(attr(n, "title")); title != "" {
		href += " \"" + strings.ReplaceAll(title, "\"", "%22") + "\""
	}
	// A link with no text is an anchor the page gives its heading: nothing to write.
	if text == "" {
		if strings.HasPrefix(href, "#") {
			return ""
		}
		return "<" + href + ">"
	}
	return "[" + text + "](" + href + ")"
}

// target writes an address as Markdown takes it: no space, no parenthesis.
func target(href string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(strings.TrimSpace(href))
}

// codeSpan writes a span of code between backticks, a run longer than any inside.
func codeSpan(text string) string {
	if !strings.Contains(text, "`") {
		return "`" + text + "`"
	}
	return fenceFor(text) + text + fenceFor(text)
}

// codeBlock writes a preformatted block as a fenced block, the language of its code element when it has one.
func codeBlock(pre *html.Node) string {
	lang := ""
	for c := pre.FirstChild; c != nil && lang == ""; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == "code" || c.Data == "samp" || c.Data == "kbd") {
			lang = languageOf(attr(c, "class"))
		}
	}
	fence := fenceFor(rawText(pre))
	return fence + lang + "\n" + strings.Trim(rawText(pre), "\n") + "\n" + fence
}

// languageOf reads a code element's class: "language-go", "lang-go".
func languageOf(class string) string {
	for word := range strings.FieldsSeq(class) {
		if len(word) > 9 && strings.HasPrefix(word, "language-") {
			return word[9:]
		}
		if len(word) > 5 && strings.HasPrefix(word, "lang-") {
			return word[5:]
		}
	}
	return ""
}

// fenceFor is a run of backticks one longer than the longest run in a text.
func fenceFor(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	if longest < 2 {
		longest = 2
	}
	return strings.Repeat("`", longest+1)
}

// heading writes the inline text of a heading on one line.
func heading(n *html.Node) string {
	var sb strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		inlineNode(&sb, c)
	}
	return strings.ReplaceAll(strings.TrimSpace(tidySpaces(sb.String())), "\n", " ")
}

// table writes a table as a Markdown table: the first row is the header.
func table(n *html.Node) string {
	var rows []string
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "tr" {
			var cells []string
			for c := node.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
					var sb strings.Builder
					for inner := c.FirstChild; inner != nil; inner = inner.NextSibling {
						inlineNode(&sb, inner)
					}
					cells = append(cells, strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(tidySpaces(sb.String())), "\n", " "), "|", "\\|"))
				}
			}
			rows = append(rows, "| "+strings.Join(cells, " | ")+" |")
			return
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	if len(rows) == 0 {
		return ""
	}
	dashes := make([]string, max(strings.Count(rows[0], "|")-1, 1))
	for i := range dashes {
		dashes[i] = "---"
	}
	rows = slices.Insert(rows, 1, "| "+strings.Join(dashes, " | ")+" |")
	return strings.Join(rows, "\n")
}

// attr is the value of an element's attribute, "" when it has none.
func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// bodyOf is the document's body, or the document itself when it has none.
func bodyOf(doc *html.Node) *html.Node {
	for n := doc.FirstChild; n != nil; n = n.NextSibling {
		if n.Type == html.ElementNode && n.Data == "body" {
			return n
		}
	}
	return doc
}

// rawText is the text under a node as written, whitespace and all.
func rawText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			sb.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

var spaceRun = regexp.MustCompile(`[ \t\n\r\f]+`)

// collapse makes one space of every run of whitespace, as a browser shows it.
func collapse(text string) string {
	return spaceRun.ReplaceAllString(text, " ")
}

// escapeText is the text of a text node: collapsed, and its Markdown escaped.
func escapeText(text string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`, "<", `\<`).Replace(collapse(text))
}

// tidySpaces leaves one space where two stand, and none beside a line break.
func tidySpaces(text string) string {
	return strings.NewReplacer("  ", " ", " \n", "\n", "\n ", "\n").Replace(text)
}

// sortedKeys lists a map's keys in order.
func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
