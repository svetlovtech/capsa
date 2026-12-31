package mcp

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A search asked for no fields answers a listing of five keys — the hit's bundle beside them where the
// search named none — and the passage comes when fields names text, with exactly the keys named.
func TestSearchAnswersListing(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "runbooks/restore-backup", "---\ntype: Note\ndescription: From the nightly copy\ntags: [backup]\n---\n# Keep\n\nThe backups are kept on the second disk.\n")

	// The default: the five keys, in the type's order, with no passage and no description.
	raw, err := project(service.Hit{Bundle: opsBundle, Path: "x", Type: typeNote, Title: "T", Description: "D", Status: statusStable,
		TrustTier: tierUnverified, Stale: true, Heading: "H", Text: "the passage", Score: 0.5, Version: 2,
		Snippet: "a line", Links: 2, Tags: []string{"t"}, Updated: "2026-12-17T10:00:00Z"}, hitKeys, projection(defaultKeys))
	require.NoError(t, err)
	assert.Equal(t, `{"path":"x","title":"T","heading":"H","score":0.5,"snippet":"a line"}`, string(raw))
	// The fifteen that are not the passage are one fields away, as they were; the size stands apart too —
	// asked for by name.
	assert.Equal(t, slices.DeleteFunc(slices.Clone(hitKeys), func(key string) bool { return key == fieldText || key == fieldBytes }), listingKeys)

	listing := e.must(toolMemorySearch, `{"query":"where the backups are kept","bundle":"ops"}`)
	require.NotEmpty(t, listing["hits"].([]any))
	for _, hit := range listing["hits"].([]any) {
		assert.Equal(t, slices.Sorted(slices.Values(defaultKeys)), slices.Sorted(maps.Keys(hit.(map[string]any))), "the five keys, and no bundle: the search named it")
		assert.NotContains(t, hit, fieldText, "no passage unless fields names it")
		assert.NotContains(t, hit, "description", "the description is read in the concept, or asked through fields")
		assert.Contains(t, hit.(map[string]any)[fieldSnippet], "backups are kept", "the line of the chunk about the match")
	}
	assert.NotContains(t, listing, "truncated", "a listing is not cut")

	// The same search over every base: a hit says its own.
	every := e.must(toolMemorySearch, `{"query":"where the backups are kept"}`)
	require.NotEmpty(t, every["hits"].([]any))
	withBundle := slices.Sorted(slices.Values(append([]string{"bundle"}, defaultKeys...)))
	for _, hit := range every["hits"].([]any) {
		assert.Equal(t, withBundle, slices.Sorted(maps.Keys(hit.(map[string]any))), "the five keys and the bundle: the search named none")
		assert.NotEmpty(t, hit.(map[string]any)["bundle"])
	}

	// The keys named alone answer alone — the bookkeeping the default leaves out among them, answering as it did.
	for fields, keys := range map[string][]string{
		`["snippet"]`: {fieldSnippet}, `["links","tags","updated"]`: {fieldLinks, fieldTags, fieldUpdated},
	} {
		alone := e.must(toolMemorySearch, `{"query":"where the backups are kept","bundle":"ops","fields":`+fields+`}`)
		require.NotEmpty(t, alone["hits"].([]any))
		for _, hit := range alone["hits"].([]any) {
			h := hit.(map[string]any)
			assert.ElementsMatch(t, keys, slices.Collect(maps.Keys(h)), "exactly the keys named")
			if _, named := h[fieldLinks]; named {
				assert.Equal(t, float64(0), h[fieldLinks], "a concept without links")
				assert.Equal(t, []any{"backup"}, h[fieldTags], "the tags in their order")
				_, err := time.Parse(time.RFC3339Nano, h[fieldUpdated].(string))
				assert.NoError(t, err, "the time of the last change, RFC 3339")
			}
		}
	}
	// An unknown key is refused, as the schema's enum says.
	e.fails(toolMemorySearch, `{"query":"where the backups are kept","bundle":"ops","fields":["nope"]}`)

	// The passage, with exactly the keys named.
	passage := e.must(toolMemorySearch, `{"query":"where the backups are kept","bundle":"ops","fields":["title","path","text"]}`)
	require.NotEmpty(t, passage["hits"].([]any))
	for _, hit := range passage["hits"].([]any) {
		h := hit.(map[string]any)
		assert.ElementsMatch(t, []string{fieldTitle, fieldPath, fieldText}, slices.Collect(maps.Keys(h)), "exactly the keys named")
		assert.Contains(t, h[fieldText], "backups are kept", "the passage is the chunk's text")
	}
	// Keys named without the passage: exactly those, and no passage.
	thin := e.must(toolMemorySearch, `{"query":"where the backups are kept","bundle":"ops","fields":["path","score","heading"]}`)
	for _, hit := range thin["hits"].([]any) {
		h := hit.(map[string]any)
		assert.ElementsMatch(t, []string{fieldPath, "score", "heading"}, slices.Collect(maps.Keys(h)))
		assert.NotContains(t, h, fieldText)
	}
	// The same search, the same hits in the same order: the projection is a view.
	pathsOf := func(answer map[string]any) []string {
		t.Helper()
		paths := make([]string, 0, len(answer["hits"].([]any)))
		for _, hit := range answer["hits"].([]any) {
			paths = append(paths, hit.(map[string]any)[fieldPath].(string))
		}
		return paths
	}
	assert.Equal(t, pathsOf(listing), pathsOf(passage))
}

