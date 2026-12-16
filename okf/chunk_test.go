package okf

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

// Every line end is read as a line feed before anything is cut: a CRLF, a return doubled or tripled before
// its line feed — one pair at a time left the first of three on its line — and a lone carriage return, the
// break of a body written on an old Mac or by a tool that writes bare returns. No chunk carries a carriage
// return, and a body gives the chunks its own shape gives with a line feed in place of every line end.
func TestChunkBodyLoneCarriageReturn(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []Chunk
	}{
		{
			name: "a return tripled before its line feed",
			body: "0\r\r\r\n0",
			want: []Chunk{{Ord: 0, Text: "0\n\n\n0"}},
		},
		{
			name: "the line breaks of an old Mac",
			body: "# H\r\rFirst.\r\r## Sub\r\rSecond.\r",
			want: []Chunk{{Ord: 0, Heading: "H", Text: "First.\n\n## Sub\nSecond."}},
		},
		{
			name: "a return doubled before its line feed",
			body: "# H\r\r\n\r\r\nFirst.\r\r\n",
			want: []Chunk{{Ord: 0, Heading: "H", Text: "First."}},
		},
		{
			name: "returns before the first heading",
			body: "\r\r# H\r\rFirst.\r",
			want: []Chunk{{Ord: 0, Heading: "H", Text: "First."}},
		},
		{
			name: "line feeds and returns together",
			body: "First.\r\n\r# H\r\nSecond.\r\n",
			want: []Chunk{{Ord: 0, Text: "First.\n\n# H\nSecond."}},
		},
		{
			name: "a return before the spaces at the end of a heading's line",
			body: "First.\n\n# H\r \n\nSecond.\n",
			want: []Chunk{{Ord: 0, Text: "First.\n\n# H\nSecond."}},
		},
		{
			name: "a return before the closing hashes of a heading",
			body: "First.\n\n# H\r #\n\nSecond.\n",
			want: []Chunk{{Ord: 0, Text: "First.\n\n# H\n#\n\nSecond."}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunks := ChunkBody(tt.body, DefaultChunkOptions())
			assert.Equal(t, tt.want, chunks)
			for i, c := range chunks {
				assert.NotContains(t, c.Heading, "\r", "chunk %d's heading", i)
				assert.NotContains(t, c.Text, "\r", "chunk %d's text", i)
			}
			feeds := strings.ReplaceAll(strings.ReplaceAll(tt.body, "\r\n", "\n"), "\r", "\n")
			assert.Equal(t, ChunkBody(feeds, DefaultChunkOptions()), chunks, "every line end reads as a line feed")
		})
	}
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

type smokeChunkPin struct {
	chunks int
	digest string
}

// smokeChunkPins are the chunks of the smoke bundle's three concepts as the chunker cut them when they were
// pinned: none of the three carries a carriage return, so a change in how a line end is read must leave their
// chunks the same bytes. A digest is over every chunk's heading, a line feed and its text, in order.
var smokeChunkPins = map[string]smokeChunkPin{
	"deploys.md":            {chunks: 1, digest: "d88d58c1e1f7bf787c9a9dfd63b9e46e4efbc29f9eb440168faf73913b2826fc"},
	"harbor-lighthouse.md":  {chunks: 1, digest: "e48635057ff8cca759d6d54689f4865767e8817cb36c9ec6bda01e178af62f00"},
	"telemetry-pipeline.md": {chunks: 1, digest: "79f735e90d47df1c67eac0693e78ea2b38bd9ac3eb0f6717e0980dd9f3f88214"},
}

// The service chunks a concept's body, the frontmatter off: the smoke bundle's three files are read and cut
// that way and held to their pins — a body with no carriage return is cut as it always was.
func TestChunkBodySmokeBundleUnchanged(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(smokeChunkPins)) {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "testdata", "smoke", "concepts", name))
			require.NoError(t, err)
			concept, err := ParseConcept(strings.TrimSuffix(name, ".md"), "", raw)
			require.NoError(t, err)
			chunks := ChunkBody(concept.Body, DefaultChunkOptions())
			require.Len(t, chunks, smokeChunkPins[name].chunks)
			assert.Equal(t, smokeChunkPins[name].digest, chunkDigest(chunks))
		})
	}
}

// chunkDigest sums what the chunker answers: each chunk's heading, a line feed and its text, one after another.
func chunkDigest(chunks []Chunk) string {
	sum := sha256.New()
	for _, c := range chunks {
		sum.Write([]byte(c.Heading))
		sum.Write([]byte{'\n'})
		sum.Write([]byte(c.Text))
	}
	return hex.EncodeToString(sum.Sum(nil))
}
