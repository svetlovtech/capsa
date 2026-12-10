package okf

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// queryRunes copies the bound of a search's query, service.MaxQueryRunes in
// internal/service/search.go, which this package cannot import: the two change
// together. It counts characters. A chunk is asked about again by its text, a
// search for more like it, so the longest chunk the chunker makes has to stay
// under it.
const queryRunes = 8192

// chunkTestBodies are the bodies the chunker's tests chunk, built as its
// tests build them. A test that chunks a longer body adds it here.
func chunkTestBodies() map[string]string {
	para := strings.Repeat("word ", 120) + "\n"
	return map[string]string{
		"packed small":     "# Service\n\nShort intro.\n\n## Deploy\n\n" + strings.Repeat("a", 600) + "\n\n## Rollback\n\n" + strings.Repeat("b", 600) + "\n",
		"packed large":     "# Service\n\n" + strings.Repeat("a", 1000) + "\n\n## Rollback\n\n" + strings.Repeat("b", 1000) + "\n",
		"long sections":    "# Run\n\n## Steps\n\n" + strings.Repeat(para+"\n", 6),
		"fences":           "# Title\n\n```bash\n# not a heading\n" + strings.Repeat("x", 2000) + "\n```\n\n" + strings.Repeat("ы", 1500) + "\n",
		"tilde fence":      "# T\n\n~~~\n# not a heading\n~~~\n\n## Real\n\ntext\n",
		"indented fence":   "# T\n\n   ```\n## inside\n```\n\n## Outside\n\ntext\n",
		"oversized line":   "# T\n\n" + strings.Repeat("word ", 700) + "\n",
		"no space in it":   "# T\n\n" + strings.Repeat("ы", 1000) + "\n",
		"three-byte runes": "# T\n\n" + strings.Repeat("日", 1000) + "\n",
		"many paragraphs":  "# H\n\n" + strings.Repeat("a b c\n\n", 400),
		"CRLF":             "# H\r\n\r\nFirst.\r\n\r\n## Sub\r\n\r\nSecond.\r\n",
		"no heading":       "#Title\n\nSome text.\n",
		"many sections":    strings.Repeat("# S\n\n"+strings.Repeat("c", 300)+"\n\n## T\n\n"+strings.Repeat("d", 100)+"\n\n", 30),
	}
}

// The longest chunk of the bodies the chunker's tests chunk is under the
// bound of a search's query, counted as the search counts it: characters,
// of the text a chunk stores and of what is embedded, its breadcrumb first.
func TestChunkLongestChunkUnderAQueryBound(t *testing.T) {
	longest, name := 0, ""
	for label, body := range chunkTestBodies() {
		for _, c := range ChunkBody(body, DefaultChunkOptions()) {
			require.LessOrEqual(t, utf8.RuneCountInString(c.Input()), queryRunes, "%s: a chunk is asked about again by its text", label)
			if n := utf8.RuneCountInString(c.Input()); n > longest {
				longest, name = n, label
			}
		}
	}
	t.Logf("the longest chunk is %d characters, of the body %q", longest, name)

	// A heading line is kept whole and never cut: a chunk over the bound has
	// a heading of its own length to blame, and no other way to grow.
	long := "# A\n\nabc\n\n## " + strings.Repeat("t", queryRunes) + "\n\nx\n"
	chunks := ChunkBody(long, DefaultChunkOptions())
	require.Len(t, chunks, 1)
	assert.Greater(t, utf8.RuneCountInString(chunks[0].Text), queryRunes)
}
