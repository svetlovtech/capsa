package mcp

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// With no limit memory_search answers twenty hits — the tool's own default — and a limit given is
// honoured to the schema's fifty. More concepts than either are stored, one chunk each, every one
// matching the query's words; the figures of the default answer are logged on every run.
func TestSearchDefaultLimitIsTwenty(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	const seeded = 55
	for i := range seeded {
		f.put(t, opsBundle, "notes/port-"+pad(i), "---\ntype: Note\ndescription: Реестр порта, запись "+pad(i)+"\n---\n# Реестр порта\n\nРеестр порта: "+
			"the "+pad(i)+" row of the port register.\n")
	}
	args := func(limit string) string {
		if limit == "" {
			return `{"query":"реестр порта","bundle":"ops"}`
		}
		return `{"query":"реестр порта","bundle":"ops","limit":` + limit + `}`
	}
	paths := func(answer map[string]any) []string {
		t.Helper()
		paths := make([]string, 0, len(answer["hits"].([]any)))
		for _, hit := range answer["hits"].([]any) {
			paths = append(paths, hit.(map[string]any)[fieldPath].(string))
		}
		return paths
	}
	for limit, want := range map[string]int{"": searchDefaultLimit, "1": 1, "20": 20, "50": 50} {
		answer := e.must(toolMemorySearch, args(limit))
		got := paths(answer)
		assert.Len(t, got, want, "limit %q: the hits answered", limit)
		assert.Len(t, slices.Compact(slices.Sorted(slices.Values(got))), want, "limit %q: a hit a concept", limit)
		assert.NotContains(t, answer, "truncated", "limit %q: nothing is cut", limit)
		assert.NotContains(t, answer, "hits_dropped", "limit %q: nothing is cut", limit)
	}
	// What the default answer costs: twenty listing hits, the text an agent's client hands the model,
	// the structured form and the whole body.
	status, body := e.request("tools/call", `{"name":"`+toolMemorySearch+`","arguments":`+args("")+`}`)
	require.Equal(t, http.StatusOK, status)
	env, text := e.call(toolMemorySearch, args(""))
	require.False(t, env.Result.IsError, text)
	var answer struct {
		Hits []json.RawMessage `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &answer))
	t.Logf("memory_search with no limit on %d concepts: %d hits · the text %d B (%d B a hit) · structuredContent %d B · body %d B",
		seeded, len(answer.Hits), len(text), len(text)/len(answer.Hits), len(env.Result.StructuredContent), len(body))
	// The schema says the default, as a client reads it.
	_, listed := e.rpc("tools/list", "")
	for _, tool := range listed.Result.Tools {
		if tool.Name == toolMemorySearch {
			assert.Contains(t, tool.InputSchema["properties"].(map[string]any)[keyLimit].(map[string]any)["description"], "default 20",
				"the schema names the tool's default")
		}
	}
}

// Twenty hits are the default answer, and a listing of twenty stays whole under the byte budget
// where the same hits with the passage are cut. The rule is as it was: a listing is shortened
// never and cut only when the listing alone is over the budget — from its end, counted in
// hits_dropped. Where that begins is measured too: at a hit's listing near the budget's twentieth.
func TestTwentyHitsWithinTheBudget(t *testing.T) {
	answer := func(fields []string, description, text string) *searchOutput {
		out := &searchOutput{}
		for i := range searchDefaultLimit {
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "A title of the concept", Description: description,
				Status: statusStable, TrustTier: tierUnverified, Heading: "Where it matched", Text: text, Score: 0.5, Version: 1}
			out.Hits = append(out.Hits, hitView{Hit: h, keep: projection(fields)})
		}
		return out
	}
	long := strings.Repeat("слово ", 400)
	s := New(nil, &Options{}) // the budget as it is configured by default
	assert.Equal(t, DefaultMaxResultBytes, s.opts.MaxResultBytes)

	listing := answer(listingKeys, "Its description", long)
	s.fitSearch(listing)
	assert.False(t, listing.Truncated, "a listing of twenty is within the budget")
	assert.Zero(t, listing.HitsDropped)
	assert.Len(t, listing.Hits, searchDefaultLimit)
	assert.Equal(t, long, listing.Hits[0].Text, "nothing of it is shortened")
	t.Logf("a listing of twenty hits under the default budget: %d B of %d B", jsonBytes(listing), s.opts.MaxResultBytes)

	// The same hits with the passage — the keys an agent names to read it — are cut.
	passages := answer([]string{fieldPath, fieldText}, "Its description", long)
	s.fitSearch(passages)
	assert.True(t, passages.Truncated, "the same hits with the passage named are cut")
	for _, h := range passages.Hits {
		assert.Contains(t, h.Text, " …(+", "a shortened text ends with a marker")
	}
	assert.LessOrEqual(t, jsonBytes(passages), s.opts.MaxResultBytes)
	// And the hit whole, every key named: shortened first, as before.
	whole := answer(nil, "Its description", long)
	s.fitSearch(whole)
	assert.True(t, whole.Truncated, "every key of twenty hits is over the budget")
	assert.LessOrEqual(t, jsonBytes(whole), s.opts.MaxResultBytes)

	// Where the cut of a listing of twenty begins: a hit's listing at the budget's twentieth. Under
	// it the twenty stay; over it the last go.
	room := s.opts.MaxResultBytes / searchDefaultLimit
	fits := answer(listingKeys, strings.Repeat("d", room-400), long)
	s.fitSearch(fits)
	assert.False(t, fits.Truncated, "a listing of twenty under the budget: %d B", jsonBytes(fits))
	assert.Len(t, fits.Hits, searchDefaultLimit)
	over := answer(listingKeys, strings.Repeat("d", room+400), long)
	overBytes := jsonBytes(over) / searchDefaultLimit
	s.fitSearch(over)
	assert.True(t, over.Truncated, "a listing of twenty over the budget is cut from the end")
	assert.Positive(t, over.HitsDropped)
	assert.Equal(t, searchDefaultLimit, len(over.Hits)+over.HitsDropped, "the count says how many went")
	assert.Equal(t, "notes/"+pad(0), over.Hits[0].Path, "the best hits stay")
	assert.LessOrEqual(t, jsonBytes(over), s.opts.MaxResultBytes)
	t.Logf("a hit's listing of %d B: the twenty stay whole (%d B); of %d B: %d of the twenty are dropped",
		jsonBytes(fits)/searchDefaultLimit, jsonBytes(fits), overBytes, over.HitsDropped)
}

// TestSearchAnswerBytesOnSmoke measures, through tools/call, what one memory_search with no limit
// costs on the smoke bundle's concepts: the listing — the default — and the passage by fields. The
// figures are logged on every run; what is asserted is the shape: every concept answers, no more
// than the tool's default, a listing carries no passage and is the smaller document, nothing is cut.
func TestSearchAnswerBytesOnSmoke(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "smoke", "concepts", "*.md"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	stored := make([]string, 0, len(files))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		path := strings.TrimSuffix(filepath.Base(file), ".md")
		_, _, err = f.svc.PutConcept(t.Context(), f.token(t, tokenAdmin), "smoke", path, string(raw))
		require.NoError(t, err)
		stored = append(stored, path)
	}
	slices.Sort(stored)

	const query = "lighthouse telemetry deploy"
	ask := func(fields string) (hits, concepts, textBytes, structuredBytes, bodyBytes int) {
		t.Helper()
		arguments := `{"query":"` + query + `","bundle":"smoke"` + fields + `}`
		status, raw := e.request("tools/call", `{"name":"`+toolMemorySearch+`","arguments":`+arguments+`}`)
		require.Equal(t, http.StatusOK, status)
		env, text := e.call(toolMemorySearch, arguments)
		require.False(t, env.Result.IsError, text)
		answer := mustJSON(t, text)
		assert.NotContains(t, answer, "truncated", "nothing is cut")
		assert.NotContains(t, answer, "hits_dropped", "nothing is cut")
		list := answer["hits"].([]any)
		seen := make([]string, 0, len(list))
		for _, hit := range list {
			h := hit.(map[string]any)
			if fields == "" {
				assert.NotContains(t, h, fieldText, "the listing carries no passage")
			} else {
				assert.Contains(t, h, fieldText, "the passage is in the hit")
			}
			seen = append(seen, h[fieldPath].(string))
		}
		assert.Equal(t, stored, slices.Compact(slices.Sorted(slices.Values(seen))), "every concept of the bundle answers")
		assert.LessOrEqual(t, len(list), searchDefaultLimit, "no more than the tool's default")
		return len(list), len(slices.Compact(slices.Sorted(slices.Values(seen)))), len(text), len(env.Result.StructuredContent), len(raw)
	}
	hits, concepts, text, structured, body := ask("")
	t.Logf("memory_search with no limit on the smoke bundle, %d concepts: the listing — %d hits · the text %d B (%d B a hit) · structuredContent %d B · body %d B",
		concepts, hits, text, text/hits, structured, body)
	_, _, passageText, passageStructured, passageBody := ask(`,"fields":["title","path","text"]`)
	t.Logf("memory_search with no limit on the smoke bundle, %d concepts: the passage by fields — %d hits · the text %d B (%d B a hit) · structuredContent %d B · body %d B",
		concepts, hits, passageText, passageText/hits, passageStructured, passageBody)
	assert.Greater(t, passageText, text, "the passage is the larger document")
}
