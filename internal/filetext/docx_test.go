package filetext

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// docxMediaType is the media type of a DOCX document.
const docxMediaType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// headingLines lists the lines of a text that open a heading.
func headingLines(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "#") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// A document of pandoc's writer — five headings, emphasis, a link, two lists,
// a quote, a table and a code block — is read as Markdown in its order.
func TestDOCXReadsAPandocDocument(t *testing.T) {
	res := fixture(t, "document.docx", docxMediaType)
	assert.Equal(t, "docx", res.Reader)
	assert.Equal(t, "zip", res.Facts.Format)
	assert.False(t, res.NoText)
	assert.Empty(t, res.Warnings, "nothing of this document is left unread")
	assert.Equal(t, []string{"# Document", "## Lists", "## A table", "## Code", "### The last heading"}, headingLines(res.Text))
	assert.Contains(t, res.Text, "\nA **bold** word, an *italic* one, a `code` run and [a link](https://example.com).\n")
	assert.Contains(t, res.Text, "\n- one\n- two\n  - two and a half\n- three\n")
	assert.Contains(t, res.Text, "\n- three\n\n1. first\n2. second\n")
	assert.Contains(t, res.Text, "\n> A quote of one line.\n")
	assert.Contains(t, res.Text, "\n| Name | Count |\n| --- | --- |\n| alpha | 1 |\n| beta | 2 |\n")
	assert.Contains(t, res.Text, "\n```\nfunc main() {\n    println(\"hi\")\n}\n```\n")
	assert.Contains(t, res.Text, "A paragraph with a pipe | and a star \\*.")
	assert.Equal(t, res.Text, strings.TrimRight(res.Text, "\n"), "the text ends with its last block")
}

// The archive's directory names it: a DOCX by its document part, any other archive "zip".
func TestAZipIsNamedByItsPart(t *testing.T) {
	assert.Equal(t, "docx", sniff("x.bin", "", docxBytes(t, "word/document.xml", "")))
	other := docxBytes(t, "content.xml", "<x/>")
	assert.Equal(t, "zip", sniff("notes.docx", docxMediaType, other))
	assert.Equal(t, "zip", sniff("x.zip", "application/zip", []byte("PK\x05\x06"+strings.Repeat("\x00", 18))))

	_, err := readRaw(t, other)
	var unsupported *UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, "zip", unsupported.Format)
	assert.Contains(t, unsupported.Taken, "docx")
}

// A document part that is not XML is an error that names no byte of it.
func TestADOCXWithoutADocumentIsRefused(t *testing.T) {
	_, err := readRaw(t, docxBytes(t, "word/document.xml", "<w:document><w:body><w:p>secret body"))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret body")
	assert.Contains(t, err.Error(), "cannot be parsed")

	_, err = readRaw(t, docxBytes(t, "word/document.xml", "<w:document/>"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no body")
}

// A paragraph of a style of a monospace font is a code block, and a run of
// that style inside a text is a span of code; what a run holds that Markdown
// does not is counted and said.
func TestDOCXReadsCodeAndSaysWhatItDoesNot(t *testing.T) {
	body := `<w:document xmlns:w="w"><w:body>` +
		`<w:p><w:pPr><w:pStyle w:val="SourceCode"/></w:pPr><w:r><w:t>a &lt; b</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="SourceCode"/></w:pPr><w:r><w:t>  c   d</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:rStyle w:val="VerbatimChar"/></w:rPr><w:t>x*2</w:t></w:r><w:r><w:t xml:space="preserve"> after </w:t></w:r>` +
		`<w:r><w:footnoteReference w:id="1"/></w:r><w:r><w:drawing/></w:r><w:r><w:sym/></w:r>` +
		`<w:hyperlink w:anchor="top"><w:r><w:t>up</w:t></w:r></w:hyperlink><w:r><w:t>.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:b/><w:i/></w:rPr><w:t>both</w:t></w:r><w:r><w:t> and </w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>a tab</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	styles := `<w:styles xmlns:w="w"><w:style w:styleId="SourceCode"><w:name w:val="Source Code"/></w:style>` +
		`<w:style w:styleId="VerbatimChar"><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr></w:style></w:styles>`
	res := readBytes(t, "notes.docx", docxMediaType, docxBytes(t,
		"word/document.xml", body, "word/styles.xml", styles))
	assert.Equal(t, "```\na < b\n  c   d\n```\n\n`x*2` after [up](#top).\n\n***both*** and a tab", res.Text)
	assert.Equal(t, []string{"not read: 1 footnotes", "not read: 1 pictures", "not read: 1 symbols"}, res.Warnings)
}

// readRaw reads bytes as a DOCX document, as Read answers them.
func readRaw(t *testing.T, data []byte) (*Result, error) {
	t.Helper()
	return New(Options{}).Read(t.Context(), "notes.docx", docxMediaType, bytes.NewReader(data), int64(len(data)))
}

// docxBytes makes a zip archive of the files given, each by its name and its content.
func docxBytes(t *testing.T, files ...string) []byte {
	t.Helper()
	require.Zero(t, len(files)%2, "a name and a content for each file")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < len(files); i += 2 {
		f, err := zw.Create(files[i])
		require.NoError(t, err)
		_, err = f.Write([]byte(files[i+1]))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}
