package okf

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChunkBodyPacksSmallSections(t *testing.T) {
	small := "# Service\n\nShort intro.\n\n## Deploy\n\n" + strings.Repeat("a", 600) + "\n\n## Rollback\n\n" + strings.Repeat("b", 600) + "\n"
	chunks := ChunkBody(small, DefaultChunkOptions())
	require.Len(t, chunks, 1, "sections under Min are packed in document order while the chunk fits Max")
	assert.Equal(t, "Service", chunks[0].Heading)
	assert.Contains(t, chunks[0].Text, "Short intro.")
	assert.Contains(t, chunks[0].Text, "## Deploy", "a packed section keeps its heading line")
	assert.Contains(t, chunks[0].Text, "## Rollback")

	large := "# Service\n\n" + strings.Repeat("a", 1000) + "\n\n## Rollback\n\n" + strings.Repeat("b", 1000) + "\n"
	chunks = ChunkBody(large, DefaultChunkOptions())
	require.Len(t, chunks, 2)
	assert.Equal(t, "Service", chunks[0].Heading)
	assert.Equal(t, "Service > Rollback", chunks[1].Heading)
	assert.Equal(t, "Service\n"+chunks[0].Text, chunks[0].Input())
}

func TestChunkBodySplitsLongSections(t *testing.T) {
	para := strings.Repeat("word ", 120) + "\n" // ~600 bytes
	body := "# Run\n\n## Steps\n\n" + strings.Repeat(para+"\n", 6)
	chunks := ChunkBody(body, DefaultChunkOptions())
	require.Greater(t, len(chunks), 2)
	for _, c := range chunks {
		assert.LessOrEqual(t, len(c.Text), 1400, "no chunk exceeds Max: %d", len(c.Text))
		assert.Equal(t, "Run > Steps", c.Heading, "every piece keeps the breadcrumb of its section")
	}
	texts := make([]string, 0, len(chunks))
	for _, c := range chunks {
		texts = append(texts, c.Text)
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	assert.Equal(t, squash(strings.Repeat(para+"\n", 6)), squash(strings.Join(texts, "\n\n")), "no text is lost between pieces")
}

func TestChunkBodyFencesAndOversizedLines(t *testing.T) {
	body := "# Title\n\n```bash\n# not a heading\n" + strings.Repeat("x", 2000) + "\n```\n\n" + strings.Repeat("ы", 1500) + "\n"
	chunks := ChunkBody(body, DefaultChunkOptions())
	require.Greater(t, len(chunks), 1)
	for _, c := range chunks {
		assert.Equal(t, "Title", c.Heading, "a # inside a fence is not a heading")
		assert.LessOrEqual(t, len(c.Text), 1400+350, "a tiny cut tail may be attached to its neighbour")
		assert.True(t, utf8Valid(c.Text), "cuts land on rune boundaries")
	}
	assert.Empty(t, ChunkBody("", DefaultChunkOptions()), "an empty body has no chunks")
}

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == '\uFFFD' {
			return false
		}
	}
	return true
}
