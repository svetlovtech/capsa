package store

// The unit tests of the cutting (CutLiteral, UnderPrefix): the cases of a line with its context, the file's
// line break, the limit and where a page stopped. They need no server.
import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// textsOf is the page's lines, in their order.
func textsOf(out []LiteralMatch) []string {
	texts := make([]string, len(out))
	for i := range out {
		texts[i] = out[i].Text
	}
	return texts
}

// The paths and the needle the cutting's cases repeat.
const (
	pathAMD  = "a.md"
	pathZMD  = "z.md"
	needleAB = "a.b"
)

func TestCutLiteralTakesLinesWithTheirContext(t *testing.T) {
	q := LiteralQuery{Needle: "CAPSA_EMBEDDINGS_MODEL", IgnoreCase: true, Context: 1}
	concepts := []LiteralConcept{
		{Key: "b/a.md", Path: pathAMD, Content: "---\ntitle: a\n---\nintro\nthe CAPSA_EMBEDDINGS_MODEL line\nafter\n"},
		{Key: "b/z.md", Path: pathZMD, Content: "nothing here"},
	}
	out, pos, more := CutLiteral(concepts, q, LiteralPos{}, 10)
	if assert.Len(t, out, 1) && assert.False(t, more) {
		assert.Equal(t, LiteralMatch{Path: pathAMD, Line: 5, Text: "the CAPSA_EMBEDDINGS_MODEL line", Before: []string{"intro"}, After: []string{"after"}, Pos: LiteralPos{Key: "b/a.md", Lines: 1}}, out[0])
		assert.Equal(t, 5, out[0].Line, "the frontmatter's lines are counted: the file's number, not a chunk's")
	}
	assert.Equal(t, LiteralPos{Key: "b/z.md", Lines: 0}, pos, "a page that ran through every concept ends after the last")

	// Case-sensitive, a metacharacter is itself: a dot is a dot.
	out, _, _ = CutLiteral([]LiteralConcept{{Key: "k", Path: "p", Content: "a.b\naxb\nA.B\n"}}, LiteralQuery{Needle: needleAB}, LiteralPos{}, 10)
	if assert.Len(t, out, 1) {
		assert.Equal(t, needleAB, out[0].Text)
	}
	for _, meta := range []string{"(", "*", needleAB, "[x]", `a|b`} {
		out, _, _ = CutLiteral([]LiteralConcept{{Key: "k", Path: "p", Content: "x " + meta + " y\nplain\n"}}, LiteralQuery{Needle: meta}, LiteralPos{}, 10)
		assert.Len(t, out, 1, "%q matches itself", meta)
	}
}

func TestCutLiteralStopsAtTheLimitAndSaysWhere(t *testing.T) {
	q := LiteralQuery{Needle: "n"}
	concepts := []LiteralConcept{
		{Key: "k1", Path: "p", Content: "n1\nn2\nn3\nn4\n"}, // four matching lines in one concept
		{Key: "k2", Path: "p2", Content: "n5\n"},
	}
	// The limit falls inside the first concept: two of its lines were shown.
	out, pos, more := CutLiteral(concepts, q, LiteralPos{}, 2)
	if assert.Len(t, out, 2) && assert.True(t, more) {
		assert.Equal(t, "n2", out[1].Text)
	}
	assert.Equal(t, LiteralPos{Key: "k1", Lines: 2}, pos)

	// The next page starts at that concept, drops those two lines and goes
	// on, into the concept after: three lines, and nothing is left.
	out, pos, more = CutLiteral(concepts, q, pos, 3)
	if assert.Len(t, out, 3) && assert.False(t, more) {
		assert.Equal(t, []string{"n3", "n4", "n5"}, []string{out[0].Text, out[1].Text, out[2].Text})
	}
	assert.Equal(t, LiteralPos{Key: "k2", Lines: 1}, pos)
	out, pos, more = CutLiteral(concepts[1:], q, pos, 3)
	assert.Empty(t, out)
	assert.Equal(t, LiteralPos{Key: "k2", Lines: 1}, pos)
	assert.False(t, more)

	// The limit falls between concepts: the one before is whole.
	_, pos, more = CutLiteral(concepts, q, LiteralPos{}, 4)
	assert.True(t, more)
	assert.Equal(t, LiteralPos{Key: "k1", Lines: 4}, pos)

	// Nothing matches: no line, no more.
	out, pos, more = CutLiteral(concepts, LiteralQuery{Needle: "zz"}, LiteralPos{}, 4)
	assert.Empty(t, out)
	assert.Equal(t, LiteralPos{Key: "k2", Lines: 0}, pos)
	assert.False(t, more)

	// No concept: nothing at all.
	out, pos, more = CutLiteral(nil, q, LiteralPos{}, 4)
	assert.Empty(t, out)
	assert.Equal(t, LiteralPos{}, pos)
	assert.False(t, more)
}

