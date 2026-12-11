package okf

import (
	"strings"
	"testing"
	"unicode/utf8"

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
		assert.Equal(t, headingTitle, c.Heading, "a # inside a fence is not a heading")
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

// A `#` without a space after it is not a heading (CommonMark): the text stays text, and the body is one section.
func TestChunkBodyHeadingWithoutSpace(t *testing.T) {
	chunks := ChunkBody("#Title\n\nSome text.\n", DefaultChunkOptions())
	require.Len(t, chunks, 1)
	assert.Empty(t, chunks[0].Heading)
	assert.Equal(t, "#Title\n\nSome text.", chunks[0].Text)
	assert.Equal(t, chunks[0].Text, chunks[0].Input(), "no breadcrumb: the input is the text")
}

func TestChunkBodyCRLF(t *testing.T) {
	chunks := ChunkBody("# H\r\n\r\nFirst.\r\n\r\n## Sub\r\n\r\nSecond.\r\n", DefaultChunkOptions())
	require.Len(t, chunks, 1, "packed while under Min")
	assert.Equal(t, "H", chunks[0].Heading)
	assert.Equal(t, "First.\n\n## Sub\nSecond.", chunks[0].Text, "line endings are normalised, no carriage return is left")
}

func TestChunkBodyTildeFence(t *testing.T) {
	body := "# T\n\n~~~\n# not a heading\n~~~\n\n## Real\n\ntext\n"
	chunks := ChunkBody(body, DefaultChunkOptions())
	require.Len(t, chunks, 1)
	assert.Equal(t, "T", chunks[0].Heading, "the tilde fence keeps its `#` line")
	assert.Contains(t, chunks[0].Text, "## Real", "and the section after it is packed with the first")

	// An indented fence opens and closes on the same marker.
	indented := "# T\n\n   ```\n## inside\n```\n\n## Outside\n\ntext\n"
	chunks = ChunkBody(indented, DefaultChunkOptions())
	require.Len(t, chunks, 1)
	assert.Equal(t, "T", chunks[0].Heading)
}

// A paragraph longer than Max is cut at its last space before the limit, or at the limit itself on a rune boundary.
func TestChunkBodyOversizedParagraph(t *testing.T) {
	words := strings.Repeat("word ", 700) // one line of about 3500 bytes
	chunks := ChunkBody("# T\n\n"+words+"\n", DefaultChunkOptions())
	require.Greater(t, len(chunks), 2)
	for _, c := range chunks {
		assert.LessOrEqual(t, len(c.Text), 1400)
		assert.Equal(t, "T", c.Heading, "every piece keeps the breadcrumb of its section")
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	texts := make([]string, 0, len(chunks))
	for _, c := range chunks {
		texts = append(texts, c.Text)
	}
	assert.Equal(t, squash(words), squash(strings.Join(texts, " ")), "no word is lost between pieces")

	runes := strings.Repeat("ы", 1000) // 2000 bytes, no space at all
	chunks = ChunkBody("# T\n\n"+runes+"\n", DefaultChunkOptions())
	require.Len(t, chunks, 2)
	for _, c := range chunks {
		assert.LessOrEqual(t, len(c.Text), 1400)
		assert.True(t, utf8Valid(c.Text), "the cut lands on a rune boundary")
	}
	assert.Equal(t, runes, chunks[0].Text+chunks[1].Text, "and nowhere else")

	// Three-byte runes: 1400 bytes fall inside one, and the cut steps back to its start.
	wide := strings.Repeat("日", 1000) // 3000 bytes
	chunks = ChunkBody("# T\n\n"+wide+"\n", DefaultChunkOptions())
	require.Len(t, chunks, 3)
	for _, c := range chunks {
		assert.True(t, utf8Valid(c.Text), "the cut lands on a rune boundary")
	}
	assert.Equal(t, wide, chunks[0].Text+chunks[1].Text+chunks[2].Text)
	assert.Len(t, []rune(chunks[0].Text), 466, "1398 bytes: the last whole rune before the limit")
}

// A first rune wider than Max is a piece of its own, never cut: the call returns, every chunk ends
// with a whole rune (an invalid byte is one), and only a single rune stands wider than Max. A line
// with a space still cuts at the space.
func TestChunkBodyRuneWiderThanMax(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		min, max int
		want     []string
	}{
		{"a three-byte rune under Max 2", "あ", 1, 2, []string{"あ"}},
		{"a four-byte rune under Max 3", "\U0001F600", 1, 3, []string{"\U0001F600"}},
		{"a wide rune, then ASCII", "あx", 1, 2, []string{"あ", "x"}},
		{"an invalid byte under Max 2", "\x80\x80\x80", 1, 2, []string{"\x80", "\x80\x80"}},
		{"a line with a space cuts at the space", "ab cd", 1, 4, []string{"ab", "cd"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := ChunkBody(tc.body, ChunkOptions{Min: tc.min, Max: tc.max})
			texts := make([]string, 0, len(chunks))
			for i, c := range chunks {
				assert.Equal(t, i, c.Ord)
				texts = append(texts, c.Text)
				assert.Equal(t, utf8.ValidString(tc.body), utf8.ValidString(c.Text),
					"chunk %d: %d bytes, and the cut fell inside a rune", i, len(c.Text))
				if len(c.Text) > tc.max {
					assert.Equal(t, 1, utf8.RuneCountInString(c.Text), "chunk %d is wider than Max by more than one rune", i)
				}
			}
			assert.Equal(t, tc.want, texts, "the line is cut one whole rune at a time")
		})
	}
}

// Options that make no sense fall back to the measured ones.
func TestChunkOptions(t *testing.T) {
	body := "# H\n\n" + strings.Repeat("a b c\n\n", 400)
	want := ChunkBody(body, DefaultChunkOptions())
	for name, opt := range map[string]ChunkOptions{
		"none":          {},
		"max below min": {Min: 1400, Max: 700},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, want, ChunkBody(body, opt))
		})
	}
	assert.Equal(t, ChunkOptions{Min: 700, Max: 1400}, DefaultChunkOptions())
}

