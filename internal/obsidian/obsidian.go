// Package obsidian adapts an Obsidian vault to OKF at capsa's door: the wikilinks of a note become links an
// OKF consumer resolves, and the tags of a note's body go into its frontmatter.
//
// A vault is untrusted text and never a second format of storage. Convert answers an OKF bundle in memory —
// nothing of a vault is kept beside it — and the same vault is always the same bytes: the adapter reads no
// clock, so a second import of a vault, and an import of what an export wrote, change nothing.
package obsidian

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/okf"
)

// Actor is the name the adapter writes in a `generated.by` of its own: actor form (§7), as the linter reads it.
const Actor = "process:obsidian-import"

// Vault is what a directory holds, as the scan of the plain import reads it: every Markdown file with its
// content — the concepts, the files without a type, the reserved ones — and the other files by path alone.
type Vault struct {
	Notes  []File
	Assets []string
}

// File is one Markdown file of a vault; Path is its bundle-relative path.
type File struct {
	Path    string
	Content []byte
}

// Stats is what the adapter did. Counts alone: no name of a note and no text of a link is in it.
type Stats struct {
	// Converted is how many Markdown files were rewritten or kept as the bundle's own index.
	Converted int `json:"files_converted"`
	// Skipped is how many Markdown files are no concept: a name OKF reserves below the bundle root, or a
	// frontmatter that does not parse as a mapping.
	Skipped int `json:"files_skipped"`
	// LinksResolved counts the links rewritten to a path of the vault; an ambiguous one is in it and in
	// LinksAmbiguous. LinksUnresolved counts the links left as written: text, and never an edge.
	LinksResolved   int `json:"links_resolved"`
	LinksAmbiguous  int `json:"links_ambiguous"`
	LinksUnresolved int `json:"links_unresolved"`
	// Attachments counts the links to a file that is not Markdown: the path is written, the file is never stored.
	Attachments int `json:"attachments_skipped"`
	// Assets is how many files of the vault are not Markdown: an image, a PDF, a canvas. None is stored.
	Assets int `json:"assets_skipped"`
	// TagsMoved is how many tags the bodies held.
	TagsMoved int `json:"tags_moved"`
	// TypesGiven is how many notes gained the type Document.
	TypesGiven int `json:"types_given"`
	// KeysDropped is how many frontmatter keys were dropped: those of a block OKF-E004 refuses.
	KeysDropped int `json:"keys_dropped"`
}

// Convert turns a vault into an OKF bundle in memory. Every Markdown file is rewritten outside its code: a
// wikilink to a note of the vault becomes a link to the note's path from the bundle root, a tag of the body
// becomes an entry of the frontmatter's `tags`, and a frontmatter without a `type` gains `type: Document`.
// A file the adapter cannot read as OKF is left out and counted, with its error in the bundle for the linter.
func Convert(v Vault) (*okf.Bundle, Stats) {
	paths := make([]string, 0, len(v.Notes)+len(v.Assets))
	for _, f := range v.Notes {
		paths = append(paths, f.Path)
	}
	paths = append(paths, v.Assets...)
	ix := NewIndex(paths)
	b := &okf.Bundle{Assets: v.Assets}
	st := Stats{Assets: len(v.Assets)}
	for _, f := range v.Notes {
		out := convertFile(ix, f, &st)
		switch {
		case out.bad != nil:
			b.FileErrors = append(b.FileErrors, *out.bad)
		case out.reserved != nil:
			b.Reserved = append(b.Reserved, *out.reserved)
		default:
			b.Concepts = append(b.Concepts, out.concept)
		}
	}
	return b, st
}

// outcome is what became of one Markdown file: exactly one of its three fields is set.
type outcome struct {
	concept  *okf.Concept
	reserved *okf.ReservedFile
	bad      *okf.FileError
}

// convertFile converts one Markdown file of a vault.
func convertFile(ix *Index, f File, st *Stats) outcome {
	id, dir := okf.ConceptID(f.Path), path.Dir(f.Path)
	bom := strings.HasPrefix(string(f.Content), "\ufeff")
	raw := strings.TrimPrefix(string(f.Content), "\ufeff")
	front, rest, has := okf.SplitFrontmatter(raw)
	r := &rewriter{ix: ix, st: st, tags: map[string]bool{}}
	if has {
		rest = r.body(rest)
	} else {
		rest = r.body(raw)
	}
	text := func(s string) string {
		if bom {
			return "\ufeff" + s
		}
		return s
	}
	if !okf.IsConceptFile(f.Path) {
		// A name OKF reserves is never a concept. The bundle's own index keeps its block: it is where the
		// bundle's title and description are read. Below the root, OKF-E004 refuses the block.
		content := rest
		switch {
		case has && f.Path == "index.md":
			content = front.String() + rest
			st.Converted++
		case has:
			st.KeysDropped += frontKeys(front.Text())
			st.Skipped++
		default:
			st.Skipped++
		}
		return outcome{reserved: &okf.ReservedFile{Path: f.Path, Content: []byte(text(content))}}
	}
	var content string
	if has {
		block, err := r.frontmatter(front)
		if err != nil {
			st.Skipped++
			return outcome{bad: &okf.FileError{Path: f.Path, Err: fmt.Errorf("okf: bundle file %s: %w", f.Path, err), Content: f.Content}}
		}
		content = text(block + rest)
	} else {
		content = text(wrap(id, dir, rest, r.tags))
		r.st.TypesGiven++
	}
	c, err := okf.ParseConcept(id, dir, []byte(content))
	if err != nil {
		// A frontmatter the adapter wrote does not fail to parse; one kept as written cannot either, since
		// it was read as a mapping above.
		st.Skipped++
		return outcome{bad: &okf.FileError{Path: f.Path, Err: fmt.Errorf("okf: bundle file %s: %w", f.Path, err), Content: f.Content}}
	}
	st.Converted++
	return outcome{concept: c}
}

// wrap is a plain file (no frontmatter) as a concept: the shape okf.WrapDocument gives it, under the adapter's
// own name and with no clock. The body is the file as it is.
func wrap(id, dir, body string, tags map[string]bool) string {
	c := okf.WrapDocument(id, dir, []byte(body), time.Time{})
	c.Frontmatter["generated"] = map[string]any{"by": Actor}
	if len(tags) > 0 {
		c.Frontmatter["tags"] = sortedTags(tags)
	}
	head, err := yaml.Marshal(c.Frontmatter)
	if err != nil {
		panic("obsidian: wrap: " + err.Error()) // plain values and a list of strings
	}
	return "---\n" + string(head) + "---\n\n" + strings.TrimPrefix(body, "\n")
}

// sortedTags is a set of tags as a list, in byte order.
func sortedTags(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// frontKeys is how many keys a frontmatter block holds; zero for one that does not parse as a mapping.
func frontKeys(text string) int {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return 0
	}
	return len(doc.Content[0].Content) / 2
}

// crlf reports whether the block was written with CRLF line breaks.
func crlf(front okf.Frontmatter) bool { return strings.HasSuffix(front.Open, "\r\n") }
