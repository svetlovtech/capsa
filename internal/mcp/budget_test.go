package mcp

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// The budget under one hit. TestByteBudget and TestFitSearch (server_test.go)
// hold the cut page when the texts shorten and when hits go from the end;
// these hold what they did not: a hit whose metadata alone — its title,
// description and heading — is over the budget, at the setting's floor
// (docs/mcp.md §4 and §8).

// budgetFloor is the least CAPSA_MCP_MAX_RESULT_BYTES takes.
const budgetFloor = 1024

// heavyHit is a hit whose metadata is over the floor — a title, a description
// and a heading of 400 bytes each — built as TestFitSearch builds its answer.
func heavyHit(path string) hitView {
	h := service.Hit{Bundle: opsBundle, Path: path, Type: typeNote,
		Title: strings.Repeat("t", 400), Description: strings.Repeat("d", 400), Heading: strings.Repeat("h", 400),
		Status: statusStable, TrustTier: tierUnverified, Text: "the chunk", Score: 0.5, Version: 1}
	return hitView{Hit: h}
}

// TestFitSearchUnderOneHit pins what fitSearch gives back when not even one
// hit's metadata fits the budget: no hits — and the answer says so,
// `truncated` and `hits_dropped`, without naming the concept it left out.
func TestFitSearchUnderOneHit(t *testing.T) {
	heavy := heavyHit("notes/heavy")
	// The metadata alone: the hit with no text at all.
	bare := heavy
	bare.Text = ""
	assert.Greater(t, jsonBytes(bare), budgetFloor, "the metadata of one hit is over the floor")

	floor := New(nil, &Options{MaxResultBytes: budgetFloor})
	out := &searchOutput{Mode: modeVector, Hits: []hitView{heavy}}
	floor.fitSearch(out)
	assert.Empty(t, out.Hits, "not one hit fits: the answer holds none")
	assert.True(t, out.Truncated, "the answer says it was cut")
	assert.Equal(t, 1, out.HitsDropped, "and how many hits it left out")
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), budgetFloor, "the answer is within the budget")
	assert.JSONEq(t, `{"mode":"vector","hits":[],"low_confidence":false,"truncated":true,"hits_dropped":1}`, string(raw))
	assert.NotContains(t, string(raw), "notes/heavy", "the answer does not say which concept it left out")

	// A hit after a heavy one goes with it: the hits kept are a prefix of
	// the ranking, so a worse hit is never shown in a better one's place —
	// even one that would fit alone.
	h := service.Hit{Bundle: opsBundle, Path: "notes/light", Type: typeNote, Status: statusStable,
		TrustTier: tierUnverified, Text: "chunk", Score: 0.4, Version: 1}
	light := hitView{Hit: h}
	assert.Less(t, jsonBytes(light), budgetFloor/2, "the light hit alone would fit")
	out = &searchOutput{Mode: modeVector, Hits: []hitView{heavy, light}}
	floor.fitSearch(out)
	assert.Empty(t, out.Hits, "both are left out")
	assert.Equal(t, 2, out.HitsDropped)
	assert.True(t, out.Truncated)
}

// TestSearchUnderOneHitOverMCP is the same through the product: a concept
// whose title and heading are over the floor is found — and the answer a
// budget of the floor gives holds no hit, and says so. The two are among the
// default's five keys; the description, not among them, is left whole.
func TestSearchUnderOneHitOverMCP(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("x", 600)
	f.put(t, opsBundle, "notes/heavy", "---\ntype: Note\ntitle: "+long+"\ndescription: "+long+"\n---\n# "+long+"\n\nThe answer is forty-two.\n")

	// With the default budget the hit is there, and its metadata alone is
	// over the floor.
	found := f.endpoint(t, f.plain[tokenReader]).must(toolMemorySearch, `{"bundle":"ops","query":"the answer"}`)
	require.Len(t, found["hits"], 1, "the concept is found")
	hit := found["hits"].([]any)[0].(map[string]any)
	hit["text"] = ""
	assert.Greater(t, len(compact(t, hit)), budgetFloor, "the metadata of the hit is over the floor")

	// At the floor: no hit, and the answer says so.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budgetFloor})
	answer := f.endpoint(t, f.plain[tokenReader]).must(toolMemorySearch, `{"bundle":"ops","query":"the answer"}`)
	assert.LessOrEqual(t, len(compact(t, answer)), budgetFloor, "the answer is within the budget")
	assert.Empty(t, answer["hits"], "not one hit fits: the answer holds none")
	assert.Equal(t, true, answer["truncated"], "the answer says it was cut")
	assert.EqualValues(t, 1, answer["hits_dropped"], "and how many hits it left out")
}