// The context is the file's: as many lines as it has on each side of the
// match, the frontmatter's among them, and a carriage return is not a line's.
func TestCutLiteralContextIsTheFiles(t *testing.T) {
	for _, context := range []int{0, 2, 5} {
		content := "---\r\ntype: Note\r\n---\r\n1\r\n2\r\nneedle\r\n4\r\n5\r\n6\r\n7\r\n"
		out, _, _ := CutLiteral([]LiteralConcept{{Key: "k", Path: "p", Content: content}}, LiteralQuery{Needle: "needle", Context: context}, LiteralPos{}, 9)
		if !assert.Len(t, out, 1) {
			continue
		}
		assert.Equal(t, "needle", out[0].Text, "no carriage return in a line")
		assert.Equal(t, 6, out[0].Line)
		assert.Len(t, out[0].Before, min(context, 5), "context %d: five lines are before the match", context)
		assert.Len(t, out[0].After, min(context, 4), "context %d: four are after it", context)
		if context == 2 {
			assert.Equal(t, []string{"1", "2"}, out[0].Before)
			assert.Equal(t, []string{"4", "5"}, out[0].After)
		}
		if context == 5 {
			assert.Equal(t, []string{"---", "1", "2"}, out[0].Before[2:], "the frontmatter's last line is context too")
		}
	}
}

// UnderPrefix ends a batch at the first concept not under the prefix: the
// paths are in the order of the keys, so none behind it is under it either.
func TestUnderPrefixEndsABatchAtTheFirstConceptBeyondIt(t *testing.T) {
	concepts := []LiteralConcept{{Path: "facts/a"}, {Path: "facts/b"}, {Path: "facts0/c"}, {Path: "g/d"}}
	assert.Equal(t, concepts, UnderPrefix(concepts, ""), "no prefix: the batch as it is")
	assert.Equal(t, concepts[:2], UnderPrefix(concepts, "facts/"))
	assert.Equal(t, concepts[:3], UnderPrefix(concepts, "f"))
	assert.Empty(t, UnderPrefix(concepts, "g/"))
}