// The Outline is the chunker's cut of a body with byte offsets, the one definition of a section that an editor
// shares with ChunkBody: on a body as written, CRLF included, every offset lands where it says.
func TestSplitSectionsOffsets(t *testing.T) {
	for name, body := range map[string]string{
		"LF":   "# Title\n\nintro\n\n## Steps\n\ndo it\n\n### Step 1\n\nfirst\n\n## Notes\n\nkeep\n",
		"CRLF": "# Title\r\n\r\nintro\r\n\r\n## Steps\r\n\r\ndo it\r\n\r\n### Step 1\r\n\r\nfirst\r\n\r\n## Notes\r\n\r\nkeep\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			o := SplitSections(body)
			require.Equal(t, 4, o.Len(), "four headings, and no text before the first")
			var titles []string
			for i := range o.Len() {
				s := o.At(i)
				titles = append(titles, s.Title)
				assert.Equal(t, "#"+strings.Repeat("#", s.Level-1)+" "+s.Title, strings.TrimRight(body[s.Start:s.Start+s.HeadingLen], "\r\n"), "the heading line, as written")
			}
			assert.Equal(t, []string{headingTitle, "Steps", "Step 1", "Notes"}, titles, "in document order")
		})
	}
}

// An Outline names its sections the way a writer does, and tells where a section's own text ends and where the subtree under it ends.
func TestOutlineFindsAndEnds(t *testing.T) {
	body := "# Guide\n\nintro\n\n## Setup\n\na\n\n## Steps\n\nb\n\n### Step 1\n\nfirst\n\n### Step 2\n\nsecond\n\n## Notes\n\nkeep\n"
	o := SplitSections(body)
	assert.Equal(t, []string{"Guide", "Guide > Setup", "Guide > Steps", "Guide > Steps > Step 1", "Guide > Steps > Step 2", "Guide > Notes"}, o.Breadcrumbs())

	for name, want := range map[string]int{"Guide": 0, "guide": 0, "Setup": 1, "steps": 2, "Steps > Step 1": 3, "Guide > Steps > Step 1": 3, "Step 1": 3} {
		i, ok := o.Find(name)
		assert.True(t, ok, name)
		if ok {
			assert.Equal(t, want, i, name)
		}
	}
	for _, name := range []string{"", "Nothing", "Steps > Notes"} {
		_, ok := o.Find(name)
		assert.False(t, ok, name)
	}

	at := func(name string) int {
		i, ok := o.Find(name)
		require.True(t, ok, name)
		return i
	}
	// A replace touches the section's own text, up to its first subsection or the next heading; a delete takes the subsections with it.
	end, sub := o.End(at("Steps")), o.SubtreeEnd(at("Steps"))
	assert.Equal(t, "### Step 1", body[end:end+10])
	assert.Equal(t, "## Notes", body[sub:sub+8])
	assert.Equal(t, len(body), o.SubtreeEnd(at("Notes")), "the last section runs to the end")
	assert.True(t, strings.HasSuffix(body[:o.End(at("Guide"))], "intro\n\n"), "the title's own text ends at the next heading")
	assert.Equal(t, "b", strings.TrimSpace(body[o.End(at("Steps"))-len("b\n\n"):o.End(at("Steps"))]), "Steps' own text is the line before its subsection")

	// A heading in a code fence is text, and a name that is only in a fence is not found.
	fenced := SplitSections("# A\n\n```\n## not a heading\n```\n\n## B\n")
	assert.Equal(t, []string{"A", "A > B"}, fenced.Breadcrumbs())
	_, ok := fenced.Find("not a heading")
	assert.False(t, ok)
}

// FindAll lists every section a name addresses, so that an editor refuses an ambiguous name instead of taking the
// first match; Find answers the first of them.
func TestOutlineFindAll(t *testing.T) {
	o := SplitSections("# Guide\n\n## Setup\n\n### Notes\n\na\n\n## Steps\n\n### Notes\n\nb\n\n## Notes\n\nc\n")
	assert.Equal(t, []int{2, 4, 5}, o.FindAll("Notes"), "the bare text addresses three sections, at two levels")
	assert.Equal(t, []int{2, 4, 5}, o.FindAll("  notes "), "case and space do not count")
	assert.Equal(t, []int{2}, o.FindAll("Setup > Notes"))
	assert.Equal(t, []int{2}, o.FindAll("Guide > Setup > Notes"), "any end of a breadcrumb")
	assert.Equal(t, []int{4}, o.FindAll("Steps > Notes"))
	assert.Nil(t, o.FindAll("Nothing"))
	assert.Nil(t, o.FindAll(""))
	i, ok := o.Find("Notes")
	require.True(t, ok)
	assert.Equal(t, 2, i, "Find is the first, in document order")
}
