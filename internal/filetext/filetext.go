// Package filetext reads a document's text without a model.
//
// One door, Read: a name, a media type and the bytes answer the text as Markdown.
// TXT and Markdown are read as they are; HTML is read in the document's order —
// headings, paragraphs, lists, code, links, emphasis, quotes and tables, never
// the head — by golang.org/x/net/html; a DOCX and an XLSX by a reader of their
// own — every sheet a table of its header and its first rows, a cell at most
// 200 characters; a PDF by a command; a picture by its header alone. The
// format is read from the bytes' first eight bytes, a zip archive by the part
// that opens it; the media type and the name choose
// between two readers a mark leaves open — a text is HTML or plain — and never
// overrule the bytes. A format no reader takes is refused by name, the
// list of what is taken in the error. A picture, a scan and an empty file are a
// result — no text was read — never an error: the file is a document all the same.
//
// The bounds, each read from where it is defined and never a number by eye:
//
//   - What is read: the size given, and not a byte more.
//   - The text: okf.GiantBodyBytes, the size over which a body is larger than one
//     answer's budget. A longer text is cut at the last heading that starts
//     within the bound — the headings okf.SplitSections reads, the ones the
//     chunker cuts a body by — and the sections left out are counted in
//     Result.Omitted. When no heading starts within the bound, the first section
//     runs past it by itself: it is cut at the end of a line and counted among
//     those left out. A rune is never cut.
//   - A tree: 256 levels and 1,000,000 nodes — maxTreeDepth and maxTreeNodes in
//     tree.go. A document is a tree before it is a text — a DOCX and an XLSX
//     from their XML, an HTML page by golang.org/x/net/html — and a small
//     document names a huge one: a part of 6 MB names 2,000,000 elements. A
//     document whose tree is over either bound is refused whole, ErrTreeBound
//     naming the bound.
//
// No model is called, and no document leaves the process but a PDF — read by
// the command the administrator names, through a pipe and never a shell, in
// the time and the size its options give (pdf.go says their defaults). A scan
// — a PDF of no text layer — is no text read, never an error.
package filetext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// NoTextNote is what a concept's body says of a document no text was read from.
const NoTextNote = "no text was read"

// ErrUnsupported is answered for a document of a format no reader takes.
var ErrUnsupported = errors.New("no reader takes the format")

// UnsupportedError names the format of a document no reader takes and lists
// what is taken. The document's name is not in it: the caller has the name.
type unsupportedError struct {
	// Format is the format as the bytes name it, "binary" when no mark stands in them and they are not a text's.
	Format string
	// Taken names the readers that stand, in the order of the package's table.
	Taken []string
}

func (e *unsupportedError) Error() string {
	return ErrUnsupported.Error() + " " + strconv.Quote(e.Format) + ": taken are " + strings.Join(e.Taken, ", ")
}

func (e *unsupportedError) Unwrap() error { return ErrUnsupported }

// Sheet is one sheet of a workbook: its name and the count of its rows.
type sheet struct {
	Name string
	Rows int
}

// Facts are what a source says of itself, read from its bytes.
type facts struct {
	// Format is the format of the bytes' first eight bytes: "text", "zip", "pdf" or a picture's.
	Format string
	// Width and Height are a picture's, in pixels; both are 0 for any other document.
	Width  int
	Height int
	// Sheets are a workbook's, in the book's order; nil for any other document.
	Sheets []sheet
}

// Result is what a reader answers.
type result struct {
	// Text is the document's text as Markdown, cut by the bound; empty when no text was read.
	Text string
	// Chars is the count of the text's characters as it was read, before the bound's cut.
	Chars int
	// Reader names the reader that answered.
	Reader string
	// Time is how long the read took.
	Time time.Duration
	// Facts are what the source says of itself.
	Facts facts
	// NoText is true when nothing of the document is text: a picture, a scan, an empty file.
	NoText bool
	// Omitted counts the sections the bound left out, the one cut at a line among them; 0 when the whole text stands.
	Omitted int
	// Warnings say what was left out or stands odd.
	Warnings []string
}

// Body is the text a concept's body takes: the text read, or NoTextNote when nothing was.
func (res *result) Body() string {
	if res.NoText {
		return NoTextNote
	}
	return res.Text
}

// Options are a Reader's.
type Options struct {
	// PDFCommand names the program that reads a PDF: its words apart, never a
	// shell. Empty: pdftotext -layout - - when pdftotext is on the path, and
	// otherwise no PDF is read (ErrNoPDFReader).
	PDFCommand []string
	// NoPDFReader reads no PDF whatever stands on the path: the administrator
	// named no command, and the door that stores the file answers so rather
	// than read by a program nobody chose. It wins over pdftotext on the path,
	// and PDFCommand over it.
	NoPDFReader bool
	// PDFTimeout is how long the command may run; zero is the package's default.
	PDFTimeout time.Duration
	// PDFMaxBytes is the largest text the command may answer, the rest cut and
	// said in a warning; zero is the package's default.
	PDFMaxBytes int
}

