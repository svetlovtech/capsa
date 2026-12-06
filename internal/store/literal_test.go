package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCutLiteralTakesLinesWithTheirContext(t *testing.T) {
	q := LiteralQuery{Needle: "CAPSA_EMBEDDINGS_MODEL", IgnoreCase: true, Context: 1}
	chunks := []literalChunk{
		{Key: "b/a.md", Path: "a.md", Ord: 0, Text: "intro\nthe CAPSA_EMBEDDINGS_MODEL line\nafter\n"},
		{Key: "b/a.md", Path: "a.md", Ord: 1, Text: "capsa_embeddings_model again\nlast\n"},
		{Key: "b/z.md", Path: "z.md", Ord: 0, Text: "nothing here"},
	}
	out, pos, more := cutLiteral(chunks, q, LiteralPos{}, 10)
	if assert.Len(t, out, 2) && assert.False(t, more) {
		assert.Equal(t, LiteralMatch{Path: "a.md", Line: 2, Text: "the CAPSA_EMBEDDINGS_MODEL line", Before: []string{"intro"}, After: []string{"after"}, Pos: LiteralPos{Key: "b/a.md", Lines: 1}}, out[0])
		assert.Equal(t, LiteralPos{Key: "b/a.md", Ord: 1, Lines: 1}, out[1].Pos, "a line carries the position behind it: its chunk and how many of its lines were shown")
		assert.Equal(t, "capsa_embeddings_model again", out[1].Text, "the folding found the lower-cased line")
		assert.Equal(t, 1, out[1].Line, "before it is placed, a line is its chunk's")
		assert.Nil(t, out[1].Before)
	}
	assert.Equal(t, LiteralPos{Key: "b/z.md", Ord: 0, Lines: 0}, pos, "a page that ran through every chunk ends after the last")

	// Case-sensitive, a metacharacter is itself: a dot is a dot.
	out, _, _ = cutLiteral([]literalChunk{{Key: "k", Path: "p", Text: "a.b\naxb\nA.B\n"}}, LiteralQuery{Needle: "a.b"}, LiteralPos{}, 10)
	if assert.Len(t, out, 1) {
		assert.Equal(t, "a.b", out[0].Text)
	}
	for _, meta := range []string{"(", "*", "a.b", "[x]", `a|b`} {
		out, _, _ = cutLiteral([]literalChunk{{Key: "k", Path: "p", Text: "x " + meta + " y\nplain\n"}}, LiteralQuery{Needle: meta}, LiteralPos{}, 10)
		assert.Len(t, out, 1, "%q matches itself", meta)
	}
}

func TestCutLiteralStopsAtTheLimitAndSaysWhere(t *testing.T) {
	q := LiteralQuery{Needle: "n"}
	chunks := []literalChunk{
		{Key: "k1", Path: "p", Ord: 0, Text: "n1\nn2\nn3\nn4\n"}, // four lines in one chunk
		{Key: "k1", Path: "p", Ord: 1, Text: "n5\n"},
	}
	// The limit falls inside the first chunk: two of its lines were shown.
	out, pos, more := cutLiteral(chunks, q, LiteralPos{}, 2)
	if assert.Len(t, out, 2) && assert.True(t, more) {
		assert.Equal(t, "n2", out[1].Text)
	}
	assert.Equal(t, LiteralPos{Key: "k1", Ord: 0, Lines: 2}, pos)

	// The next page starts at that chunk, drops those two lines and goes on,
	// into the chunk after: three lines, and nothing is left.
	out, pos, more = cutLiteral(chunks, q, pos, 3)
	if assert.Len(t, out, 3) && assert.False(t, more) {
		assert.Equal(t, []string{"n3", "n4", "n5"}, []string{out[0].Text, out[1].Text, out[2].Text})
	}
	assert.Equal(t, LiteralPos{Key: "k1", Ord: 1, Lines: 1}, pos)
	out, pos, more = cutLiteral(chunks[1:], q, pos, 3)
	assert.Empty(t, out)
	assert.Equal(t, LiteralPos{Key: "k1", Ord: 1, Lines: 1}, pos)
	assert.False(t, more)

	// The limit falls between chunks: the chunk before is whole.
	_, pos, more = cutLiteral(chunks, q, LiteralPos{}, 4)
	assert.True(t, more)
	assert.Equal(t, LiteralPos{Key: "k1", Ord: 0, Lines: 4}, pos)

	// Nothing matches: no line, no more.
	out, pos, more = cutLiteral(chunks, LiteralQuery{Needle: "zz"}, LiteralPos{}, 4)
	assert.Empty(t, out)
	assert.Equal(t, LiteralPos{Key: "k1", Ord: 1, Lines: 0}, pos)
	assert.False(t, more)

	// No chunk: nothing at all.
	out, pos, more = cutLiteral(nil, q, LiteralPos{}, 4)
	assert.Empty(t, out)
	assert.Equal(t, LiteralPos{}, pos)
	assert.False(t, more)
}

