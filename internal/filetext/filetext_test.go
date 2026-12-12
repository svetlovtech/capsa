package filetext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// readBytes reads bytes as a document of their own size.
func readBytes(t *testing.T, name, mediaType string, data []byte) *Result {
	t.Helper()
	res, err := New(Options{}).Read(context.Background(), name, mediaType, bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	return res
}

// fixture reads a file of testdata as a document: its name, a media type, its bytes and its size.
func fixture(t *testing.T, name, mediaType string) *Result {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return readBytes(t, name, mediaType, data)
}

func fileBytes(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(data)
}

func TestTextIsReadAsItIs(t *testing.T) {
	cases := []struct{ name, file, mediaType string }{
		{"a TXT under its media type, CRLF and Cyrillic kept", "note.txt", "text/plain; charset=utf-8"},
		{"a TXT with no media type", "note.txt", ""},
		{"a Markdown file", "notes.md", "text/markdown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := fixture(t, c.file, c.mediaType)
			want := fileBytes(t, c.file)
			assert.Equal(t, want, res.Text)
			assert.Equal(t, want, res.Body())
			assert.Equal(t, utf8.RuneCountInString(want), res.Chars)
			assert.Equal(t, "txt", res.Reader)
			assert.Equal(t, Facts{Format: "text"}, res.Facts)
			assert.False(t, res.NoText)
			assert.Zero(t, res.Omitted)
			assert.Empty(t, res.Warnings)
		})
	}
}

func TestNoTextIsAResult(t *testing.T) {
	for _, file := range []string{"empty.txt", "blank.txt"} {
		t.Run(file, func(t *testing.T) {
			res := fixture(t, file, "text/plain")
			assert.True(t, res.NoText)
			assert.Empty(t, res.Text)
			assert.Zero(t, res.Chars)
			assert.Equal(t, NoTextNote, res.Body())
			assert.Equal(t, "txt", res.Reader)
			assert.Empty(t, res.Warnings)
		})
	}
}

func TestAPictureAnswersItsHeader(t *testing.T) {
	cases := []struct {
		file, format string
		width        int
		height       int
	}{
		{"red-3x2.png", "png", 3, 2},
		{"blue-4x2.jpg", "jpeg", 4, 2},
		{"yellow-2x5.gif", "gif", 2, 5},
		{"green-6x3.webp", "webp", 6, 3},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			res := fixture(t, c.file, "application/octet-stream")
			assert.True(t, res.NoText)
			assert.Equal(t, NoTextNote, res.Body())
			assert.Empty(t, res.Text)
			assert.Zero(t, res.Chars)
			assert.Equal(t, "image", res.Reader)
			assert.Equal(t, Facts{Format: c.format, Width: c.width, Height: c.height}, res.Facts)
			assert.Empty(t, res.Warnings)
		})
	}
}

func TestABrokenPictureIsAnError(t *testing.T) {
	_, err := New(Options{}).Read(context.Background(), "broken.png", "image/png",
		bytes.NewReader([]byte("\x89PNG\r\n\x1a\n\x01\x02\x03")), 11)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrUnsupported)
	assert.ErrorContains(t, err, "the picture's header cannot be read")
}

func TestAFormatNoReaderTakesIsRefusedByName(t *testing.T) {
	cases := []struct {
		name, mediaType, format string
		file                    string
		data                    []byte
	}{
		{"gzip by its mark", "application/gzip", "gzip", "notes.gz", []byte("\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03body")},
		{"a Word 97 document by its mark", "", "ole2", "letter.doc", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1body")},
		{"a bitmap by its mark", "image/bmp", "bmp", "logo.bmp", append([]byte("BM\x12\x00\x00\x00\x00\x00"), make([]byte, 20)...)},
		{"a RIFF container that is not a picture", "audio/wav", "binary", "voice.wav", append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 20)...)},
		{"bytes no text holds", "application/octet-stream", "binary", "blob", []byte{0, 1, 2, 3, 4, 5, 6, 7, 8}},
		{"UTF-16 by its mark", "text/plain", "utf-16", "note.txt", []byte("\xff\xfeH\x00i\x00")},
		{"a PDF by its bytes, the media type notwithstanding", "text/plain", "pdf", "note.txt", []byte("%PDF-1.7\n1 0 obj\n")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := New(Options{}).Read(context.Background(), c.file, c.mediaType, bytes.NewReader(c.data), int64(len(c.data)))
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrUnsupported)
			var refused *UnsupportedError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, c.format, refused.Format)
			assert.Equal(t, "no reader takes the format \""+c.format+"\": taken are txt, html, docx, xlsx, image", err.Error())
		})
	}
}

