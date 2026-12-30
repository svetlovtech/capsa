package mcp

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// With no limit memory_search answers ten hits — the tool's own default, and not twenty or five: the
// page cut at its elbow moved no question at R@1 or at R@5 on the stand (2026-12-30), ten listing hits
// weigh half of twenty's live, and nothing under ten is measured (docs/mcp.md §4) — and a limit given
// is honoured to the schema's fifty. More concepts than either are stored, one chunk each, every one
// matching the query's words; the figures of the default answer are logged on every run.
func TestSearchDefaultLimitIsTen(t *testing.T) {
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
	// Twenty and fifty are still honoured: the default moved, the bound did not.
	for limit, want := range map[string]int{"": searchDefaultLimit, "1": 1, "10": 10, "20": 20, "50": 50} {
		answer := e.must(toolMemorySearch, args(limit))
		got := paths(answer)
		assert.Len(t, got, want, "limit %q: the hits answered", limit)
		assert.Len(t, slices.Compact(slices.Sorted(slices.Values(got))), want, "limit %q: a hit a concept", limit)
		assert.NotContains(t, answer, "truncated", "limit %q: nothing is cut", limit)
		assert.NotContains(t, answer, "hits_dropped", "limit %q: nothing is cut", limit)
	}
	// What the default answer costs: ten listing hits, the text an agent's client hands the model,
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
			assert.Equal(t, "Chunks, 1 to 50; default "+strconv.Itoa(searchDefaultLimit),
				tool.InputSchema["properties"].(map[string]any)[keyLimit].(map[string]any)["description"],
				"the schema names the tool's default beside its bound")
		}
	}
}

// Ten hits are the default answer, and a listing of ten stays whole under the byte budget where the
// same hits with the passage are cut. The rule is as it was at twenty: a listing is shortened never
// and cut only when the listing alone is over the budget — from its end, counted in hits_dropped.
// Where that begins is measured too: at a hit's listing near the budget's tenth.
func TestTenHitsWithinTheBudget(t *testing.T) {
	answer := func(fields []string, description, text string) *searchOutput {
		out := &searchOutput{}
		for i := range searchDefaultLimit {
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "A title of the concept", Description: description,
				Status: statusStable, TrustTier: tierUnverified, Heading: "Where it matched", Text: text, Score: 0.5, Version: 1}
			out.Hits = append(out.Hits, newHitView(&h, projection(fields)))
		}
		return out
	}
	long := strings.Repeat("слово ", 400)
	s := New(nil, &Options{}) // the budget as it is configured by default
	assert.Equal(t, DefaultMaxResultBytes, s.opts.MaxResultBytes)

	listing := answer(listingKeys, "Its description", long)
	s.fitSearch(listing)
	assert.False(t, listing.Truncated, "a listing of ten is within the budget")
	assert.Zero(t, listing.HitsDropped)
	assert.Len(t, listing.Hits, searchDefaultLimit)
	assert.Equal(t, long, listing.Hits[0].Text, "nothing of it is shortened")
	t.Logf("a listing of ten hits under the default budget: %d B of %d B", jsonBytes(listing), s.opts.MaxResultBytes)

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
	assert.True(t, whole.Truncated, "every key of ten hits is over the budget")
	assert.LessOrEqual(t, jsonBytes(whole), s.opts.MaxResultBytes)

	// Where the cut of a listing of ten begins: a hit's listing at the budget's tenth. Under it the
	// ten stay; over it the last go.
	room := s.opts.MaxResultBytes / searchDefaultLimit
	fits := answer(listingKeys, strings.Repeat("d", room-400), long)
	s.fitSearch(fits)
	assert.False(t, fits.Truncated, "a listing of ten under the budget: %d B", jsonBytes(fits))
	assert.Len(t, fits.Hits, searchDefaultLimit)
	over := answer(listingKeys, strings.Repeat("d", room+400), long)
	overBytes := jsonBytes(over) / searchDefaultLimit
	s.fitSearch(over)
	assert.True(t, over.Truncated, "a listing of ten over the budget is cut from the end")
	assert.Positive(t, over.HitsDropped)
	assert.Equal(t, searchDefaultLimit, len(over.Hits)+over.HitsDropped, "the count says how many went")
	assert.Equal(t, "notes/"+pad(0), over.Hits[0].Path, "the best hits stay")
	assert.LessOrEqual(t, jsonBytes(over), s.opts.MaxResultBytes)
	t.Logf("a hit's listing of %d B: the ten stay whole (%d B); of %d B: %d of the ten are dropped",
		jsonBytes(fits)/searchDefaultLimit, jsonBytes(fits), overBytes, over.HitsDropped)
}