func TestCutLiteralContextIsBoundedByTheChunk(t *testing.T) {
	for _, context := range []int{0, 2, 5} {
		chunk := literalChunk{Key: "k", Path: "p", Text: "1\r\n2\r\nneedle\r\n4\r\n5\r\n6\r\n7\r\n"}
		out, _, _ := cutLiteral([]literalChunk{chunk}, LiteralQuery{Needle: "needle", Context: context}, LiteralPos{}, 9)
		if !assert.Len(t, out, 1) {
			continue
		}
		assert.Equal(t, "needle", out[0].Text, "no carriage return in a line")
		assert.Equal(t, min(context, 2), len(out[0].Before), "context %d: two lines are before the match", context)
		assert.Equal(t, min(context, 4), len(out[0].After), "context %d: four are after it", context)
		if context == 2 {
			assert.Equal(t, []string{"1", "2"}, out[0].Before)
			assert.Equal(t, []string{"4", "5"}, out[0].After)
		}
	}
}

func TestPlaceLiteralCountsFromTheConceptsContent(t *testing.T) {
	content := "---\ntitle: t\n---\nfirst\nsecond\nthird\nfourth\n"
	body := "first\nsecond\nthird\nfourth\n"
	chunks := []literalChunk{
		{Key: "k", Path: "p", Ord: 0, Text: "first\nsecond\n"},
		{Key: "k", Path: "p", Ord: 1, Text: "third\nfourth\n"},
		{Key: "k", Path: "p", Ord: 2, Text: "again second\n"},
	}
	// three matches: one in each chunk, in the order of their chunks.
	build := func() []LiteralMatch {
		second, _, _ := cutLiteral(chunks[:1], LiteralQuery{Needle: "second"}, LiteralPos{}, 9)
		third, _, _ := cutLiteral(chunks[1:2], LiteralQuery{Needle: "third"}, LiteralPos{}, 9)
		again, _, _ := cutLiteral(chunks[2:], LiteralQuery{Needle: "second"}, LiteralPos{}, 9)
		third[0].chunk, again[0].chunk = 1, 2 // each was the first of what it was cut from
		return []LiteralMatch{second[0], third[0], again[0]}
	}
	matches := build()
	placeLiteral(matches, chunks, "k", content, body)
	assert.Equal(t, []int{5, 6, 1}, []int{matches[0].Line, matches[1].Line, matches[2].Line}, "the frontmatter's three lines are counted, then the body's; a text the body lacks keeps its chunk's line")

	// Two lines of one chunk are both placed: a chunk is looked for once.
	both, _, _ := cutLiteral(chunks[:1], LiteralQuery{Needle: "second"}, LiteralPos{}, 9)
	both = append(both, func() LiteralMatch {
		first, _, _ := cutLiteral(chunks[:1], LiteralQuery{Needle: "first"}, LiteralPos{}, 9)
		return first[0]
	}())
	placeLiteral(both, chunks, "k", content, body)
	assert.Equal(t, []int{5, 4}, []int{both[0].Line, both[1].Line}, "the second line of the chunk and then its first")

	// A body that is not the content's: the chunk's place in the body alone.
	matches = build()
	placeLiteral(matches, chunks, "k", "other", body)
	assert.Equal(t, []int{2, 3, 1}, []int{matches[0].Line, matches[1].Line, matches[2].Line})
}
