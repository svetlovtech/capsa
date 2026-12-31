package mcp

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// openedFixture seeds as many concepts in ops, each matching the word beacon, with body bytes of text,
// and answers the endpoint of a server whose byte budget is budget (0: the default).
func openedFixture(t *testing.T, concepts, body, budget int) *endpoint {
	t.Helper()
	f := newFixture(t)
	for i := range concepts {
		f.put(t, opsBundle, "notes/beacon-"+pad(i), "---\ntype: Note\ntitle: Beacon "+pad(i)+"\n---\n# Beacon "+pad(i)+"\n\nBeacon "+
			pad(i)+": "+strings.Repeat("the lighthouse keeps its light. ", max(1, body/36))+"\n")
	}
	if budget == 0 {
		return f.endpoint(t, f.plain[tokenReader])
	}
	srv := New(f.svc, &Options{Version: testVersion, Wake: f.wake, MaxResultBytes: budget})
	return &endpoint{t: t, url: served(t, srv), token: f.plain[tokenReader]}
}

// withoutReads is a document without its counts of use: a search's opening and memory_get's own read
// leave them one opening apart, and the rest is compared byte for byte.
func withoutReads(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	c := map[string]any{}
	maps.Copy(c, doc)
	delete(c, "reads")
	return c
}

// openedPaths are the documents' paths and the paths of the hits that carry opened.
func openedPaths(answer map[string]any) (documents, opened []string) {
	if docs, ok := answer["documents"].([]any); ok {
		for _, d := range docs {
			documents = append(documents, d.(map[string]any)[keyPath].(string))
		}
	}
	for _, h := range answer["hits"].([]any) {
		hit := h.(map[string]any)
		if on, _ := hit["opened"].(bool); on {
			opened = append(opened, hit[keyPath].(string))
		}
	}
	return documents, opened
}

// With open the first hits come with their documents, each what memory_get answers for the path with the
// same limit — bytes for bytes but the counts of use, which the opening grows — and each such hit
// carries opened. The default open_bytes is 4,000: a longer body is a window, truncated with its way on.
func TestSearchOpenedDocumentsAreMemoryGets(t *testing.T) {
	e := openedFixture(t, 4, 3000, 0)
	for _, tc := range []struct{ name, open, getLimit string }{
		{"whole", `"open":2`, ``},
		{"cut to 600", `"open":3,"open_bytes":600`, `,"limit":600`},
	} {
		answer := e.must(toolMemorySearch, `{"query":"beacon","bundle":"ops",`+tc.open+`}`)
		documents, opened := openedPaths(answer)
		hits := packObjects(t, answer, "hits")
		require.Len(t, hits, 4, "%s: every concept matches", tc.name)
		n := 2
		if strings.Contains(tc.open, `"open":3`) {
			n = 3
		}
		require.Len(t, documents, n, "%s: the first %d hits are opened", tc.name, n)
		assert.Equal(t, documents, opened, "%s: a hit whose document stands carries opened, and no other", tc.name)
		for i, doc := range packObjects(t, answer, "documents") {
			assert.Equal(t, doc[keyPath], hits[i][keyPath], "%s: the documents stand in the hits' order", tc.name)
			one := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+doc[keyPath].(string)+`"`+tc.getLimit+`}`)
			assert.Equal(t, withoutReads(t, one), withoutReads(t, doc), "%s: %v is memory_get's answer", tc.name, doc[keyPath])
			assert.Contains(t, doc, "reads", "%s: the counts of use are answered", tc.name)
			assert.Equal(t, doc["truncated"], strings.Contains(tc.name, "cut"), "%s: a window past its limit is truncated", tc.name)
			if doc["truncated"] == true {
				assert.LessOrEqual(t, int(doc["next_offset"].(float64)), 600, "%s: the window ended no later than its limit", tc.name)
				assert.Equal(t, len(doc["content"].(string)), int(doc["next_offset"].(float64)), "%s: the way on is where the window ended", tc.name)
			}
		}
	}
	// open past the hits opens every one there is; open 0 answers no document and no opened.
	all, opened := openedPaths(e.must(toolMemorySearch, `{"query":"beacon","bundle":"ops","open":5}`))
	assert.Len(t, all, 4)
	assert.Len(t, opened, 4)
	none, opened := openedPaths(e.must(toolMemorySearch, `{"query":"beacon","bundle":"ops","open":0}`))
	assert.Empty(t, none)
	assert.Empty(t, opened)
}

// open above its bound and open_bytes outside theirs are refused by the schema, and a token without the
// read scope is refused with the scope it needs.
func TestSearchOpenIsBoundedAndNeedsRead(t *testing.T) {
	e := openedFixture(t, 1, 300, 0)
	for args, want := range map[string]string{
		`{"query":"beacon","bundle":"ops","open":6}`:                    "open",
		`{"query":"beacon","bundle":"ops","open":-1}`:                   "open",
		`{"query":"beacon","bundle":"ops","open":1,"open_bytes":0}`:     "open_bytes",
		`{"query":"beacon","bundle":"ops","open":1,"open_bytes":65537}`: "open_bytes",
	} {
		assert.Contains(t, e.fails(toolMemorySearch, args), want, args)
	}
}

