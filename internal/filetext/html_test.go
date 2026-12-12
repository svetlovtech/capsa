package filetext

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// theRealPage is the DOM Standard as published: gzip-packed under testdata,
// byte for byte the page.
func theRealPage(t *testing.T) []byte {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "dom-spec.html.gz"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, f.Close()) })
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)
	data, err := io.ReadAll(zr)
	require.NoError(t, err)
	return data
}

var (
	atxLine     = regexp.MustCompile(`(?m)^#{1,6} .*$`)
	aLink       = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	punctuation = regexp.MustCompile("[\\`*~<>\"]")
)

// plainHeading is a heading's text as either side writes it: a link by its
// text, no mark, one space where several stand.
func plainHeading(s string) string {
	return strings.TrimSpace(collapse(punctuation.ReplaceAllString(aLink.ReplaceAllString(s, "$1"), "")))
}

func TestHTMLKeepsEveryHeadingOfARealPage(t *testing.T) {
	data := theRealPage(t)
	doc, err := html.Parse(bytes.NewReader(data))
	require.NoError(t, err)
	var want []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6' {
			want = append(want, plainHeading(rawText(n)))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	require.InDelta(t, 100, len(want), 10, "the page has about a hundred headings")

	d, err := readHTML(context.Background(), nil, &source{name: "dom.spec.whatwg.org", mediaType: "text/html", data: data})
	require.NoError(t, err)
	got := make([]string, 0, len(want))
	for _, line := range atxLine.FindAllString(d.text, -1) {
		got = append(got, plainHeading(strings.TrimLeft(line, "# ")))
	}
	assert.Equal(t, want, got)
}
