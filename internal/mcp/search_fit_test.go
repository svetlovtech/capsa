package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
)

// openedAnswer is a search answer whose hits are opened, as openDocuments leaves it — without a store:
// a path-only hit and its read for each text, in order, every hit marked opened, each document whole
// to open_bytes. Fitting asks a server for its byte budget alone.
func openedAnswer(texts ...string) *searchOutput {
	wide := &Server{opts: Options{MaxResultBytes: DefaultMaxResultBytes}}
	keep := searchshape.Projection([]string{searchshape.FieldPath, "score"})
	out := &searchOutput{}
	out.Mode = "hybrid"
	for i, text := range texts {
		path := "notes/beacon-" + pad(i)
		out.Hits = append(out.Hits, searchshape.NewHit(&service.Hit{Bundle: opsBundle, Path: path, Score: float32(len(texts) - i)}, keep))
		out.Hits[i].Opened = true
		out.docs = append(out.docs, openDoc{hit: i, d: &readDoc{base: conceptOutput{Bundle: opsBundle, Path: path, Type: "Note",
			Title: "Beacon " + pad(i), Status: "stable", TrustTier: "checked"}, text: text, limit: defaultOpenBytes}})
		out.Documents = append(out.Documents, wide.cutDocument(out.docs[i].d, defaultOpenBytes))
	}
	return out
}

// copyOf is the answer with its hits and its documents of their own: a fitting changes them.
func copyOf(out *searchOutput) *searchOutput {
	c := *out
	c.Hits, c.Documents = slices.Clone(out.Hits), slices.Clone(out.Documents)
	return &c
}

// cutTo is the answer as the fitting measures a candidate: every document cut to n bytes, the first keep
// standing with their hits, and a hit beyond keep without its mark.
func cutTo(s *Server, out *searchOutput, n, keep int) *searchOutput {
	c := *copyOf(out)
	c.Truncated = true // a fitted answer says so
	c.Documents = c.Documents[:keep]
	for i := range c.Documents {
		if c.docs[i].d != nil {
			c.Documents[i] = s.cutDocument(c.docs[i].d, n)
		}
	}
	unmarked(c.Hits, out.docs, keep)
	return &c
}

// openedMarks says which hits carry opened.
func openedMarks(out *searchOutput) []bool {
	marks := make([]bool, len(out.Hits))
	for i := range out.Hits {
		marks[i] = out.Hits[i].Opened
	}
	return marks
}

// The cap is the longest under which the answer fits, at a document's end too. There the window's keys go
// (next_offset, content_bytes) and the answer is smaller than a byte before the end: a search by halves over
// the whole range may step over every fitting cap. Two documents, 270 and 3,000 bytes, under a budget at the
// short one's end — where a byte less stands over — with room for a few bytes more or for none.
func TestFitDocumentsFindsTheCapAtADocumentsEnd(t *testing.T) {
	answer := openedAnswer(strings.Repeat("a", 270), strings.Repeat("b", 3000))
	wide := &Server{opts: Options{MaxResultBytes: DefaultMaxResultBytes}}
	before, at := jsonBytes(cutTo(wide, answer, 269, 2)), jsonBytes(cutTo(wide, answer, 270, 2))
	require.Less(t, at, before, "at a document's end the answer is smaller than a byte before it")
	for _, room := range []int{0, 10} {
		s := &Server{opts: Options{MaxResultBytes: at + room}}
		longest := 0
		for n := minOpenBytes; n <= defaultOpenBytes; n++ {
			if s.fits(cutTo(s, answer, n, 2)) {
				longest = n
			}
		}
		require.Equal(t, 270+room, longest, "room %d: the fitting caps end where the budget does", room)
		out := copyOf(answer)
		s.fitSearch(out)
		require.Len(t, out.Documents, 2, "room %d: a cap fits both, none goes", room)
		assert.Equal(t, false, out.Documents[0].Truncated, "room %d: the short one is whole", room)
		assert.Zero(t, out.Documents[0].NextOffset)
		assert.Equal(t, longest, len(out.Documents[1].Content), "room %d: the long one is cut to the longest cap that fits", room)
		assert.Equal(t, true, out.Documents[1].Truncated)
		assert.True(t, s.fits(out), "room %d", room)
		assert.Equal(t, []bool{true, true}, openedMarks(out), "room %d", room)
	}
}

