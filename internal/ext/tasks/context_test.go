package tasks

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// fitContext keeps the hits whole and cuts the ones not done first: a
// dependency done loses its place only when the list of the others is gone.
// A context within the bound is returned as it is.
func TestFitContextCutsTheOnesNotDoneFirst(t *testing.T) {
	long := make([]contextTask, 30)
	for i := range long {
		long[i] = contextTask{Path: fmt.Sprintf("tasks/dep-%02d", i), Title: fmt.Sprintf("a step %02d", i), Status: okf.TaskOpen, Ready: true}
	}
	hits := make([]contextHit, 3)
	for i := range hits {
		hits[i] = contextHit{Bundle: "kb", Path: fmt.Sprintf("notes/%d", i), Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"}
	}

	// Two done, thirty not: the not done are cut, the done stay whole.
	c := &taskContextView{Mode: "vector", Related: hits, DependsOn: long[:2], BlockedBy: slices.Clone(long)}
	got := fitContext(c)
	assert.True(t, got.Truncated)
	require.Len(t, got.Related, 3, "the hits stay whole")
	assert.Len(t, got.DependsOn, 2, "the ones done stay while the others can go")
	blocked := len(got.BlockedBy)
	assert.Positive(t, blocked)
	assert.Less(t, blocked, 30, "the ones not done are cut")
	assert.Equal(t, long[:blocked], got.BlockedBy, "the longest prefix that fits")
	assert.LessOrEqual(t, sdk.JSONBytes(got), claimContextBytes)

	// Thirty and thirty: the not done go first, and the done are cut only
	// once they are gone.
	c = &taskContextView{Mode: "vector", Related: hits, DependsOn: slices.Clone(long), BlockedBy: slices.Clone(long)}
	got = fitContext(c)
	assert.True(t, got.Truncated)
	assert.LessOrEqual(t, sdk.JSONBytes(got), claimContextBytes)
	if len(got.DependsOn) < 30 {
		assert.Empty(t, got.BlockedBy, "a done dependency loses its place only when the not done are gone")
	}

	// Within the bound: as it is, and nothing says a cut.
	small := &taskContextView{Mode: "vector", Related: []contextHit{}, DependsOn: long[:2], BlockedBy: []contextTask{}}
	assert.Same(t, small, fitContext(small))
	assert.False(t, small.Truncated)
}

// withPassages keeps the passages whole when the block stands in the room; else it cuts every passage longer
// than one cap to it, all to the same cap — the longest that fits, never through a character — with the marker of
// what was left out, and says so with truncated; a room that holds no marker leaves the passages out.
func TestWithPassagesCutsToOneCapThatFits(t *testing.T) {
	text := strings.Repeat("é", 200) // two bytes a character: a cap is a number of bytes, never through one
	hits := make([]service.Hit, 3)
	rows := make([]contextHit, 3)
	for i := range rows {
		hits[i] = service.Hit{Text: text}
		rows[i] = contextHit{Bundle: "kb", Path: fmt.Sprintf("notes/%d", i), Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"}
	}
	view := func() *taskContextView {
		return &taskContextView{Mode: "hybrid", Related: slices.Clone(rows), DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	at := func(budget int) *tools { return &tools{door: mcp.New(nil, &mcp.Options{MaxResultBytes: budget})} }
	// A wide budget: the passages stand whole, and nothing says a cut.
	got := at(32<<10).withPassages(view(), hits, 0)
	assert.False(t, got.Truncated)
	for i := range got.Related {
		assert.Equal(t, text, got.Related[i].Passage)
	}

	// A tight budget: the passages are cut to one cap, each ends with its marker, the block fits its room.
	base := sdk.JSONBytes(view())
	got = at(base+claimTaskFloor+600).withPassages(view(), hits, 0)
	assert.True(t, got.Truncated)
	caps := map[int]bool{}
	for i := range got.Related {
		p := got.Related[i].Passage
		assert.Less(t, len(p), len(text))
		assert.True(t, utf8.ValidString(p))
		assert.Contains(t, p, "bytes)", "the marker says what was left out")
		caps[len(p)-len(mcp.CutMarker(len(text)))] = true
	}
	assert.Len(t, caps, 1, "one cap for every passage")
	assert.LessOrEqual(t, sdk.JSONBytes(got), base+600)
	for i := range got.Related {
		got.Related[i].Passage = ""
	}
	assert.Equal(t, rows, got.Related, "the rows' other keys are as they were")

	// capWalk walks the caps from the top and answers the block of the longest one that stands in the room —
	// and the builder of any cap's block beside it, for the maximality's check. The answer withPassages gives
	// is held to this walk, so a search that lands under the cap — or through a character — is the test's to
	// catch.
	capWalk := func(texts []string, mk func() *taskContextView, room int) (blockAt func(n int) *taskContextView, best int) {
		blockAt = func(n int) *taskContextView {
			b := mk()
			b.Truncated = true // the room cut something: the key is part of what the sizes measure
			for i := range b.Related {
				if part := cutAt(texts[i], n); len(part) < len(texts[i]) {
					b.Related[i].Passage = part + mcp.CutMarker(len(texts[i])-len(part))
				} else {
					b.Related[i].Passage = texts[i]
				}
			}
			return b
		}
		longest := 0
		for _, s := range texts {
			longest = max(longest, len(s))
		}
		for n := longest; n >= 0; n-- {
			if sdk.JSONBytes(blockAt(n)) <= room {
				return blockAt, n
			}
		}
		return blockAt, -1
	}

	// A budget that leaves the room no marker: the passages go — and the key of the truncation with
	// them where the room holds not even its bytes, the answer staying within the room either way.
	// The key's own bytes are what the room measures last: `flag` is what the answer grows by when
	// it carries the key.
	flag := sdk.JSONBytes(&taskContextView{Mode: "hybrid", Truncated: true, Related: slices.Clone(rows),
		DependsOn: []contextTask{}, BlockedBy: []contextTask{}}) - base
	got = at(base+claimTaskFloor).withPassages(view(), hits, 0)
	assert.False(t, got.Truncated, "the room holds not even the key's bytes")
	for i := range got.Related {
		assert.Empty(t, got.Related[i].Passage)
	}
	assert.Equal(t, rows, got.Related)
	assert.LessOrEqual(t, sdk.JSONBytes(got), base, "the answer stays within the room")
	got = at(base+claimTaskFloor+flag).withPassages(view(), hits, 0)
	assert.True(t, got.Truncated, "the room holds the key beside the empty passages")
	assert.LessOrEqual(t, sdk.JSONBytes(got), base+flag, "the answer stays within the room")
	assert.Equal(t, rows, got.Related)

	// The allowance is the passages' own, beside the context's other keys: a block over claimPassageBytes
	// stands whole when the budget leaves the allowance the keys stand under.
	wide := make([]service.Hit, 7)
	rows7 := make([]contextHit, 7)
	for i := range rows7 {
		wide[i] = service.Hit{Text: strings.Repeat("a", 550)}
		rows7[i] = contextHit{Bundle: "kb", Path: fmt.Sprintf("notes/%d", i), Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"}
	}
	view7 := func() *taskContextView {
		return &taskContextView{Mode: "hybrid", Related: slices.Clone(rows7), DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	base7 := sdk.JSONBytes(view7())
	got = at(base7+claimTaskFloor+5000).withPassages(view7(), wide, 0)
	assert.False(t, got.Truncated, "the allowance is beside the keys, not the block's whole")
	assert.Greater(t, sdk.JSONBytes(got), claimPassageBytes, "the case stands over the allowance alone, or pins nothing")
	for i := range got.Related {
		assert.Equal(t, wide[i].Text, got.Related[i].Passage)
	}

	// What the answer carries beside the context and the content is reserved first: a claim whose task
	// takes meta of the budget gets the allowance the budget leaves under it, and the block keeps under
	// base plus that allowance — the task's floor is never spent on passages.
	got = at(base+claimTaskFloor+1000+600).withPassages(view(), hits, 1000)
	assert.True(t, got.Truncated)
	assert.LessOrEqual(t, sdk.JSONBytes(got), base+600, "the meta the answer carries is out of the passages' room")
	for i := range got.Related {
		assert.True(t, utf8.ValidString(got.Related[i].Passage))
		assert.Contains(t, got.Related[i].Passage, "bytes)")
	}

	// Unequal passages under a tight room: one stands whole, one carries its marker, and the answer is
	// the block of the longest cap that fits — the next boundary over the cap is out of the room.
	uTexts := []string{strings.Repeat("a", 40), strings.Repeat("é", 100)} // 40 and 200 bytes
	uHits := []service.Hit{{Text: uTexts[0]}, {Text: uTexts[1]}}
	uRows := []contextHit{
		{Bundle: "kb", Path: "notes/0", Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"},
		{Bundle: "kb", Path: "notes/1", Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"},
	}
	uView := func() *taskContextView {
		return &taskContextView{Mode: "hybrid", Related: slices.Clone(uRows), DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	uRoom := sdk.JSONBytes(uView()) + 120
	got = at(sdk.JSONBytes(uView())+claimTaskFloor+120).withPassages(uView(), uHits, 0)
	assert.True(t, got.Truncated)
	blockAt, n := capWalk(uTexts, uView, uRoom)
	require.Positive(t, n, "the case has a cap to find")
	assert.Equal(t, blockAt(n), got, "the block of the longest cap that fits, and no other")
	assert.Greater(t, sdk.JSONBytes(blockAt(n+1)), uRoom, "the next boundary over the cap is out of the room")

	// A room only a marker's disappearance stands in: the five-byte passage is whole at its cap and no cap
	// beside it fits — the halving search that reads the sizes as one slope misses it and cuts both. The
	// room is the cap-five block's own size, so the one block the room holds is that block.
	pTexts := []string{"abcde", strings.Repeat("b", 50)}
	pHits := []service.Hit{{Text: pTexts[0]}, {Text: pTexts[1]}}
	pRows := []contextHit{
		{Bundle: "kb", Path: "notes/0", Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"},
		{Bundle: "kb", Path: "notes/1", Type: "Note", Title: "A note", Status: "stable", TrustTier: "t1"},
	}
	pView := func() *taskContextView {
		return &taskContextView{Mode: "hybrid", Related: slices.Clone(pRows), DependsOn: []contextTask{}, BlockedBy: []contextTask{}}
	}
	pBlockAt, _ := capWalk(pTexts, pView, 1<<30)
	pRoom := sdk.JSONBytes(pBlockAt(5))
	got = at(pRoom+claimTaskFloor).withPassages(pView(), pHits, 0)
	assert.True(t, got.Truncated)
	assert.Equal(t, pTexts[0], got.Related[0].Passage, "the short passage stands whole at the only cap that fits")
	assert.Equal(t, cutAt(pTexts[1], 5)+mcp.CutMarker(len(pTexts[1])-5), got.Related[1].Passage)
	_, pn := capWalk(pTexts, pView, pRoom)
	require.Equal(t, 5, pn, "cap five alone stands in the room")
	assert.Equal(t, pBlockAt(pn), got)
}