// The same ten with the four keys of a real shape — a snippet at its cap of characters, three tags, a
// stamp — stay whole under the default budget. Over it, a listing loses its snippets' length before its
// hits: every snippet is clipped to one cap, the longest that fits, and the ten stay; and the cap is
// never under one character — a hit keeps its key — before the hits go.
func TestListingWithSnippetsFitsTheBudget(t *testing.T) {
	snippet := service.ClipSnippet(strings.Repeat("слово ", 60), service.SnippetMaxRunes)
	answer := func(description string) *searchOutput {
		out := &searchOutput{}
		for i := range searchDefaultLimit {
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "A title of the concept", Description: description,
				Status: statusStable, TrustTier: tierUnverified, Heading: "Where it matched", Text: strings.Repeat("слово ", 400), Score: 0.5, Version: 1,
				Snippet: snippet, Links: 2, Tags: []string{"one", "two", "three"}, Updated: "2026-12-17T12:00:00.123Z"}
			out.Hits = append(out.Hits, newHitView(&h, projection(listingKeys)))
		}
		return out
	}
	s := New(nil, &Options{})
	room := s.opts.MaxResultBytes / searchDefaultLimit

	plain := answer("Its description")
	s.fitSearch(plain)
	require.False(t, plain.Truncated, "ten hits with their four keys are within the budget")
	require.Len(t, plain.Hits, searchDefaultLimit)
	t.Logf("a listing of ten hits with a snippet of %d characters, three tags and a stamp: %d B of %d B",
		utf8.RuneCountInString(snippet), jsonBytes(plain), s.opts.MaxResultBytes)

	// Over the budget by the description alone: the snippets are clipped to one cap, the longest that
	// fits, and no hit goes.
	over := answer(strings.Repeat("d", room-400))
	s.fitSearch(over)
	assert.True(t, over.Truncated, "the answer was cut")
	require.Len(t, over.Hits, searchDefaultLimit, "clipped first: every hit stays")
	assert.Zero(t, over.HitsDropped)
	assert.LessOrEqual(t, jsonBytes(over), s.opts.MaxResultBytes)
	kept := over.Hits[0].Snippet
	capOf := utf8.RuneCountInString(kept)
	assert.Less(t, capOf, service.SnippetMaxRunes, "the cap is under the snippet's own")
	assert.True(t, s.fits(over), "the cap fits")
	for i, h := range over.Hits {
		assert.Equal(t, kept, h.Snippet, "hit %d: every snippet is clipped to the same cap", i)
		assert.Equal(t, snippet[:len(kept)-len("…")]+"…", h.Snippet, "hit %d: a clipped snippet is the line's beginning and an ellipsis", i)
	}
	// The cap is the longest that fits: every clip of the line longer than the kept one does not. (A clip
	// ends at a word boundary, so a cap a character or two longer can give the same clip: those fit too.)
	last := ""
	for n := capOf + 1; n <= service.SnippetMaxRunes; n++ {
		longer := service.ClipSnippet(snippet, n)
		if longer == kept || longer == last {
			continue
		}
		last = longer
		c := *over
		c.Hits = slices.Clone(over.Hits)
		for i := range c.Hits {
			c.Hits[i].Snippet = longer
		}
		assert.False(t, s.fits(&c), "a clip of %d characters does not fit", utf8.RuneCountInString(longer))
	}

	// A listing so large that no snippet fits: the cap stops at one character — the ellipsis, the key kept —
	// and then the hits go from the end.
	huge := answer(strings.Repeat("d", room))
	s.fitSearch(huge)
	assert.True(t, huge.Truncated)
	assert.Positive(t, huge.HitsDropped, "the hits go from the end")
	assert.Equal(t, searchDefaultLimit, len(huge.Hits)+huge.HitsDropped, "the count says how many went")
	assert.LessOrEqual(t, jsonBytes(huge), s.opts.MaxResultBytes)
	for i, h := range huge.Hits {
		assert.Equal(t, "…", h.Snippet, "hit %d: the cap is never under one character", i)
	}
	t.Logf("a listing of ten at %d B a hit: the snippets are clipped to %d characters and the ten stay (%d B); at %d B a hit: to one character, and %d of the ten are dropped",
		jsonBytes(over)/searchDefaultLimit, capOf, jsonBytes(over), room, huge.HitsDropped)
}