// When no cap stands under every document, those cut to the least go from the end: the longest prefix that
// fits stays, cut to that cap — not whole to open_bytes, which would stand nowhere — and the hits that lost
// their document carry no mark.
func TestFitDocumentsDropsFromTheLeastCap(t *testing.T) {
	answer := openedAnswer(strings.Repeat("a", 3000), strings.Repeat("b", 3000), strings.Repeat("c", 3000), strings.Repeat("d", 3000))
	wide := &Server{opts: Options{MaxResultBytes: DefaultMaxResultBytes}}
	// A budget one byte under the four at the least cap: no cap stands under four documents of 3,000 bytes.
	s := &Server{opts: Options{MaxResultBytes: jsonBytes(cutTo(wide, answer, minOpenBytes, 4)) - 1}}
	standing := 0
	for keep := 1; keep <= 4; keep++ {
		if s.fits(cutTo(s, answer, minOpenBytes, keep)) {
			standing = keep
		}
	}
	require.GreaterOrEqual(t, standing, 2, "the least cap stands under more than one")
	out := copyOf(answer)
	s.fitSearch(out)
	require.Len(t, out.Documents, standing, "the most that stand at the least cap, and no fewer")
	for i, doc := range out.Documents {
		assert.Equal(t, minOpenBytes, len(doc.Content), "document %d is cut to the least cap", i)
		assert.Equal(t, true, doc.Truncated, "document %d keeps the way on", i)
	}
	assert.Equal(t, slices.Repeat([]bool{true}, standing), openedMarks(out)[:standing], "a hit whose document stands carries opened")
	assert.NotContains(t, openedMarks(out)[standing:], true, "a hit that lost its document is not opened")
	assert.Len(t, out.Hits, 4, "no hit goes for a document")
	assert.True(t, s.fits(out))
}

// A hit whose document went is measured without its mark, as it will be answered: under a budget that holds
// one document with its hit marked and the next hit not, one stands — measured with the second mark still on,
// none would.
func TestFitDocumentsMeasuresACandidateAsItIsAnswered(t *testing.T) {
	answer := openedAnswer(strings.Repeat("a", 100), strings.Repeat("b", 100))
	wide := &Server{opts: Options{MaxResultBytes: DefaultMaxResultBytes}}
	s := &Server{opts: Options{MaxResultBytes: jsonBytes(cutTo(wide, answer, minOpenBytes, 1))}}
	require.False(t, s.fits(cutTo(s, answer, minOpenBytes, 2)), "the budget holds both nowhere")
	out := copyOf(answer)
	s.fitSearch(out)
	require.Len(t, out.Documents, 1, "the one the budget holds exactly, as it is answered")
	assert.Equal(t, []bool{true, false}, openedMarks(out))
	assert.True(t, s.fits(out))
}

// open_bytes under minOpenBytes is the cap's floor: the fitting only ever cuts, and a call that asked for
// 100 bytes is answered with no window of 256. Four documents of 3,000 bytes opened to 100, under a budget
// that holds three windows of 100 and four nowhere — three stand at 100, where the floor of minOpenBytes
// stood under two alone, each wider than the call asked for.
func TestFitDocumentsStaysWithinTheLimitAsked(t *testing.T) {
	const asked = 100
	answer := openedAnswer(strings.Repeat("a", 3000), strings.Repeat("b", 3000), strings.Repeat("c", 3000), strings.Repeat("d", 3000))
	wide := &Server{opts: Options{MaxResultBytes: DefaultMaxResultBytes}}
	for i := range answer.docs {
		answer.docs[i].d.limit = asked // as openDocuments opens them: every document to open_bytes
		answer.Documents[i] = wide.cutDocument(answer.docs[i].d, asked)
	}
	s := &Server{opts: Options{MaxResultBytes: jsonBytes(cutTo(wide, answer, asked, 3))}}
	require.True(t, s.fits(cutTo(s, answer, asked, 3)), "the budget holds three windows of the limit asked")
	require.False(t, s.fits(cutTo(s, answer, asked, 4)), "and four nowhere")
	require.False(t, s.fits(cutTo(s, answer, minOpenBytes, 3)), "three at minOpenBytes stand over it")
	out := copyOf(answer)
	s.fitSearch(out)
	require.Len(t, out.Documents, 3, "the most that stand at the limit asked, and none cut wider")
	for i, doc := range out.Documents {
		assert.Equal(t, asked, len(doc.Content), "document %d is cut to the limit asked", i)
		assert.Equal(t, true, doc.Truncated, "document %d keeps the way on", i)
	}
	assert.Equal(t, []bool{true, true, true, false}, openedMarks(out), "a hit that lost its document is not opened")
	assert.Len(t, out.Hits, 4, "no hit goes for a document")
	assert.True(t, s.fits(out))
}
