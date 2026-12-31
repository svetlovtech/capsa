package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memory_merge's batch: `items`, up to 16 pairs in one call — each one merge as the single form takes it, its own
// sequence of writes and its own audit rows; a refused pair refuses itself alone and the others stand.

// mergeKeptFile is the document a pair keeps: its title and a section of its own.
func mergeKeptFile(name string) string {
	return "---\ntype: How-to\ntitle: " + name + "\n---\n# " + name + "\n\n## Steps\n\nDo it the new way.\n"
}

// mergeDroppedFile is the document a pair drops: a section the kept one lacks.
func mergeDroppedFile(name string) string {
	return "---\ntype: Note\ntitle: " + name + "\n---\n# " + name + "\n\n## Checks\n\n- [x] one\n"
}

// mergePairArgs is one pair of memory_merge's batch, as it is written.
func mergePairArgs(keep, drop string) string {
	return `{"keep":"` + keep + `","drop":"` + drop + `"}`
}

// mergeBatchArgs is a call of memory_merge's batch: the items as they are written, verbatim.
func mergeBatchArgs(items ...string) string {
	return `{"bundle":"ops","items":[` + strings.Join(items, ",") + `]}`
}

// mergePair seeds one pair of the batch's stand: the kept and the dropped document, at versions 1.
func mergePair(t *testing.T, f *fixture, n int) (keep, drop string) {
	t.Helper()
	keep, drop = "merge/keep-"+strings.Repeat("i", n), "merge/drop-"+strings.Repeat("i", n)
	f.put(t, opsBundle, keep, mergeKeptFile("Kept "+strings.Repeat("i", n)))
	f.put(t, opsBundle, drop, mergeDroppedFile("Dropped "+strings.Repeat("i", n)))
	return keep, drop
}

// mergeEntry is one pair of a batch's answer on the wire.
type mergeEntry struct {
	Keep     string          `json:"keep"`
	Drop     string          `json:"drop"`
	Version  int             `json:"version"`
	Sections int             `json:"sections"`
	Standing []string        `json:"standing"`
	Relinked int             `json:"relinked"`
	Lint     json.RawMessage `json:"lint"`
	Error    string          `json:"error"`
}

func mergedOf(t *testing.T, e *endpoint, args string) []mergeEntry {
	t.Helper()
	env, text := e.call(toolMemoryMerge, args)
	require.False(t, env.Result.IsError, "memory_merge failed: %s", text)
	var out struct {
		Bundle    string       `json:"bundle"`
		Merged    []mergeEntry `json:"merged"`
		Truncated bool         `json:"truncated"`
	}
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &out), "the structured answer: %s", env.Result.StructuredContent)
	assert.Equal(t, opsBundle, out.Bundle)
	assert.False(t, out.Truncated, "a batch of small entries fits the budget")
	return out.Merged
}

// mergeRows is the feed's rows of concept.merge as they stand in order: a kept path a row.
func mergeRows(t *testing.T, e *endpoint) []string {
	t.Helper()
	feed := e.must(toolMemoryChanges, `{"since":0,"bundle":"ops","limit":500}`)
	var paths []string
	for _, r := range feed["changes"].([]any) {
		row := r.(map[string]any)
		if row[keyKind] == "concept.merge" {
			paths = append(paths, row[keyPath].(string))
		}
	}
	return paths
}