func TestTheTakenListNamesAReaderThatStands(t *testing.T) {
	_, err := New(Options{}).Read(context.Background(), "document", "", bytes.NewReader([]byte("\x1f\x8b")), 2)
	require.Error(t, err)
	var refused *UnsupportedError
	require.ErrorAs(t, err, &refused)
	for _, name := range refused.Taken {
		i := 0
		for _, e := range readers {
			if e.name == name {
				i++
			}
		}
		assert.Positive(t, i, "the list names a reader nothing takes: %s", name)
	}
}

func TestTheBytesDecideTheMediaTypeSays(t *testing.T) {
	res := readBytes(t, "scan.png", "image/png", []byte("not a picture, a text"))
	assert.Equal(t, "txt", res.Reader)
	assert.Equal(t, Facts{Format: "text"}, res.Facts)
	assert.Equal(t, []string{"the media type names png, the bytes are text"}, res.Warnings)

	res = fixture(t, "red-3x2.png", "application/pdf")
	assert.Equal(t, "image", res.Reader)
	assert.Equal(t, []string{"the media type names pdf, the bytes are png"}, res.Warnings)
}

func TestTheSizeBoundsWhatIsRead(t *testing.T) {
	res, err := New(Options{}).Read(context.Background(), "a.txt", "text/plain", strings.NewReader("abcdef"), 3)
	require.NoError(t, err)
	assert.Equal(t, "abc", res.Text)
	assert.Empty(t, res.Warnings)

	res, err = New(Options{}).Read(context.Background(), "a.txt", "text/plain", strings.NewReader("abc"), 10)
	require.NoError(t, err)
	assert.Equal(t, "abc", res.Text)
	assert.Equal(t, []string{"the body is 7 bytes shorter than its size"}, res.Warnings)

	res, err = New(Options{}).Read(context.Background(), "a.txt", "text/plain", strings.NewReader("abc"), -1)
	require.NoError(t, err)
	assert.Equal(t, "abc", res.Text)

	_, err = New(Options{}).Read(context.Background(), "a.txt", "text/plain", nil, 0)
	assert.EqualError(t, err, "no body to read")

	_, err = New(Options{}).Read(context.Background(), "a.txt", "text/plain", errReader{}, 3)
	assert.EqualError(t, err, "the document cannot be read: the pipe is closed")
}

// errReader fails on the first read.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("the pipe is closed") }

func TestACancelledContextIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(Options{}).Read(ctx, "a.txt", "text/plain", strings.NewReader("abc"), 3)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestTheBoundCutsAtAHeading(t *testing.T) {
	line := strings.Repeat("a", 99) + "\n"
	section := "# Heading\n\n" + strings.Repeat(line, 300)
	t.Run("a section that ends within the bound, and two behind it", func(t *testing.T) {
		text := section + "# Second\n\n" + strings.Repeat(line, 300) + "# Third\n\n" + strings.Repeat(line, 300)
		res := readBytes(t, "long.md", "text/markdown", []byte(text))
		assert.Equal(t, section, res.Text)
		assert.Equal(t, 2, res.Omitted)
		assert.Equal(t, len(text), res.Chars)
		assert.Equal(t, []string{"the text is over the bound of a concept's body and is cut at a heading: 2 more sections are left out"}, res.Warnings)
	})

	t.Run("a text at the bound stands whole", func(t *testing.T) {
		text := strings.Repeat("a", okf.GiantBodyBytes)
		res := readBytes(t, "long.txt", "text/plain", []byte(text))
		assert.Equal(t, text, res.Text)
		assert.Zero(t, res.Omitted)
		assert.Empty(t, res.Warnings)
	})

	t.Run("no heading behind the bound: a cut at the end of a line", func(t *testing.T) {
		text := strings.Repeat(line, 400)
		res := readBytes(t, "long.txt", "text/plain", []byte(text))
		assert.Equal(t, strings.Repeat(line, okf.GiantBodyBytes/100), res.Text)
		assert.Equal(t, 1, res.Omitted)
		assert.Equal(t, []string{"the text is over the bound of a concept's body and is cut at a line: the last section kept is left out in part, with 0 more"}, res.Warnings)
	})

	t.Run("one line wider than the bound: a rune is never cut", func(t *testing.T) {
		text := strings.Repeat("д", 20000)
		res := readBytes(t, "long.txt", "text/plain", []byte(text))
		assert.Equal(t, strings.Repeat("д", okf.GiantBodyBytes/2), res.Text)
		assert.True(t, utf8.ValidString(res.Text))
		assert.Equal(t, 20000, res.Chars)
		assert.Equal(t, 1, res.Omitted)
	})
}