// A page stopped at the limit answers the position behind the last line it
// showed, whichever concept's line met the limit; a cursor's skipped lines are
// counted with the shown ones.
func TestCutLiteralTheCutIsBehindTheLastLineShown(t *testing.T) {
	concepts := []LiteralConcept{
		{Key: "k1", Path: "p1", Content: "n1\nn2\nn3\n"}, // three lines hold the needle
		{Key: "k2", Path: "p2", Content: "still"},        // none does
		{Key: "k3", Path: "p3", Content: "n4\nn5\n"},
	}
	cases := []struct {
		name  string
		skip  LiteralPos
		limit int
		want  []string
		pos   LiteralPos
		more  bool
	}{
		{"the limit is met in a concept after one without a line", LiteralPos{}, 3,
			[]string{"n1", "n2", "n3"}, LiteralPos{Key: "k1", Lines: 3}, true},
		{"a cursor inside a concept, the limit met in a later concept", LiteralPos{Key: "k1", Lines: 1}, 2,
			[]string{"n2", "n3"}, LiteralPos{Key: "k1", Lines: 3}, true},
		{"a cursor inside a concept, the limit met inside it too", LiteralPos{Key: "k1", Lines: 1}, 1,
			[]string{"n2"}, LiteralPos{Key: "k1", Lines: 2}, true},
		{"a cursor naming a later concept drops nothing before it", LiteralPos{Key: "k3", Lines: 1}, 1,
			[]string{"n1"}, LiteralPos{Key: "k1", Lines: 1}, true},
		{"a whole concept dropped, the limit met inside the next", LiteralPos{Key: "k1", Lines: 3}, 1,
			[]string{"n4"}, LiteralPos{Key: "k3", Lines: 1}, true},
		{"a cursor naming a later concept: its line is dropped, the page runs through", LiteralPos{Key: "k3", Lines: 1}, 9,
			[]string{"n1", "n2", "n3", "n5"}, LiteralPos{Key: "k3", Lines: 2}, false},
		{"a cursor counting more lines than its concept has", LiteralPos{Key: "k1", Lines: 9}, 9,
			[]string{"n4", "n5"}, LiteralPos{Key: "k3", Lines: 2}, false},
		{"a cursor naming no concept of the page", LiteralPos{Key: "k9", Lines: 1}, 9,
			[]string{"n1", "n2", "n3", "n4", "n5"}, LiteralPos{Key: "k3", Lines: 2}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, pos, more := CutLiteral(concepts, LiteralQuery{Needle: "n"}, c.skip, c.limit)
			assert.Equal(t, c.want, textsOf(out))
			assert.Equal(t, c.pos, pos)
			if c.more {
				assert.True(t, more, "a next page follows")
			} else {
				assert.False(t, more, "the page ran through")
			}
		})
	}
}

// Each line carries the position behind it — a next page starts there — and
// the cursor's skipped lines are counted before the shown ones.
func TestCutLiteralALineCarriesThePositionBehindIt(t *testing.T) {
	concepts := []LiteralConcept{
		{Key: "k1", Path: "p1", Content: "x\nn1\nn2\ny\nn3\n"},
		{Key: "k2", Path: "p2", Content: "n4\n"},
	}
	out, pos, more := CutLiteral(concepts, LiteralQuery{Needle: "n"}, LiteralPos{Key: "k1", Lines: 1}, 9)
	if assert.Len(t, out, 3) {
		assert.Equal(t, []string{"n2", "n3", "n4"}, textsOf(out))
		assert.Equal(t, []LiteralPos{{Key: "k1", Lines: 2}, {Key: "k1", Lines: 3}, {Key: "k2", Lines: 1}}, []LiteralPos{out[0].Pos, out[1].Pos, out[2].Pos})
	}
	assert.False(t, more)
	assert.Equal(t, LiteralPos{Key: "k2", Lines: 1}, pos, "a page that ran through ends behind its last concept")
}

// A line carries its own concept's staleness, whoever's line cut the page.
func TestCutLiteralALineCarriesItsConceptsStaleness(t *testing.T) {
	early, late := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	concepts := []LiteralConcept{
		{Key: "k1", Path: "p1", Content: "n1\nn2\n", StaleAfter: &late},
		{Key: "k2", Path: "p2", Content: "n3\n", StaleAfter: &early, StaleMalformed: true},
	}
	q := LiteralQuery{Needle: "n"}
	out, pos, more := CutLiteral(concepts, q, LiteralPos{}, 2)
	if assert.Len(t, out, 2) && assert.True(t, more) {
		for _, m := range out {
			assert.Equal(t, &late, m.StaleAfter)
			assert.False(t, m.StaleMalformed)
			assert.False(t, m.StaleAt(now), "stale from June: not yet")
		}
	}
	assert.Equal(t, LiteralPos{Key: "k1", Lines: 2}, pos)

	// The next page takes the stale concept's line with its staleness.
	out, _, more = CutLiteral(concepts[1:], q, pos, 2)
	if assert.Len(t, out, 1) {
		assert.Equal(t, &early, out[0].StaleAfter)
		assert.True(t, out[0].StaleMalformed)
		assert.True(t, out[0].StaleAt(now))
	}
	assert.False(t, more)
}