// Three pairs in one call: each merged as the single form merges it, in the items' order — the kept document takes
// the dropped one's block, the dropped path is deprecated — and each with its own audit rows.
func TestMemoryMergeItemsIsThreeMergesOnThreePairs(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	type pair struct{ keep, drop string }
	var pairs []pair
	for n := 1; n <= 3; n++ {
		k, d := mergePair(t, f, n)
		pairs = append(pairs, pair{k, d})
	}
	before := mergeRows(t, e)

	got := mergedOf(t, e, mergeBatchArgs(
		mergePairArgs(pairs[0].keep, pairs[0].drop),
		mergePairArgs(pairs[1].keep, pairs[1].drop),
		mergePairArgs(pairs[2].keep, pairs[2].drop)))
	require.Len(t, got, 3)
	for i, p := range pairs {
		assert.Equal(t, mergeEntry{Keep: p.keep, Drop: p.drop, Version: 2, Sections: 1, Standing: []string{}}, got[i], "pair %d", i+1)
		kept := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p.keep+`"}`)
		assert.EqualValues(t, 2, kept[keyVersion], p.keep)
		assert.Contains(t, kept[keyContent], "## Checks", "the dropped one's block is taken")
		dropped := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+p.drop+`"}`)
		assert.Equal(t, "deprecated", dropped[keyStatus], p.drop)
		assert.Contains(t, dropped[keyContent], "superseded_by: /"+p.keep+".md\n", p.drop)
	}
	// A merge's own row is one per pair, at its kept path, in the items' order; the kept document's write stands under it.
	rows := mergeRows(t, e)
	assert.Equal(t, append(before, pairs[0].keep, pairs[0].keep, pairs[1].keep, pairs[1].keep, pairs[2].keep, pairs[2].keep), rows,
		"the kept document's write and the merge's summary, a pair at a time — the tool adds none")
}

// A mixed batch: one pair refused by a stale expected_version — its entry carries the single form's own text and
// nothing of it is written — and the others merged, before it and after it.
func TestMemoryMergeItemsRefuseOnePairAlone(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	type pair struct{ keep, drop string }
	var pairs []pair
	for n := 1; n <= 3; n++ {
		k, d := mergePair(t, f, n)
		pairs = append(pairs, pair{k, d})
	}
	before := mergeRows(t, e)
	refused := `{"keep":"` + pairs[1].keep + `","drop":"` + pairs[1].drop + `","expected_version":7}`
	single := e.fails(toolMemoryMerge, `{"bundle":"ops",`+refused[1:])
	assert.Contains(t, single, "is at version 1, not 7")

	got := mergedOf(t, e, mergeBatchArgs(mergePairArgs(pairs[0].keep, pairs[0].drop), refused, mergePairArgs(pairs[2].keep, pairs[2].drop)))
	require.Len(t, got, 3)
	assert.Equal(t, mergeEntry{Keep: pairs[0].keep, Drop: pairs[0].drop, Version: 2, Sections: 1, Standing: []string{}}, got[0])
	assert.Equal(t, mergeEntry{Keep: pairs[1].keep, Drop: pairs[1].drop, Error: single}, got[1], "the entry's error is the single form's text; no version, no count, nothing written")
	assert.Equal(t, mergeEntry{Keep: pairs[2].keep, Drop: pairs[2].drop, Version: 2, Sections: 1, Standing: []string{}}, got[2])
	assert.Equal(t, mergeKeptFile("Kept ii"), e.must(toolMemoryGet, `{"bundle":"ops","path":"`+pairs[1].keep+`"}`)[keyContent], "the refused pair wrote nothing")
	assert.Equal(t, "Note", e.must(toolMemoryGet, `{"bundle":"ops","path":"`+pairs[1].drop+`"}`)[keyType], "the dropped one of a refused pair is not deprecated")
	assert.EqualValues(t, 1, e.must(toolMemoryGet, `{"bundle":"ops","path":"`+pairs[1].drop+`"}`)[keyVersion])
	assert.Equal(t, append(before, pairs[0].keep, pairs[0].keep, pairs[2].keep, pairs[2].keep), mergeRows(t, e), "the refused pair writes no audit row")
	assert.NotContains(t, single, "Do it the new way", "a refusal names no content")
}

