package filetext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/okf"
)

// maxPartBytes is the largest part of an archive that is read: one over it is
// refused. It is 2048 times a body's budget — the text read is cut by that
// budget, so a part many times larger holds what no concept keeps, and a reader
// that held it would hold what a small host cannot spare.
const maxPartBytes = 2048 * okf.GiantBodyBytes

// openArchive opens a document's bytes as a zip archive.
func openArchive(data []byte) (*zip.Reader, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("the archive cannot be opened: %w", err)
	}
	return zr, nil
}

// part reads one file of an archive, within maxPartBytes. The file's name is
// in an error — it is a format's, never the document's content.
func part(zr *zip.Reader, name string) ([]byte, error) {
	rc, err := zr.Open(name)
	if err != nil {
		return nil, fmt.Errorf("the part %s of the archive cannot be opened: %w", name, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxPartBytes+1))
	if err != nil {
		return nil, fmt.Errorf("the part %s of the archive cannot be read: %w", name, err)
	}
	if len(data) > maxPartBytes {
		return nil, fmt.Errorf("the part %s of the archive is over the bound of %d bytes", name, maxPartBytes)
	}
	return data, nil
}

// optionalPart reads a part an archive may lack: nil when it has none.
func optionalPart(zr *zip.Reader, name string) ([]byte, error) {
	if !slices.ContainsFunc(zr.File, func(f *zip.File) bool { return f.Name == name }) {
		return nil, nil
	}
	return part(zr, name)
}

// relationships reads a part's relationships: an id and the target it names.
func relationships(zr *zip.Reader, name string) (map[string]string, error) {
	data, err := optionalPart(zr, name)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	root, err := parseXML(data)
	if err != nil {
		return nil, fmt.Errorf("the relationships of the archive cannot be read: %w", err)
	}
	out := map[string]string{}
	for _, r := range root.find("Relationships").all("Relationship") {
		out[r.attr("Id")] = r.attr("Target")
	}
	return out, nil
}

// xnode is an element of an XML document: its name without its namespace —
// Word's two, the transitional and the strict, differ in their URIs alone —
// its attributes, the text written in it, and its elements. An attribute is
// read by its name without the namespace. A nil element is an absent one: it
// has no attribute, no text and no element.
type xnode struct {
	name  string
	attrs []xattr
	text  strings.Builder
	kids  []*xnode
}

// xattr is an attribute: its name — "<namespace>:<name>" when it has one — and its value.
type xattr struct{ name, val string }

// parseXML reads XML as a tree under one root that is no element of it.
func parseXML(data []byte) (*xnode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	root := &xnode{}
	stack := []*xnode{root}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return root, nil
		}
		if err != nil {
			return nil, fmt.Errorf("the XML cannot be parsed: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{name: t.Name.Local, attrs: attrsOf(t)}
			p := stack[len(stack)-1]
			p.kids = append(p.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			stack[len(stack)-1].text.Write(t)
		}
	}
}

// attrsOf is an element's attributes, each by its namespace and its name.
func attrsOf(e xml.StartElement) []xattr {
	out := make([]xattr, 0, len(e.Attr))
	for _, a := range e.Attr {
		name := a.Name.Local
		if a.Name.Space != "" {
			name = a.Name.Space + ":" + name
		}
		out = append(out, xattr{name, a.Value})
	}
	return out
}

// attr is the value of the attribute of that local name, whatever its
// namespace — Word's are in one of its own; "" when there is none.
func (n *xnode) attr(name string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.attrs {
		if a.name == name || strings.HasSuffix(a.name, ":"+name) {
			return a.val
		}
	}
	return ""
}

// child is the first element of that name under the element; nil when there is none.
func (n *xnode) child(name string) *xnode {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

// all lists the elements of that name under the element, in order.
func (n *xnode) all(name string) []*xnode {
	if n == nil {
		return nil
	}
	out := make([]*xnode, 0, len(n.kids))
	for _, k := range n.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

// find is the first element of that name in the document, in its order; nil when there is none.
func (n *xnode) find(name string) *xnode {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
		if got := k.find(name); got != nil {
			return got
		}
	}
	return nil
}

// words is the text written in the element and in all under it, in order. A
// phonetic guide — rPh — is not text of its own.
func (n *xnode) words() string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	n.writeWords(&sb)
	return sb.String()
}

// writeWords writes the text of an element and of all under it but a phonetic guide.
func (n *xnode) writeWords(sb *strings.Builder) {
	sb.WriteString(n.text.String())
	for _, k := range n.kids {
		if k.name != "rPh" {
			k.writeWords(sb)
		}
	}
}

// mdTable writes rows as a Markdown table: the first row is the header, and a
// row shorter than it is padded to its width.
func mdTable(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	width := max(len(rows[0]), 1)
	lines := make([]string, 0, len(rows)+1)
	lines = append(lines, mdRow(rows[0]))
	dashes := make([]string, width)
	for i := range dashes {
		dashes[i] = "---"
	}
	lines = append(lines, mdRow(dashes))
	for _, cells := range rows[1:] {
		lines = append(lines, mdRow(pad(cells, width)))
	}
	return strings.Join(lines, "\n")
}

// mdRow writes one row: its cells between pipes.
func mdRow(cells []string) string {
	return "| " + strings.Join(cells, " | ") + " |"
}

// pad is a row with empty cells up to a width.
func pad(cells []string, width int) []string {
	out := slices.Clone(cells)
	for len(out) < width {
		out = append(out, "")
	}
	return out
}

// cell is a value in a table: no line break, no pipe of its own.
func cell(value string) string {
	return strings.NewReplacer("\r", "", "\n", " ", "|", `\|`).Replace(strings.TrimSpace(value))
}

// unreadWarnings says what a reader counted and did not read, each once.
func unreadWarnings(unread map[string]int) []string {
	out := make([]string, 0, len(unread))
	for _, what := range sortedKeys(unread) {
		out = append(out, fmt.Sprintf("not read: %d %s", unread[what], what))
	}
	return out
}
