package mcp

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// seedStart stores what memory_start answers over: the map's bundle, a second one, and a task nobody is
// addressed to — ready, as task_claim next takes it.
func seedStart(t *testing.T, f *fixture) {
	t.Helper()
	seedMap(t, f)
	_, err := f.svc.CreateBundle(t.Context(), tokenAdmin, "second", "Second", "Another bundle")
	require.NoError(t, err)
	f.put(t, "kb", "tasks/first", "---\ntype: Task\nstatus: todo\n---\nthe first\n")
	f.put(t, "kb", "tasks/blocked", "---\ntype: Task\nstatus: todo\ndepends_on:\n  - tasks/first\n---\nthe second\n")
}

// memory_start answers a session's start in one call: whoami's object, a map a bundle, the queue — the ready
// task addressed to nobody, not the blocked one — with its counts, and the health's two parts.
func TestMemoryStartAnswersASessionsStart(t *testing.T) {
	f := newFixture(t)
	seedStart(t, f)
	got := f.endpoint(t, f.plain[tokenReader]).must(toolMemoryStart, `{"queue":true,"health":true}`)
	who, ok := got["whoami"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, tokenReader, who["name"])
	assert.Equal(t, []any{"kb", "second"}, who["bundles"])
	assert.Contains(t, who, "catalog_hash")

	maps, ok := got["maps"].([]any)
	require.True(t, ok)
	require.Len(t, maps, 2, "a map a bundle the token reads")
	first := maps[0].(map[string]any)
	assert.Equal(t, "kb", first["bundle"])
	assert.Len(t, first["folders"], 4, "memory_map's page for the same bundle")
	_, hasDepth := first["depth"]
	assert.False(t, hasDepth, "the depth is memory_map's own")

	queue, ok := got["queue"].(map[string]any)
	require.True(t, ok)
	mine, ok := queue["mine"].([]any)
	require.True(t, ok)
	require.Len(t, mine, 1, "the ready task alone")
	assert.Equal(t, "kb", mine[0].(map[string]any)["bundle"], "a listing over every bundle names each row's")
	assert.Equal(t, true, mine[0].(map[string]any)["ready"])
	counts, ok := queue["counts"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(1), counts["ready"])

	health, ok := got["health"].(map[string]any)
	require.True(t, ok)
	embeddings, ok := health["embeddings"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, false, embeddings["configured"], "the fixture has no provider")
	assert.Equal(t, []any{}, health["alerts"], "no finding: an empty list, never null")
}

// The parts asked alone are answered alone: the maps always, the queue and the health as asked.
func TestMemoryStartAnswersThePartsAsked(t *testing.T) {
	f := newFixture(t)
	seedStart(t, f)
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryStart, `{}`)
	assert.Contains(t, got, "whoami")
	assert.Contains(t, got, "maps")
	assert.NotContains(t, got, "queue")
	assert.NotContains(t, got, "health")

	got = e.must(toolMemoryStart, `{"bundles":["second"]}`)
	maps := got["maps"].([]any)
	require.Len(t, maps, 1)
	assert.Equal(t, "second", maps[0].(map[string]any)["bundle"])
}

// A restricted token sees its bundles alone: its maps and its alerts are its own, and a foreign bundle named
// is refused as an unknown one, as on every read.
func TestMemoryStartRestrictedTokenSeesItsBundlesAlone(t *testing.T) {
	f := newFixture(t)
	seedStart(t, f)
	plain, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "kb-only", []string{store.ScopeRead}, []string{"kb"})
	require.NoError(t, err)
	f.plain["kb-only"] = plain
	restricted := f.endpoint(t, f.plain["kb-only"])
	got := restricted.must(toolMemoryStart, `{"queue":true,"health":true}`)
	assert.Equal(t, []any{"kb"}, got["whoami"].(map[string]any)["bundles"])
	maps := got["maps"].([]any)
	require.Len(t, maps, 1)
	assert.Equal(t, "kb", maps[0].(map[string]any)["bundle"])
	for _, alert := range got["health"].(map[string]any)["alerts"].([]any) {
		assert.Equal(t, "kb", alert.(map[string]any)["bundle"])
	}
	assert.Contains(t, restricted.fails(toolMemoryStart, `{"bundles":["second"]}`), "memory_whoami lists the bundles")
}

// Over the byte budget the answer loses its maps first — their folders, then the maps — then the health, then
// the queue; whoami never goes.
func TestMemoryStartCutsMapsThenHealthThenQueueNeverWhoami(t *testing.T) {
	f := newFixture(t)
	seedStart(t, f)
	whole := f.endpoint(t, f.plain[tokenReader]).must(toolMemoryStart, `{"queue":true,"health":true}`)
	raw, err := json.Marshal(whole)
	require.NoError(t, err)
	// The budget stands a little under the whole answer: the maps' folders go — the last bundle's first —
	// and the truncation says so.
	srv := New(f.svc, &Options{Version: testVersion, MaxResultBytes: len(raw) - 60})
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenReader]}
	got := e.must(toolMemoryStart, `{"queue":true,"health":true}`)
	maps := got["maps"].([]any)
	folders, ok := maps[0].(map[string]any)["folders"].([]any)
	require.True(t, ok)
	assert.Less(t, len(folders), 4, "the deepest folders went first")
	assert.Equal(t, true, maps[0].(map[string]any)["truncated"])
	assert.Equal(t, "memory_list", maps[0].(map[string]any)["rest_in"])
	assert.Contains(t, got, "health")
	assert.Contains(t, got, "queue")
	raw, err = json.Marshal(got)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), srv.opts.MaxResultBytes, "the answer is within the budget")

	// Under a budget that holds whoami and the queue alone, the maps and the health go and the rest stands.
	srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 900})
	e = &endpoint{t: t, url: served(t, srv), token: f.plain[tokenReader]}
	got = e.must(toolMemoryStart, `{"queue":true,"health":true}`)
	assert.Contains(t, got, "whoami")
	assert.NotContains(t, got, "maps")
	assert.NotContains(t, got, "health")
	assert.Contains(t, got, "queue")
	raw, err = json.Marshal(got)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), srv.opts.MaxResultBytes, "the answer is within the budget")
}

// The call is a look: the journal keeps no row for it, as for an inspected read.
func TestMemoryStartLeavesNoJournalRow(t *testing.T) {
	f := newFixture(t)
	seedStart(t, f)
	e := f.endpoint(t, f.plain[tokenReader])
	e.must(toolMemoryStart, `{"queue":true,"health":true}`)
	zero := int64(0)
	page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 1000)
	require.NoError(t, err)
	for _, row := range page.Journal {
		assert.NotEqual(t, toolMemoryStart, row.Name, "a look is not a use: no row names memory_start")
	}
}