// A concept without tags answers an empty array and without links answers zero — the keys are always in a hit
// that asks them — and the snippet, which the default carries, is there whatever the concept has beside its chunk.
func TestSearchListingKeysOfAPlainConcept(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "runbooks/plain", "---\ntype: Note\n---\n# Plain\n\nThe backups are checked each morning.\n")
	answer := e.must(toolMemorySearch, `{"query":"checked each morning","bundle":"ops","fields":["snippet","links","tags","updated"]}`)
	require.Len(t, answer["hits"].([]any), 1)
	h := answer["hits"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{}, h[fieldTags], "no tags: an empty array")
	assert.Contains(t, h, fieldUpdated, "the key is in the hit")
	assert.Equal(t, float64(0), h[fieldLinks])
	assert.Equal(t, "The backups are checked each morning.", h[fieldSnippet])
	// The default: the five keys, the snippet among them.
	listing := e.must(toolMemorySearch, `{"query":"checked each morning","bundle":"ops"}`)
	require.Len(t, listing["hits"].([]any), 1)
	h = listing["hits"].([]any)[0].(map[string]any)
	assert.ElementsMatch(t, defaultKeys, slices.Collect(maps.Keys(h)))
	assert.Equal(t, "The backups are checked each morning.", h[fieldSnippet])
}

// A title is never empty in an answer of memory_search, memory_get and memory_list: the frontmatter's,
// else the last segment of the path — a path with no slash is itself.
func TestTitleNeverEmpty(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "runbooks/restore-backup", "---\ntype: Note\n---\nThe backups are kept on the second disk.\n")
	f.put(t, opsBundle, "bare", "---\ntype: Note\n---\nA path with no slash.\n")
	f.put(t, opsBundle, "runbooks/titled", "---\ntype: Note\ntitle: A title of its own\n---\nTitled.\n")

	for path, want := range map[string]string{"runbooks/restore-backup": "restore-backup", "bare": "bare", "runbooks/titled": "A title of its own"} {
		get := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)
		assert.Equal(t, want, get[keyTitle], "memory_get: %s", path)
	}

	page := e.must(toolMemoryList, `{"bundle":"ops","fields":["path","title"]}`)
	titles := map[string]string{}
	for _, row := range page["concepts"].([]any) {
		r := row.(map[string]any)
		titles[r[fieldPath].(string)] = r[fieldTitle].(string)
	}
	assert.Equal(t, map[string]string{"runbooks/restore-backup": "restore-backup", "bare": "bare", "runbooks/titled": "A title of its own"}, titles, "memory_list")

	hit := e.must(toolMemorySearch, `{"query":"where the backups are kept","bundle":"ops","fields":["path","title"]}`)
	require.NotEmpty(t, hit["hits"].([]any))
	first := hit["hits"].([]any)[0].(map[string]any)
	assert.Equal(t, "runbooks/restore-backup", first[fieldPath])
	assert.Equal(t, "restore-backup", first[fieldTitle], "memory_search")
}