func TestKindOfAndTheMarks(t *testing.T) {
	assert.Equal(t, "html", kindOf("Text/HTML; charset=UTF-8"))
	assert.Equal(t, "text", kindOf("text/plain"))
	assert.Empty(t, kindOf("application/octet-stream"))
	assert.Empty(t, kindOf(""))

	// A mark no text begins with: the words of a text are never a binary format's.
	for _, word := range []string{"BMW is a make of car.", "MZ was a schedule.", "BZh is not a level.", "PK of a note:", "GIF8 without a version"} {
		assert.Equal(t, "txt", sniff("note.txt", "text/plain", []byte(word)), word)
	}
}

func TestHTMLIsReadAsMarkdown(t *testing.T) {
	cases := []struct{ name, html, want string }{
		{"the page of the fixtures, its head not read", fileBytes(t, "page.html"), "# One\n\nHello."},
		{"headings in the document's order", "<h2>Two</h2><p>a</p><h3>Three</h3>", "## Two\n\na\n\n### Three"},
		{"emphasis, a link, a span of code", `<p>A <strong>bold</strong> and <em>italic</em> word, <a href="https://example.com/a (b)">a link</a> and <code>x+y</code>.</p>`, "A **bold** and *italic* word, [a link](https://example.com/a%20%28b%29) and `x+y`."},
		{"the space around an element stays outside it", "<p>a <em> spaced </em> b</p>", "a *spaced* b"},
		{"a bulleted list with a nested one, and an ordered one from five", `<ul><li>one</li><li>two<ul><li>nested</li></ul></li></ul><ol start="5"><li>five</li><li>six</li></ol>`, "- one\n- two\n  - nested\n\n5. five\n6. six"},
		{"a fenced block with its language, as written", "<pre><code class=\"language-go\">func  a() {\n\tx := 1\n}\n</code></pre>", "```go\nfunc  a() {\n\tx := 1\n}\n```"},
		{"a quote", "<blockquote><p>a<br>b</p><p>c</p></blockquote>", "> a\n> b\n>\n> c"},
		{"a table, a pipe in a cell escaped", "<table><thead><tr><th>Name</th><th>Value</th></tr></thead><tbody><tr><td>a</td><td>1 | 2</td></tr></tbody></table>", "| Name | Value |\n| --- | --- |\n| a | 1 \\| 2 |"},
		{"a text that would open a block of its own is escaped", "<p>1. not a list<br>- not either<br>#hashtag a_b [c]</p>", "1\\. not a list\n\\- not either\n\\#hashtag a\\_b \\[c\\]"},
		{"an image by its alternative text", `<p><img src="a b.png" alt="A picture"></p>`, "![A picture](a%20b.png)"},
		{"a link without a href is its text, one with no text its target, an anchor with no text nothing", "<p><a>x</a> <a href=\"https://example.com\"></a> <a href=\"#here\"></a>ok</p>", "x <https://example.com> ok"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := readBytes(t, "page.html", "text/html", []byte(c.html))
			assert.Equal(t, c.want, res.Text)
			assert.Equal(t, "html", res.Reader)
			assert.Equal(t, Facts{Format: "text"}, res.Facts)
			assert.Empty(t, res.Warnings)
		})
	}
}

func TestHTMLSaysWhatItDoesNotRead(t *testing.T) {
	res := readBytes(t, "page.html", "text/html", []byte("<html><head><title>Not read</title><style>p{}</style></head><body><p>a</p><script>x()</script><iframe src=\"x\"></iframe><input name=\"q\"><svg><text>s</text></svg><input name=\"r\"></body></html>"))
	assert.Equal(t, "a", res.Text)
	assert.Equal(t, []string{"not read: 1 element(s) iframe", "not read: 2 element(s) input", "not read: 1 element(s) svg"}, res.Warnings)
}

func TestHTMLKeepsEveryHeadingTillTheBound(t *testing.T) {
	var page strings.Builder
	page.WriteString("<html><body>")
	const headings = 60
	for i := 1; i <= headings; i++ {
		fmt.Fprintf(&page, "<h2>Heading %d</h2><p>%s</p>", i, strings.Repeat("word ", 150))
	}
	page.WriteString("</body></html>")
	res := readBytes(t, "many.html", "text/html", []byte(page.String()))
	in, omitted := strings.Count(res.Text, "\n## "), res.Omitted
	assert.Equal(t, headings, in+1+omitted, "a heading in the text, and a section left out for each behind the bound")
	assert.Positive(t, res.Omitted)
}