// TestConceptWindowIsMadeAgainAfterACut pins a concept answer on a small
// budget: when the neighbour and near rows leave no room for content, the rows
// are cut and the window is made again with what they freed — the answer holds
// content, `truncated` stays true, and `next_offset` is where that content left off.
func TestConceptWindowIsMadeAgainAfterACut(t *testing.T) {
	content := strings.Repeat("word ", 400)
	neighbours := make([]neighborView, 0, 40)
	for i := range 40 {
		neighbours = append(neighbours, neighborView{Path: "notes/neighbour-" + pad(i), Kind: "relates", Out: true})
	}
	near := []nearEdgeView{{Path: "notes/first", Title: "first", Score: 0.9}, {Path: "notes/second", Title: "second", Score: 0.8}, {Path: "notes/third", Title: "third", Score: 0.7}}
	base := conceptOutput{Bundle: opsBundle, Path: "notes/hub", Type: typeNote, Title: "hub", Status: statusStable, TrustTier: tierUnverified,
		Neighbors: neighbours, Near: near}
	// measured is the answer as the cut of rows counts it: no content, the
	// widest window, k neighbours and j near edges.
	measured := func(k, j int) int {
		c := widest(&base)
		c.NeighborsTotal, c.Neighbors, c.Near = len(neighbours), neighbours[:k], near[:j]
		return jsonBytes(c)
	}
	for name, tc := range map[string]struct {
		budget, kept, edges int
	}{
		// Twenty neighbours are 30 bytes short of the budget: one more goes, and what it frees is the window's.
		"the neighbours are cut, the near edges stay": {measured(20, 3) - 30, 19, 3},
		// No neighbour fits beside three edges: every one goes, then the farthest edge, and the window is made again.
		"the neighbours and the farthest near edge are cut": {measured(0, 2) + 20, 0, 2},
	} {
		s := New(nil, &Options{MaxResultBytes: tc.budget})
		out := s.concept(&base, content, 0, 0)
		raw, err := json.Marshal(out)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(raw), tc.budget, "%s: the answer is within the budget", name)
		assert.Len(t, out.Neighbors, tc.kept, "%s: the neighbours kept", name)
		assert.Equal(t, 40, out.NeighborsTotal, "%s: the answer says how many are linked", name)
		require.Len(t, out.Near, tc.edges, "%s: the near edges kept", name)
		assert.Equal(t, "notes/first", out.Near[0].Path, "%s: the nearest edge stays", name)
		assert.True(t, out.Truncated, "%s: the answer says it was cut", name)
		require.NotEmpty(t, out.Content, "%s: the window is made again after the cut", name)
		assert.Equal(t, content[:len(out.Content)], out.Content, "%s: the window is the start of the content", name)
		assert.Equal(t, len(out.Content), out.NextOffset, "%s: next_offset is where the content left off", name)
		assert.Less(t, out.NextOffset, len(content), "%s: content is left for the next window", name)
		assert.Equal(t, len(content), out.ContentBytes, name)
	}
}

// A value that does not encode fits nothing — under the largest budget a configuration permits too. The
// measure is sdk.JSONBytes, the one definition: never a placeholder's size, which a big budget would take
// for an answer that fits.
func TestAFitThatCannotEncodeFitsNothingUnderEveryBudget(t *testing.T) {
	huge := New(nil, &Options{MaxResultBytes: 1 << 30})
	assert.Greater(t, jsonBytes(make(chan int)), 1<<30, "the measure is over every budget")
	assert.False(t, huge.fits(math.NaN()), "the budget is large and the answer still does not fit")
	assert.Equal(t, []int{}, FitRowsTo(1<<30, []int{1}, func([]int) any { return math.NaN() }), "a page of answers that do not encode keeps no row")
	assert.True(t, huge.fits("fits"), "an answer that encodes is measured as before")
	// The largest budget a configuration permits: no size is over it, and the refusal is the encoding's own.
	largest := New(nil, &Options{MaxResultBytes: math.MaxInt})
	assert.False(t, largest.fits(make(chan int)), "under a budget of math.MaxInt the answer still does not fit")
	assert.False(t, largest.fits(math.NaN()))
	assert.Equal(t, []int{}, FitRowsTo(math.MaxInt, []int{1}, func([]int) any { return math.NaN() }), "and a page of such answers keeps no row")
	assert.True(t, largest.fits("fits"), "an answer that encodes stands under it")
	assert.Equal(t, jsonBytes(map[string]string{"a": "<"}), jsonBytes(map[string]string{"a": "<"}), "the size is the JSON's: < is six bytes")
}

// The budget's cut validates the start of a window as its end: an offset a
// client made by hand may stand inside a character (the schemas take any
// integer, the tools refuse one only past the end), and the cut moves it back
// to that character's start — the part begins with the whole character, never
// with U+FFFD, and next stands on a boundary, as the END of the window is
// held to (TestByteBudget, "a window never splits a character").
func TestCutValidatesTheStartOfAWindowAsItsEnd(t *testing.T) {
	s := New(nil, &Options{MaxResultBytes: 1 << 20})
	for name, tc := range map[string]struct {
		text  string
		limit int
		first rune
	}{
		"inside a two-byte character":  {strings.Repeat("é", 10), 8, 'é'},
		"inside a four-byte character": {strings.Repeat("\U0001F600", 10), 8, '\U0001F600'},
	} {
		text, offset := tc.text, 3
		require.False(t, utf8.RuneStart(text[offset]), "%s: the offset stands inside the character", name)

		c := s.cut(text, offset, tc.limit, s.opts.MaxResultBytes)
		r, _ := utf8.DecodeRuneInString(c.part)
		assert.Equal(t, tc.first, r, "%s: the part begins with the whole character, never U+FFFD", name)
		assert.True(t, utf8.ValidString(c.part), "%s: the part holds whole characters alone", name)
		assert.LessOrEqual(t, len(c.part), tc.limit, "%s: the part fits the limit", name)
		assert.True(t, c.more, "%s: the text continues after the part", name)
		assert.True(t, utf8.RuneStart(text[c.next]), "%s: next stands on a boundary of the text", name)
	}

	// A window that needs no cut behaves as to-day: the whole rest, no more,
	// next 0 — and its start is held as its end is: an offset inside a
	// character moves back before the part is taken, an offset on a boundary
	// stands.
	c := s.cut("héllo", 2, 0, s.opts.MaxResultBytes)
	r, _ := utf8.DecodeRuneInString(c.part)
	assert.Equal(t, 'é', r, "the window that fits begins with the whole character too")
	assert.Equal(t, "éllo", c.part)
	assert.False(t, c.more)
	assert.Equal(t, 0, c.next)
	assert.Equal(t, "llo", s.cut("héllo", 3, 0, s.opts.MaxResultBytes).part, "an offset on a boundary stands")
}