// The three views hold the rule on a row whose stored title is empty — one written before the
// service filled the path's last segment in, or behind its back: a hit of memory_search, a concept
// of memory_get and a row of memory_list answer the path's last segment, never nothing.
func TestTitleOfTheViews(t *testing.T) {
	for _, c := range []struct{ title, path, want string }{
		{"A title of its own", "runbooks/restore-backup", "A title of its own"},
		{"", "runbooks/restore-backup", "restore-backup"},
		{"", "bare", "bare"},
		{"  ", "runbooks/restore-backup", "restore-backup"},
	} {
		assert.Equal(t, c.want, titleOf(c.title, c.path), "titleOf(%q, %q)", c.title, c.path)

		hits := hitViews([]service.Hit{{Path: c.path, Title: c.title, Text: "the passage"}}, projection(listingKeys))
		raw, err := json.Marshal(hits[0])
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"title":"`+c.want+`"`, "a hit of memory_search")

		assert.Equal(t, c.want, viewOf(&service.ConceptView{Path: c.path, Title: c.title}).Title, "memory_get")

		var row service.ReadRow
		row.ConceptSummary = store.ConceptSummary{BundleID: opsBundle, Path: c.path, Title: c.title}
		page := listPage(New(nil, &Options{}), &listInput{Bundle: opsBundle, Fields: []string{fieldPath, fieldTitle}},
			&service.ReadPage{Concepts: []service.ReadRow{row}})
		require.Len(t, page.Concepts, 1)
		raw, err = json.Marshal(page.Concepts[0])
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"title":"`+c.want+`"`, "a row of memory_list")
	}
}

// searchAnswer is a search's answer as memory_search shapes it, before the byte budget: the leaf's shaping, answered
// as any — the tests' door to what the tool's own handler goes through.
func searchAnswer(r *service.Result, fields []string, bundle string) any {
	return shapedSearch(r, fields, bundle)
}