// The scope is asked before anything is written: a reader's batch writes nothing, and the single form's refusal is
// the answer, not a list of entries.
func TestMemoryMergeItemsCheckTheScopeBeforeAnything(t *testing.T) {
	f := newFixture(t)
	keep, drop := mergePair(t, f, 1)
	keep2, drop2 := mergePair(t, f, 2)
	rd := reader(t, f)

	assert.Contains(t, rd.fails(toolMemoryMerge, mergeBatchArgs(mergePairArgs(keep, drop), mergePairArgs(keep2, drop2))), `no "write" scope`)
	for _, p := range []string{keep, drop, keep2, drop2} {
		assert.EqualValues(t, 1, rd.must(toolMemoryGet, `{"bundle":"ops","path":"`+p+`"}`)[keyVersion], p)
	}
	assert.Zero(t, kindsOf(rd.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`), "concept.merge", keep), "no row of concept.merge")
}

// The batch takes the batch alone: a pair's argument at the top level is refused by the schema, and nothing is
// written; so is a list over sixteen, an item without its drop, and an item with a bundle of its own.
func TestMemoryMergeItemsTakeNoPairAtTheTopLevel(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	keep, drop := mergePair(t, f, 1)
	before := mergeRows(t, e)
	item := mergePairArgs(keep, drop)
	for _, args := range []string{
		`{"bundle":"ops","items":[` + item + `],"keep":"` + keep + `"}`,
		`{"bundle":"ops","items":[` + item + `],"drop":"` + drop + `"}`,
		`{"bundle":"ops","items":[` + item + `],"expected_version":1}`,
		`{"bundle":"ops","keep":"` + keep + `","drop":"` + drop + `","items":[]}`,
		`{"bundle":"ops","items":[` + strings.Repeat(item+",", 16) + item + `]}`,
		`{"bundle":"ops","items":[{"keep":"` + keep + `"}]}`,
		`{"bundle":"ops","items":[{"keep":"` + keep + `","drop":"` + drop + `","bundle":"ops"}]}`,
		`{"bundle":"ops","items":[{"keep":"` + keep + `","drop":"` + drop + `","expected_version":0}]}`,
	} {
		text := e.fails(toolMemoryMerge, args)
		assert.Contains(t, text, "validating", args)
		assert.NotContains(t, text, `"merged"`, args)
	}
	assert.Equal(t, before, mergeRows(t, e), "nothing was written")
	assert.EqualValues(t, 1, e.must(toolMemoryGet, `{"bundle":"ops","path":"`+keep+`"}`)[keyVersion])
}

// The single shape's answer is as it was: no `merged` and no `truncated` on it.
func TestMemoryMergeSingleShapeAnswersAsItDid(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	keep, drop := mergePair(t, f, 1)

	got := e.must(toolMemoryMerge, `{"bundle":"ops","keep":"`+keep+`","drop":"`+drop+`"}`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, "keep": keep, "drop": drop, "version": float64(2),
		"sections": float64(1), "standing": []any{}, "relinked": float64(0)}, got)
}

// An item's pair is the single form's: the same properties, each with the single form's type and bounds — only its
// description is short, sending to the single form's, since the catalog is read on every turn.
func TestMemoryMergeItemsTakeTheSingleFormsProperties(t *testing.T) {
	var root struct {
		Properties map[string]map[string]json.RawMessage `json:"properties"`
	}
	require.NoError(t, json.Unmarshal([]byte(mergeSchema), &root))
	top := root.Properties
	var items struct {
		Items struct {
			Properties map[string]map[string]json.RawMessage `json:"properties"`
			Required   []string                              `json:"required"`
		} `json:"items"`
	}
	raw, err := json.Marshal(top["items"])
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &items))
	props := items.Items.Properties
	require.NotEmpty(t, props, "the item has its properties")
	require.Len(t, props, len(top)-2, "the item carries every argument of the single form but bundle and items")
	assert.Equal(t, []string{"keep", "drop"}, items.Items.Required, "an item names its two paths; the version is optional")
	for name, def := range props {
		if name != "keep" && name != "drop" {
			assert.Equal(t, `"As the single form takes it"`, string(def["description"]), name)
		}
		single := top[name]
		delete(def, "description")
		delete(single, "description")
		require.Len(t, def, len(single), "%s: the single form's keywords", name)
		for keyword, value := range def {
			assert.JSONEq(t, string(single[keyword]), string(value), "%s: the single form's %s", name, keyword)
		}
	}
}
