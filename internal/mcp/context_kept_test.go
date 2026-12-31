package mcp

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contextKept is what memory_context answers over the pack's fixture in the word leg — its ranks are the counts of the
// word, so two calls answer the same: the default answer, a listing with its passages, and the answer with every key and
// the neighbours, the default before the neighbours and the metadata were made to be asked for (2026-12-31). A document's
// `updated` is the database's clock: it is kept as its place. Everything else is the answer's own.
const contextKept = "testdata/context_pack.json"

// contextKeptReads are the packs the kept file holds.
var contextKeptReads = []struct{ name, params string }{
	{"the default answer", `{"query":"rollback","bundle":"ops","mode":"word"}`},
	{"every key and the neighbours", `{"query":"rollback","bundle":"ops","mode":"word","hops":1,"fields":["bundle","path","type","title","description","status","trust_tier","stale","heading","score","version","snippet","links","tags","updated"]}`},
}

// contextKeptAnswer is an answer with what cannot be kept written as its place.
func contextKeptAnswer(raw any) any {
	switch v := raw.(type) {
	case map[string]any:
		for key, value := range v {
			if key == "updated" {
				v[key] = "<updated>"
				continue
			}
			v[key] = contextKeptAnswer(value)
		}
		return v
	case []any:
		for i := range v {
			v[i] = contextKeptAnswer(v[i])
		}
		return v
	}
	return raw
}

// A pack is as the kept file holds it, and the default answer is the lighter of the two: the bytes a
// document of the default carries are its passage and the listing's five keys, not fifteen and a
// neighbourhood. The bytes are the answers' as a client reads them.
func TestContextAnswersAreKept(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	packBase(t, f)
	live := map[string]any{}
	bytes := map[string]int{}
	for _, r := range contextKeptReads {
		answer := e.must(toolMemoryContext, r.params)
		raw, err := json.Marshal(answer)
		require.NoError(t, err)
		bytes[r.name] = len(raw)
		live[r.name] = contextKeptAnswer(answer)
	}
	assert.Less(t, bytes["the default answer"], bytes["every key and the neighbours"], "the default is the lighter answer")
	if os.Getenv("CAPSA_CONTEXT_KEEP") != "" {
		raw, err := json.MarshalIndent(live, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(contextKept, append(raw, '\n'), 0o644))
	}
	raw, err := os.ReadFile(contextKept)
	require.NoError(t, err)
	var kept map[string]any
	require.NoError(t, json.Unmarshal(raw, &kept))
	for _, r := range contextKeptReads {
		want, err := json.Marshal(kept[r.name])
		require.NoError(t, err)
		got, err := json.Marshal(live[r.name])
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(got), "%s is as it was kept", r.name)
	}
}