// The cap is the longest that fits where a clip's size does not grow with its cap: a cut text ends in an
// ellipsis of three bytes and a whole one does not, so `aaaa` weighs five bytes at a cap of three and four
// at a cap of four. Six hits — three with a short snippet, three with a long one — under a budget the caps
// of four and five meet exactly and the cap of three does not: the short stay whole, the long are cut to
// one character and no hit goes. A search by bisection asks six, three and two here and answers two — the
// three whole snippets cut to `a…`.
func TestListingOfMixedLengthsKeepsTheLongestCap(t *testing.T) {
	const short, long = "aaaa", "a aa bbbbb"
	const capThatFits = 5
	assert.Greater(t, len(service.ClipSnippet(short, 3)), len(service.ClipSnippet(short, 4)), "a clip's size is not monotone in its cap")
	answer := func() *searchOutput {
		out := &searchOutput{Truncated: true} // a cut answer says so, and the flag is in its weight
		for i := range 6 {
			snippet := long
			if i < 3 {
				snippet = short
			}
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "A title of the concept",
				Status: statusStable, TrustTier: tierUnverified, Heading: "Where it matched", Score: 0.5, Version: 1, Snippet: snippet}
			out.Hits = append(out.Hits, newHitView(&h, projection(listingKeys)))
		}
		return out
	}
	// What the answer weighs with every snippet clipped to one cap.
	at := func(a *searchOutput, n int) int {
		c := *a
		c.Hits = slices.Clone(a.Hits)
		for i := range c.Hits {
			c.Hits[i].Snippet = service.ClipSnippet(c.Hits[i].Snippet, n)
		}
		return jsonBytes(&c)
	}
	s := New(nil, &Options{})
	base := answer()
	s.opts.MaxResultBytes = at(base, capThatFits)
	assert.Equal(t, s.opts.MaxResultBytes, at(base, 4), "the caps of four and five meet the budget exactly")
	assert.Greater(t, at(base, 3), s.opts.MaxResultBytes, "and the cap of three is over it")

	over := answer()
	s.fitSearch(over)
	assert.True(t, over.Truncated, "the answer as it stands is over the budget")
	require.Len(t, over.Hits, 6, "clipped first: every hit stays")
	assert.Zero(t, over.HitsDropped)
	assert.True(t, s.fits(over), "the cap fits")
	for i := range over.Hits {
		snippet := long
		if i < 3 {
			snippet = short
		}
		assert.Equal(t, service.ClipSnippet(snippet, capThatFits), over.Hits[i].Snippet, "hit %d: the cap is five", i)
	}
	assert.Equal(t, short, over.Hits[0].Snippet, "a short snippet is whole at the cap that fits")
	assert.Equal(t, "a…", over.Hits[3].Snippet, "a long one is cut to the same cap")
	assert.Greater(t, at(base, capThatFits+1), s.opts.MaxResultBytes, "the cap of six does not fit: five is the longest that fits")
	t.Logf("six hits, three snippets of %d and three of %d characters: %d B whole, %d B at the cap of six, %d B at five, %d B at three",
		utf8.RuneCountInString(short), utf8.RuneCountInString(long), at(base, 10), at(base, 6), at(base, 5), at(base, 3))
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
