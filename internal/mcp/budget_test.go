package mcp

import (
	"encoding/json"
	"strings"
	"testing"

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

	floor := New(nil, Options{MaxResultBytes: budgetFloor})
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
// whose title, description and heading are over the floor is found — and the
// answer a budget of the floor gives holds no hit, and says so.
func TestSearchUnderOneHitOverMCP(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("x", 400)
	f.put(t, opsBundle, "notes/heavy", "---\ntype: Note\ntitle: "+long+"\ndescription: "+long+"\n---\n# "+long+"\n\nThe answer is forty-two.\n")

	// With the default budget the hit is there, and its metadata alone is
	// over the floor.
	found := f.endpoint(t, f.plain[tokenReader]).must(toolMemorySearch, `{"bundle":"ops","query":"the answer"}`)
	require.Len(t, found["hits"], 1, "the concept is found")
	hit := found["hits"].([]any)[0].(map[string]any)
	hit["text"] = ""
	assert.Greater(t, len(compact(t, hit)), budgetFloor, "the metadata of the hit is over the floor")

	// At the floor: no hit, and the answer says so.
	f.srv = New(f.svc, Options{Version: testVersion, MaxResultBytes: budgetFloor})
	answer := f.endpoint(t, f.plain[tokenReader]).must(toolMemorySearch, `{"bundle":"ops","query":"the answer"}`)
	assert.LessOrEqual(t, len(compact(t, answer)), budgetFloor, "the answer is within the budget")
	assert.Empty(t, answer["hits"], "not one hit fits: the answer holds none")
	assert.Equal(t, true, answer["truncated"], "the answer says it was cut")
	assert.EqualValues(t, 1, answer["hits_dropped"], "and how many hits it left out")
}