// open 0 is the default: the answer is the search's own, key for key, as a call that does not name open.
func TestSearchOpenZeroIsTodaysAnswer(t *testing.T) {
	e := openedFixture(t, 3, 500, 0)
	plain := e.must(toolMemorySearch, `{"query":"beacon","bundle":"ops"}`)
	for _, args := range []string{`{"query":"beacon","bundle":"ops","open":0}`, `{"query":"beacon","bundle":"ops","open_bytes":9000}`} {
		assert.Equal(t, plain, e.must(toolMemorySearch, args), args)
	}
	assert.NotContains(t, plain, "documents")
	for _, hit := range packObjects(t, plain, "hits") {
		assert.NotContains(t, hit, "opened")
	}
}

// The bundle restriction holds at the opening as at the search: a token bound to ops never opens a
// document of another base, and a hit of that base is never in its answer — while a token of every base
// opens it.
func TestSearchOpenHoldsTheBundleRestriction(t *testing.T) {
	f := newFixture(t)
	f.put(t, "beta", "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\n# Beacon\n\nA beacon of another base.\n")
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\n# Beacon\n\nA beacon of ops.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	lean := f.endpoint(t, restricted)
	for _, mode := range []string{"hybrid", "vector", "word"} {
		answer := lean.must(toolMemorySearch, `{"query":"beacon","open":5,"mode":"`+mode+`"}`)
		documents, _ := openedPaths(answer)
		require.NotEmpty(t, documents, "%s answers the base it may read", mode)
		for _, doc := range packObjects(t, answer, "documents") {
			assert.Equal(t, opsBundle, doc[keyBundle], "%s: a base outside the token's list is never opened", mode)
		}
		for _, hit := range packObjects(t, answer, "hits") {
			assert.Equal(t, opsBundle, hit[keyBundle], "%s: nor in the hits", mode)
		}
	}
	every := f.endpoint(t, f.plain[tokenReader])
	answer := every.must(toolMemorySearch, `{"query":"beacon","open":5,"mode":"word"}`)
	bundles := make([]string, 0, 2)
	for _, doc := range packObjects(t, answer, "documents") {
		bundles = append(bundles, doc[keyBundle].(string))
	}
	assert.ElementsMatch(t, []string{opsBundle, "beta"}, bundles, "a token of every base opens both")
}

// Under the byte budget the passage texts go first, then the documents are cut to one cap — never under
// 256 bytes nor over open_bytes — and when even that cap stands nowhere the documents go from the end: the lowest-ranked
// opened hit's first, those that stay cut to that cap, and its hit is not opened. The hits stay: a hit
// that went would take its document with it, and the documents are ever the first hits'.
func TestSearchOpenUnderTheByteBudget(t *testing.T) {
	check := func(t *testing.T, answer map[string]any, opened int) {
		t.Helper()
		documents, openedHits := openedPaths(answer)
		hits := packObjects(t, answer, "hits")
		require.NotEmpty(t, hits, "the best hits stay")
		assert.Equal(t, documents, openedHits, "opened is said of a document that stands alone")
		require.LessOrEqual(t, len(documents), opened)
		window := 0
		if answer["documents"] == nil {
			assert.Empty(t, documents, "no document fits: the key is absent")
			return
		}
		for i, doc := range packObjects(t, answer, "documents") {
			assert.Equal(t, hits[i][keyPath], doc[keyPath], "the documents are the first hits'")
			if doc["truncated"] != true {
				continue
			}
			size := len(doc["content"].(string))
			if window == 0 {
				window = size
			}
			assert.Equal(t, window, size, "every cut document is cut to one cap")
			assert.Equal(t, size, int(doc["next_offset"].(float64)), "a cut document keeps the way on, from its start")
		}
	}
	for _, fields := range []string{``, `,"fields":["path","score","text"]`} {
		e := openedFixture(t, 4, 3000, 5000)
		check(t, e.must(toolMemorySearch, `{"query":"beacon","bundle":"ops","open":4`+fields+`}`), 4)
		tiny := openedFixture(t, 4, 3000, 1400)
		answer := tiny.must(toolMemorySearch, `{"query":"beacon","bundle":"ops","open":4`+fields+`}`)
		check(t, answer, 4)
		documents, _ := openedPaths(answer)
		assert.Less(t, len(documents), 4, "fields %q: a budget that holds four documents nowhere drops from the end", fields)
		// Those that stay are cut to the least cap, and the hits take the rest: one document stands beside
		// four listing hits, whole to open_bytes none — measured 2026-12-31.
		assert.Len(t, documents, 1, "fields %q: the documents that stay are those cut to the least cap", fields)
		for _, doc := range packObjects(t, answer, "documents") {
			assert.Equal(t, 256, len(doc["content"].(string)), "fields %q: cut to the least cap", fields)
		}
		// open_bytes under 256 is the floor itself: the fitting never opens more of a document than the call
		// asked. Under a budget of 2,200 two windows of 100 stand, each at its limit, where one of 256 does
		// — measured 2026-12-31.
		roomy := openedFixture(t, 4, 3000, 2200)
		asked := roomy.must(toolMemorySearch, `{"query":"beacon","bundle":"ops","open":4,"open_bytes":100`+fields+`}`)
		check(t, asked, 4)
		documents, _ = openedPaths(asked)
		assert.Len(t, documents, 2, "fields %q: the windows that stand at open_bytes", fields)
		for _, doc := range packObjects(t, asked, "documents") {
			assert.Equal(t, 100, len(doc["content"].(string)), "fields %q: cut to the limit asked, no wider", fields)
		}
	}
}