// Reader reads a document's text, each format by its own reader behind the one Read.
type Reader struct {
	opts Options
}

// New makes a Reader.
func New(opts Options) *Reader { return &Reader{opts: opts} }

// source is a document as Read was given it, read whole.
type source struct {
	name      string
	mediaType string
	data      []byte
	size      int64
}

// draft is a reader's text before the bound: Markdown, and what the reader learnt of the source.
type draft struct {
	reader   string
	text     string
	facts    facts
	warnings []string
}

// readFunc reads the bytes of one format.
type readFunc func(ctx context.Context, r *Reader, src *source) (*draft, error)

// readerEntry is one line of what is taken.
type readerEntry struct {
	format string
	name   string
	read   readFunc
}

// readers is what is taken: the format as the bytes name it, the reader's name,
// the reader. The order is the order of a refusal's list.
var readers = []readerEntry{
	{"txt", "txt", readText},
	{"html", "html", readHTML},
	{"docx", "docx", readDOCX},
	{"xlsx", "xlsx", readXLSX},
	{"pdf", "pdf", readPDF},
	{"png", "image", readImage},
	{"jpeg", "image", readImage},
	{"gif", "image", readImage},
	{"webp", "image", readImage},
}

// Read reads a document: its name, its media type and its bytes — a reader of
// the size given. The bytes decide the format; a reader shorter than its size
// is a warning, and a longer one is read to its size.
func (r *Reader) Read(ctx context.Context, name, mediaType string, body io.Reader, size int64) (*result, error) {
	if body == nil {
		return nil, errors.New("no body to read")
	}
	started := time.Now()
	data, err := readAll(body, size)
	if err != nil {
		return nil, err
	}
	src := &source{name: name, mediaType: mediaType, data: data, size: size}
	res, err := r.dispatch(ctx, src)
	if err != nil {
		return nil, err
	}
	res.Time = time.Since(started)
	return res, nil
}

// readAll reads a body: its size when it is given, and not a byte more.
func readAll(body io.Reader, size int64) ([]byte, error) {
	if size >= 0 {
		body = io.LimitReader(body, size)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("the document cannot be read: %w", err)
	}
	return data, nil
}

// dispatch names the format and hands the bytes to their reader.
func (r *Reader) dispatch(ctx context.Context, src *source) (*result, error) {
	format := sniff(src.name, src.mediaType, src.data)
	i := slices.IndexFunc(readers, func(e readerEntry) bool { return e.format == format })
	if i < 0 {
		return nil, &unsupportedError{Format: format, Taken: taken()}
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("the document was not read: %w", err)
	}
	d, err := readers[i].read(ctx, r, src)
	if err != nil {
		return nil, err
	}
	d.facts.Format = ofBytes(format)
	if int64(len(src.data)) < src.size {
		d.warnings = append(d.warnings, fmt.Sprintf("the body is %d bytes shorter than its size", src.size-int64(len(src.data))))
	}
	d.warnings = append(d.warnings, contradiction(src.mediaType, format)...)
	return d.result(), nil
}

// taken names the readers that stand, each once, in the table's order.
func taken() []string {
	var out []string
	for _, e := range readers {
		if !slices.Contains(out, e.name) {
			out = append(out, e.name)
		}
	}
	return out
}

// ofBytes names a format as the first eight bytes do, before the media type and
// the name chose between two readers: the fact of a result.
func ofBytes(format string) string {
	switch format {
	case "txt", "html":
		return "text"
	case "docx", "xlsx", "zip":
		return "zip"
	}
	return format
}

// contradiction says when the media type names a format and the bytes are another.
// A media type that names none — empty, octet-stream, a bare "text" — says nothing.
func contradiction(mediaType, format string) []string {
	kind := kindOf(mediaType)
	if kind == "" || kind == "text" || kind == ofBytes(format) || kind == format {
		return nil
	}
	return []string{fmt.Sprintf("the media type names %s, the bytes are %s", kind, ofBytes(format))}
}

// result closes a draft: the count of its characters, the bound's cut, and the
// mark of a document no text was read from.
func (d *draft) result() *result {
	res := &result{
		Reader:   d.reader,
		Facts:    d.facts,
		NoText:   strings.TrimSpace(d.text) == "",
		Warnings: d.warnings,
	}
	if res.NoText {
		return res
	}
	res.Chars = utf8.RuneCountInString(d.text)
	kept, omitted, atHeading := cut(d.text)
	res.Text, res.Omitted = kept, omitted
	switch {
	case omitted == 0:
	case atHeading:
		res.Warnings = append(res.Warnings, fmt.Sprintf("the text is over the bound of a concept's body and is cut at a heading: %d more sections are left out", omitted))
	default:
		res.Warnings = append(res.Warnings, fmt.Sprintf("the text is over the bound of a concept's body and is cut at a line: the last section kept is left out in part, with %d more", omitted-1))
	}
	return res
}
