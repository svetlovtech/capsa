package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
)

// Unit: an answer of several queries under one byte budget — no server, an answer built by hand.
func TestFitGroupsCutsTheLastHitsOfTheLastGroupsFirst(t *testing.T) {
	group := func(query string, n int) searchshape.Group {
		g := searchshape.Group{Query: query, Mode: "fts", LowConfidence: true}
		for i := range n {
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "n", Status: statusStable,
				TrustTier: tierUnverified, Score: 0.5, Version: 1}
			g.Hits = append(g.Hits, hitView{Hit: h})
		}
		return g
	}
	answer := func() *searchOutput {
		out := &searchOutput{Hits: []hitView{}}
		out.Groups = []searchshape.Group{group("one", 3), group("two", 3), group("three", 3)}
		return out
	}
	// fitted is the answer as the budget would leave it: cut, the last group's tail gone, and saying so.
	fitted := func(two, three int) *searchOutput {
		out := answer()
		out.Truncated = true
		out.Groups[1].Hits = out.Groups[1].Hits[:two]
		out.Groups[1].HitsDropped = 3 - two
		out.Groups[1].Truncated = two < 3
		out.Groups[2].Hits = out.Groups[2].Hits[:three]
		out.Groups[2].HitsDropped = 3 - three
		out.Groups[2].Truncated = three < 3
		return out
	}

	// Room for what the cut answer weighs: exactly that answer, the byte budget counting what it says of itself.
	for _, tc := range []struct {
		name       string
		two, three int
	}{{"the last hit of the last group", 3, 2}, {"the last group whole, and one of the second", 2, 0}, {"the two last groups", 0, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			want := fitted(tc.two, tc.three)
			room := jsonBytes(want)
			out := answer()
			New(nil, &Options{MaxResultBytes: room}).fitGroups(out)
			require.Equal(t, want, out)
			assert.LessOrEqual(t, jsonBytes(out), room)
		})
	}

	// A byte less than the whole: the last hit goes, and nothing before it.
	out, whole := answer(), answer()
	New(nil, &Options{MaxResultBytes: jsonBytes(whole) - 1}).fitGroups(out)
	require.Equal(t, fitted(3, 2), out)

	// Within the budget: not touched.
	out = answer()
	New(nil, &Options{MaxResultBytes: jsonBytes(whole)}).fitGroups(out)
	assert.Equal(t, whole, out)
	assert.False(t, out.Truncated)
}