// The console's copy of what the agent gets is made by searchAnswer, the
// shaping the tool's own handler goes through: the listing of five keys with no
// fields — the hit's bundle where the search named none —, exactly the keys
// fields names, and a title that is never empty.
func TestSearchAnswerIsTheToolsShaping(t *testing.T) {
	r := &service.Result{Mode: "hybrid", Hits: []service.Hit{
		{Bundle: opsBundle, Path: "runbooks/restore-backup", Heading: "Backups", Text: "the passage"},
		{Bundle: opsBundle, Path: "titled", Title: "A title of its own", Heading: "Own", Text: "its passage"},
	}}
	hit := func(i int, fields []string, bundle string) map[string]any {
		raw, err := json.Marshal(searchAnswer(r, fields, bundle))
		require.NoError(t, err)
		var out struct {
			Mode string           `json:"mode"`
			Hits []map[string]any `json:"hits"`
		}
		require.NoError(t, json.Unmarshal(raw, &out))
		require.Len(t, out.Hits, 2)
		assert.Equal(t, "hybrid", out.Mode)
		return out.Hits[i]
	}
	for i, want := range []string{"restore-backup", "A title of its own"} {
		listing := hit(i, nil, opsBundle)
		assert.NotContains(t, listing, fieldText, "hit %d: the listing carries no passage", i)
		assert.Equal(t, want, listing[fieldTitle], "hit %d: a title is never empty", i)
		assert.Contains(t, listing, "heading", "hit %d: where the match is", i)
		assert.NotContains(t, listing, "description", "hit %d: the description is the concept's, or fields'", i)
	}
	// The five keys; a search that named no bundle answers the hit's too. (The bytes' order is searchshape's test's;
	// a chunk under no heading leaves the heading out, as the type's omitempty does — the HTTP door's test pins it.)
	assert.ElementsMatch(t, defaultKeys, slices.Collect(maps.Keys(hit(1, nil, opsBundle))))
	assert.ElementsMatch(t, append([]string{"bundle"}, defaultKeys...), slices.Collect(maps.Keys(hit(0, nil, ""))))
	assert.Equal(t, "the passage", hit(0, []string{fieldText}, opsBundle)[fieldText], "the passage comes when fields names text")
	assert.Equal(t, map[string]any{fieldTitle: "A title of its own", fieldPath: "titled", fieldText: "its passage"},
		hit(1, []string{fieldTitle, fieldPath, fieldText}, ""), "exactly the keys named — a bundle not named adds none")
	// Every key named: the hit whole, and its empty description left out as the type's omitempty does — and its
	// size, zero in this hit, the same way.
	assert.Len(t, hit(1, slices.Clone(hitKeys), opsBundle), len(hitKeys)-2)
	// The snippet is in every hit of the default, whatever the concept has: a string, empty when there is nothing to
	// say. The keys the default leaves out answer as they did when fields names them: no tags is an empty array,
	// no links zero, the stamp a string.
	listing := hit(1, nil, opsBundle)
	assert.IsType(t, "", listing[fieldSnippet])
	named := hit(1, []string{fieldSnippet, fieldLinks, fieldTags, fieldUpdated}, opsBundle)
	for _, key := range []string{fieldSnippet, fieldLinks, fieldTags, fieldUpdated} {
		assert.Contains(t, named, key, "%s: always in a hit that asks it", key)
	}
	assert.Equal(t, []any{}, named[fieldTags], "no tags: an empty array, never null")
	assert.Equal(t, float64(0), named[fieldLinks])
	assert.IsType(t, "", named[fieldSnippet])
	assert.IsType(t, "", named[fieldUpdated])
}

// A listing has no passage to shorten: it is cut only when the listing alone is over the budget,
// and then its hits go from the end. The same hits with the passage named are cut as before —
// shortened first, then dropped.
func TestListingBudget(t *testing.T) {
	answer := func(fields []string) *searchOutput {
		out := &searchOutput{}
		for i := range 50 {
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "n", Status: statusStable,
				TrustTier: tierUnverified, Text: strings.Repeat("слово ", 400), Score: 0.5, Version: 1}
			out.Hits = append(out.Hits, newHitView(&h, projection(fields)))
		}
		return out
	}
	long := strings.Repeat("слово ", 400)

	s := New(nil, &Options{MaxResultBytes: 20000})
	listing := answer(listingKeys)
	s.fitSearch(listing)
	assert.False(t, listing.Truncated, "the listing of fifty long hits is within the budget")
	assert.Len(t, listing.Hits, 50)
	assert.Equal(t, long, listing.Hits[0].Text, "nothing of a listing is shortened")

	passages := answer([]string{fieldPath, fieldText})
	s.fitSearch(passages)
	assert.True(t, passages.Truncated, "the same hits with the passage named are cut")
	assert.Zero(t, passages.HitsDropped, "shortened first: every hit stays")
	assert.LessOrEqual(t, jsonBytes(passages), 20000)
	for _, h := range passages.Hits {
		assert.Contains(t, h.Text, " …(+", "a shortened text ends with a marker")
	}

	// Over the budget, a listing loses hits from the end and says how many.
	tight := New(nil, &Options{MaxResultBytes: 5000})
	listing = answer(listingKeys)
	tight.fitSearch(listing)
	assert.True(t, listing.Truncated)
	assert.Positive(t, listing.HitsDropped)
	assert.Equal(t, 50, len(listing.Hits)+listing.HitsDropped, "the count says how many")
	assert.Equal(t, "notes/"+pad(0), listing.Hits[0].Path, "the best hits stay")
	assert.Equal(t, long, listing.Hits[0].Text, "and are not shortened")
	assert.LessOrEqual(t, jsonBytes(listing), 5000)
}
