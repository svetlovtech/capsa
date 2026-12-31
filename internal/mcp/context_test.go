package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

const toolMemoryContext = "memory_context"

// packBase seeds what memory_context answers about: deploy links to rollback and registry, rollback
// links back to deploy, and mirror links to registry — a second-hop neighbour of deploy through it.
// The query's word is in each, most in rollback.
func packBase(t *testing.T, f *fixture) {
	t.Helper()
	f.put(t, opsBundle, "notes/deploy", "---\ntype: Note\ntitle: Deploy\n---\n# Deploy\n\nA deploy bakes an image. See [Rollback](/notes/rollback.md) and [Registry](/notes/registry.md).\n")
	f.put(t, opsBundle, "notes/rollback", "---\ntype: Note\ntitle: Rollback\ntags: [ops]\n---\n# Rollback\n\nA rollback reinstates the last deploy image. Back to [Deploy](/notes/deploy.md).\n")
	f.put(t, opsBundle, "notes/registry", "---\ntype: Note\ntitle: Registry\n---\n# Registry\n\nThe registry keeps every deploy image.\n")
	f.put(t, opsBundle, "notes/mirror", "---\ntype: Note\ntitle: Mirror\n---\n# Mirror\n\nA mirror of the [Registry](/notes/registry.md).\n")
}

// packObjects is a list of an answer's objects, each as a client reads it.
func packObjects(t *testing.T, page map[string]any, key string) []map[string]any {
	t.Helper()
	rows, ok := page[key].([]any)
	require.True(t, ok, "%s is a list", key)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		m, _ := row.(map[string]any)
		out = append(out, m)
	}
	return out
}

// packNamed is the paths of an answer's objects, in their order.
func packNamed(objects []map[string]any) []string {
	out := make([]string, 0, len(objects))
	for _, o := range objects {
		out = append(out, fmt.Sprint(o[keyPath]))
	}
	return out
}

// packRows is a document's neighbours as "path out|in hops" — "via …" after a second-hop one.
func packRows(t *testing.T, doc map[string]any) []string {
	t.Helper()
	rows := packObjects(t, doc, "neighbors")
	out := make([]string, 0, len(rows))
	for _, n := range rows {
		way := "in"
		if on, _ := n["out"].(bool); on {
			way = "out"
		}
		row := fmt.Sprintf("%v %s %v", n[keyPath], way, n["hops"])
		if via, there := n["via"]; there {
			row += " via " + fmt.Sprint(via)
		}
		out = append(out, row)
	}
	return out
}

// packDoc is the pack's document of a path.
func packDoc(t *testing.T, docs []map[string]any, path string) map[string]any {
	t.Helper()
	i := slices.Index(packNamed(docs), path)
	require.NotEqual(t, -1, i, "%s is in the pack", path)
	return docs[i]
}

// everyListingKey is a hit's keys but the passage and the size, as a search's `fields` names them: the fifteen.
var everyListingKey = []string{"bundle", "path", "type", "title", "description", "status", "trust_tier", "stale", "heading", "score", "version", "snippet", "links", "tags", "updated"}

// memory_context answers the search's hits in the search's order, each as the search's listing answers
// it under the same fields, with its passage — and its neighbours when hops asks; the default carries
// none.
func TestContextAnswersTheSearchsDocuments(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	packBase(t, f)

	// The default: a document is the search's default listing hit — its five keys — beside its passage,
	// and no neighbour.
	search := e.must(toolMemorySearch, `{"query":"rollback","bundle":"ops","limit":5,"mode":"word"}`)
	pack := e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","mode":"word"}`)
	hits, docs := packObjects(t, search, "hits"), packObjects(t, pack, "documents")
	require.NotEmpty(t, hits, "the search answers")
	assert.Equal(t, packNamed(hits), packNamed(docs), "the pack's documents are the search's hits, in its order")
	for _, key := range []string{"mode", "low_confidence", "fallback_reason", "fallback", "reranker"} {
		assert.Equal(t, search[key], pack[key], "the search's own word of its order: %s", key)
	}
	for i, doc := range docs {
		listed := map[string]any{}
		maps.Copy(listed, doc)
		delete(listed, "passage")
		assert.Equal(t, hits[i], listed, "a document is the listing's hit beside its passage")
		assert.NotContains(t, doc, "neighbors", "the default walks no link")
		assert.NotContains(t, doc, "type", "a key fields did not name is not carried")
	}

	// fields names the keys, as the search's does: every one of the fifteen with hops 1 is the shape the
	// default answered before the neighbours were asked for; one alone, the document carries alone.
	all := `["bundle","path","type","title","description","status","trust_tier","stale","heading","score","version","snippet","links","tags","updated"]`
	listed := e.must(toolMemorySearch, `{"query":"rollback","bundle":"ops","limit":5,"mode":"word","fields":`+all+`}`)
	full := e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","mode":"word","hops":1,"fields":`+all+`}`)
	listedHits, fullDocs := packObjects(t, listed, "hits"), packObjects(t, full, "documents")
	for i, doc := range fullDocs {
		kept := map[string]any{}
		maps.Copy(kept, doc)
		delete(kept, "passage")
		delete(kept, "neighbors")
		assert.Equal(t, listedHits[i], kept, "with every key named, a document is the search's hit beside its passage and its neighbours")
		assert.Contains(t, doc, "neighbors", "hops 1 answers the neighbours")
	}
	for key, value := range map[string]any{"type": "Note", keyStatus: "stable", keyVersion: float64(1)} {
		for _, doc := range packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","mode":"word","fields":["`+key+`"]}`), "documents") {
			assert.Equal(t, map[string]any{key: value, "passage": doc["passage"]}, doc, "%s alone, the passage always beside", key)
		}
	}
	for _, doc := range packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","mode":"word","fields":["path"]}`), "documents") {
		assert.Len(t, doc, 2, "path and the passage, nothing else")
	}
	// A base is carried where the search named none — by the default, and by a projection that names it.
	for _, doc := range packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","mode":"word","bundle":"ops","fields":["path"]}`), "documents") {
		assert.NotContains(t, doc, keyBundle)
	}
	for _, c := range []struct {
		args string
		want bool
	}{
		{`{"query":"rollback deploy registry mirror","mode":"word"}`, true},
		{`{"query":"rollback deploy registry mirror","mode":"word","fields":["path"]}`, false},
		{`{"query":"rollback deploy registry mirror","mode":"word","fields":["bundle","path"]}`, true},
	} {
		for _, doc := range packObjects(t, e.must(toolMemoryContext, c.args), "documents") {
			_, named := doc[keyBundle]
			assert.Equal(t, c.want, named, "the base where no one is named, named by fields otherwise: %s", c.args)
		}
	}
	deploy := packDoc(t, fullDocs, "notes/deploy")
	passage, _ := deploy["passage"].(string)
	assert.Contains(t, passage, "bakes an image", "the passage is the chunk the search matched")
	assert.Equal(t, []string{"notes/registry out 1", "notes/rollback out 1"}, packRows(t, deploy), "those that leave, by path; the one that reaches it is the same concept, once")
	assert.Equal(t, map[string]any{keyPath: "notes/registry", keyTitle: "Registry", keyType: "Note", keyKind: "link", "out": true, "hops": float64(1)},
		packObjects(t, deploy, "neighbors")[0], "a neighbour as memory_links reads it, with its hop")
	assert.NotContains(t, pack, "truncated", "nothing was cut or dropped")

	// The second hop, through each first-hop neighbour in its order.
	two := e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","hops":2}`)
	assert.Equal(t, []string{"notes/registry out 1", "notes/rollback out 1", "notes/mirror in 2 via notes/registry"}, packRows(t, packDoc(t, packObjects(t, two, "documents"), "notes/deploy")))

	// hops 0, the default, answers no neighbour; passage_bytes 0 answers no passage — the other stays.
	for _, doc := range packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","hops":0,"passage_bytes":800}`), "documents") {
		assert.NotContains(t, doc, "neighbors")
		assert.Contains(t, doc, "passage")
	}
	for _, doc := range packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","hops":1,"passage_bytes":0}`), "documents") {
		assert.NotContains(t, doc, "passage")
		assert.Contains(t, doc, "neighbors")
	}
	for _, doc := range packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","passage_bytes":20}`), "documents") {
		p, _ := doc["passage"].(string)
		assert.LessOrEqual(t, len(strings.Split(p, " …(+")[0]), 20, "%v: the passage is cut to its bytes", doc[keyPath])
		assert.Contains(t, p, " …(+", "a cut passage ends with the marker")
	}

	// limit 1 is the search's first hit alone; 20 is every hit there is.
	assert.Equal(t, packNamed(docs)[:1], packNamed(packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","mode":"word","limit":1}`), "documents")))
	assert.Equal(t, packNamed(docs), packNamed(packObjects(t, e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","mode":"word","limit":20}`), "documents")))

	// A query with no hit answers an empty pack, and no error.
	empty := e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","path_prefix":"nowhere/"}`)
	assert.Equal(t, []any{}, empty["documents"], "documents is a list, never null")
	assert.NotContains(t, empty, "truncated")
}

func TestContextRefusals(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	packBase(t, f)

	// What the schema refuses: the bounds of the three of the pack's own; and a key of fields that is
	// no document's — the search's passage and size, and one nobody's.
	for args, want := range map[string]string{
		`{"query":"rollback","limit":0}`:            "limit",
		`{"query":"rollback","limit":21}`:           "limit",
		`{"query":"rollback","hops":3}`:             "hops",
		`{"query":"rollback","passage_bytes":4001}`: "passage_bytes",
		`{"query":"rollback","fields":["text"]}`:    "fields",
		`{"query":"rollback","fields":["bytes"]}`:   "fields",
		`{"query":"rollback","fields":["passage"]}`: "fields",
		`{"query":"rollback","fields":[]}`:          "fields",
		`{}`:                                        "query",
	} {
		text := e.fails(toolMemoryContext, args)
		assert.Contains(t, text, "validating", args)
		assert.Contains(t, text, want, args)
	}
	// The search's bounds, refused as the search refuses them.
	assert.Contains(t, e.fails(toolMemoryContext, `{"query":"rollback","tags_match":"some"}`), "tags_match")
	assert.Contains(t, e.fails(toolMemoryContext, `{"query":"rollback","created_after":"yesterday"}`), "created_after")

	// A token without the read scope is refused with the scope it needs.
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryContext, `{"query":"rollback"}`), `this token (write-only) has no "read" scope`)

	// The bundle restriction holds in every mode of the search: a base outside the token's list is never
	// in the pack, and asked by its name it is as unknown.
	f.put(t, "beta", "notes/rollback", "---\ntype: Note\ntitle: Rollback\n---\n# Rollback\n\nA rollback of another base, a rollback again.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	lean := f.endpoint(t, restricted)
	for _, mode := range []string{"hybrid", "vector", "word"} {
		docs := packObjects(t, lean.must(toolMemoryContext, `{"query":"rollback","mode":"`+mode+`"}`), "documents")
		require.NotEmpty(t, docs, "%s answers the base it may read", mode)
		for _, doc := range docs {
			assert.Equal(t, opsBundle, doc[keyBundle], "%s: a base outside the token's list is never in the pack", mode)
		}
		assert.Contains(t, lean.fails(toolMemoryContext, `{"query":"rollback","bundle":"beta","mode":"`+mode+`"}`), "not found", mode)
	}

	// An inspected pack is a look: no show is counted and the journal keeps no row. One that is not
	// counts each hit it shows as the search counts a hit it shows, and never as an opening.
	reads := func() map[string]any {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/rollback","inspect":true}`)["reads"].(map[string]any)
	}
	rows := func() (n int) {
		zero := int64(0)
		page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 1000)
		require.NoError(t, err)
		for _, row := range page.Journal {
			if row.Name == toolMemoryContext {
				n++
			}
		}
		return n
	}
	shown := func(r map[string]any) float64 {
		return r["shown_vector"].(float64) + r["shown_word"].(float64) + r["shown_w"].(float64)
	}
	before, journaled := reads(), rows()
	e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops","inspect":true}`)
	assert.Equal(t, before, reads(), "an inspected pack counts nothing")
	assert.Equal(t, journaled, rows(), "an inspected call leaves no journal row")
	// Refused for its arguments, it leaves no row either: the look is marked before its arguments are
	// read. A scope's refusal stays a row, as on every tool.
	assert.Contains(t, e.fails(toolMemoryContext, `{"query":"rollback","created_after":"yesterday","inspect":true}`), "created_after")
	assert.Equal(t, journaled, rows(), "an inspected call refused for its arguments leaves no journal row")
	e.must(toolMemorySearch, `{"query":"rollback","bundle":"ops"}`)
	mid := reads()
	e.must(toolMemoryContext, `{"query":"rollback","bundle":"ops"}`)
	after := reads()
	assert.Equal(t, before["opened"], after["opened"], "a pack opens nothing")
	assert.Positive(t, shown(mid)-shown(before), "the search counts the hit it shows")
	assert.Equal(t, shown(mid)-shown(before), shown(after)-shown(mid), "a hit the pack shows is counted as the search counts it")
	assert.Equal(t, journaled+1, rows(), "the call is a row")
}

// The pack's input is the search's choosing arguments as the search's schema spells them — never a
// second spelling — without the listing's limit, its fields the listing's keys, and with the pack's
// own four.
func TestContextSchemaMirrorsTheSearch(t *testing.T) {
	var search, pack struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
		Additional bool           `json:"additionalProperties"`
	}
	require.NoError(t, json.Unmarshal([]byte(searchSchema), &search))
	require.NoError(t, json.Unmarshal(contextSchema(), &pack))
	assert.Equal(t, []string{"query"}, pack.Required)
	assert.False(t, pack.Additional, "a misspelled argument is an error")
	assert.NotEqual(t, search.Properties["limit"], pack.Properties["limit"], "the pack's limit is its own: the hits it holds")
	// The pack's fields is the search's without its passage and its size — the listing's fifteen, the search's
	// constant — with the pack's own default said: its bounds are the search's, and it is described on its own.
	searchFields, packFieldsInput := search.Properties["fields"].(map[string]any), pack.Properties["fields"].(map[string]any)
	assert.Subset(t, searchFields["items"].(map[string]any)["enum"], everyListingKey, "each of the pack's is a key of the search's")
	enum, err := json.Marshal(packFieldsInput["items"].(map[string]any)["enum"])
	require.NoError(t, err)
	assert.JSONEq(t, `["bundle","path","type","title","description","status","trust_tier","stale","heading","score","version","snippet","links","tags","updated"]`, string(enum), "the pack names the listing's keys, and nothing else")
	assert.Equal(t, searchFields["uniqueItems"], packFieldsInput["uniqueItems"])
	assert.Equal(t, searchFields["minItems"], packFieldsInput["minItems"])
	assert.NotEqual(t, searchFields[keyDescription], packFieldsInput[keyDescription], "the pack's default is said in its own words")
	delete(search.Properties, "limit")
	delete(search.Properties, "fields")
	// The listing's own and the opening's own: facets, several queries and the open pair are
	// memory_search's, not the pack's.
	assert.NotContains(t, pack.Properties, "facets")
	assert.NotContains(t, pack.Properties, "queries")
	delete(search.Properties, "facets")
	delete(search.Properties, "queries")
	for _, name := range openSchemaProperties {
		assert.NotContains(t, pack.Properties, name, "not the pack's")
		delete(search.Properties, name)
	}
	delete(pack.Properties, "fields")
	for _, name := range []string{"limit", "passage_bytes", "hops", "inspect"} {
		assert.Contains(t, pack.Properties, name)
		delete(pack.Properties, name)
	}
	require.Len(t, pack.Properties, len(search.Properties), "every choosing argument of the search is the pack's, and nothing more")
	// The pack's entry is the search's — its bounds, never a second spelling — with its description a pointer:
	// the full text stands in memory_search's alone, and the catalog does not carry it twice.
	for name, property := range search.Properties {
		want := maps.Clone(property.(map[string]any))
		got, ok := pack.Properties[name].(map[string]any)
		require.True(t, ok, "%s is an object in the pack", name)
		if _, described := want[keyDescription]; described {
			assert.Equal(t, asSearchDesc, got[keyDescription], "%s points at memory_search's description", name)
			delete(want, keyDescription)
			delete(got, keyDescription)
		}
		assert.Equal(t, want, got, "%s, as the search's schema spells it", name)
	}
}

// A pack stands under the byte budget, and nothing changes the order of its entries: the passages are
// cut first, each to one share; then the neighbours of the last entries go; then the entries
// themselves are dropped, counted and named.
func TestContextFitsTheByteBudget(t *testing.T) {
	f := newFixture(t)
	// Long passages and a hub of links: three notes of a search, each linked to twenty hosts.
	for i, p := range []string{"hub-one", "hub-two", "hub-three"} {
		var body strings.Builder
		for j := range maxPackNeighbors {
			fmt.Fprintf(&body, "[Hub %02d](/hosts/hub-%02d.md) ", j, j)
		}
		// The word more times in each than in the last: the search's order is the ranks', not a tie's.
		f.put(t, opsBundle, "notes/"+p, fmt.Sprintf("---\ntype: Note\ntitle: %s\n---\n# %s\n\n%s%s\n", p, p, strings.Repeat("hub ", 30*(i+1)), body.String()))
	}
	for i := range maxPackNeighbors {
		f.put(t, opsBundle, fmt.Sprintf("hosts/hub-%02d", i), fmt.Sprintf("---\ntype: Host\ntitle: Hub %02d\n---\n# Hub %02d\n\nA host.\n", i, i))
	}
	tok := f.token(t, tokenReader)
	// The word leg alone: its ranks are the counts of the word, so two calls answer the same order.
	r, err := f.svc.Search(t.Context(), tok, &service.Query{Door: service.DoorMCP, Text: "hub", Bundle: opsBundle, Type: "Note", Mode: "word", Limit: maxContextLimit})
	require.NoError(t, err)
	require.Len(t, r.Hits, 3)
	sized := func(budget int) *Server { return New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget}) }
	texts := chunkTexts(r.Hits)
	// The neighbours are asked for here: the fit is read on a pack that has them to lose.
	whole, err := sized(1<<20).contextPack(t.Context(), tok, r, packOptions{limit: maxContextLimit, passageBytes: defaultPassageBytes, hops: 1, keep: packKeep(nil, opsBundle)})
	require.NoError(t, err)
	bare, err := sized(1<<20).contextPack(t.Context(), tok, r, packOptions{limit: maxContextLimit, passageBytes: 0, hops: 1, keep: packKeep(nil, opsBundle)})
	require.NoError(t, err)
	require.Len(t, bare.Documents[0].Neighbors, maxPackNeighbors)
	order := packViews(whole.Documents)
	clone := func(c contextOutput) contextOutput {
		c.Documents = slices.Clone(c.Documents)
		return c
	}
	// fit is src under a budget: what stands is the search's first entries, whole or cut, and what
	// went is counted.
	// passageBytes is the bound src's passages were cut by: what the fit cuts them by again.
	fit := func(src contextOutput, passageBytes, budget int) contextOutput {
		order := packViews(src.Documents)
		srv := sized(budget)
		c := clone(src)
		srv.fitContext(&c, texts, passageBytes)
		assert.LessOrEqual(t, jsonBytes(c), budget, "the pack stands under the budget")
		assert.True(t, c.Truncated, "and says it was cut")
		kept := packViews(c.Documents)
		assert.Equal(t, order[:len(kept)], kept, "the entries that stand are the search's first, in its order")
		assert.Equal(t, c.Dropped, len(order)-len(kept), "dropped is how many went")
		if len(kept) == len(order) {
			assert.Empty(t, c.DroppedPaths, "nothing dropped, none named")
		} else {
			assert.Equal(t, order[len(kept):], c.DroppedPaths, "and dropped_paths names them")
		}
		// The neighbours go from the last entry: the entries before the first without them keep theirs.
		lost := slices.IndexFunc(c.Documents, func(d documentView) bool { return d.Neighbors == nil })
		if lost == -1 {
			lost = len(c.Documents)
		}
		for i, d := range c.Documents {
			if i < lost {
				assert.Len(t, d.Neighbors, maxPackNeighbors, "entry %d keeps its neighbours", i)
			} else {
				assert.Nil(t, d.Neighbors, "entry %d lost its neighbours", i)
			}
		}
		for i, d := range c.Documents {
			if p := d.Passage; p != src.Documents[i].Passage {
				assert.Contains(t, p, " …(+", "a cut passage ends with the marker")
			}
		}
		return c
	}

	// One byte under the whole: the passages are cut to one share and nothing else goes.
	cut := fit(whole, defaultPassageBytes, jsonBytes(whole)-1)
	assert.Len(t, cut.Documents, len(order))
	assert.Zero(t, cut.Dropped)
	shares := map[int]bool{}
	for i, d := range cut.Documents {
		assert.Len(t, d.Neighbors, maxPackNeighbors)
		if d.Passage != whole.Documents[i].Passage {
			shares[len(strings.Split(d.Passage, " …(+")[0])] = true
		}
	}
	assert.Positive(t, len(shares), "a passage was cut")
	assert.Len(t, shares, 1, "each cut passage is cut to the same share")

	// Under the whole by the last entry's neighbours: they go first, and no entry with them.
	last := jsonBytes(bare.Documents[len(order)-1].Neighbors)
	lean := fit(bare, 0, jsonBytes(bare)-last-30)
	assert.Len(t, lean.Documents, len(order))
	assert.Nil(t, lean.Documents[len(order)-1].Neighbors, "the last entry's neighbours went")

	// Smaller and smaller: the entries go from the end, counted and named, and the last of them leaves
	// an empty pack that fits.
	bareOrder := packViews(bare.Documents)
	// Every entry dropped and each of them named is the smallest pack that loses nothing; under it the
	// paths go from the last, dropped still saying how many went.
	allDropped := bare
	allDropped.Documents, allDropped.Dropped, allDropped.DroppedPaths, allDropped.Truncated = nil, len(bareOrder), bareOrder, true
	for budget := jsonBytes(bare) - 1; budget > jsonBytes(allDropped); budget -= 37 {
		fit(bare, 0, budget)
	}
	dropped := fit(bare, 0, jsonBytes(allDropped)+1)
	assert.Empty(t, dropped.Documents)
	assert.Equal(t, bareOrder, dropped.DroppedPaths)
	noPaths := clone(allDropped)
	noPaths.DroppedPaths = nil
	named := clone(allDropped)
	sized(jsonBytes(noPaths)+40).fitContext(&named, texts, 0) // the key and one path, not two
	assert.LessOrEqual(t, jsonBytes(named), jsonBytes(noPaths)+40)
	assert.Equal(t, len(bareOrder), named.Dropped)
	require.NotEmpty(t, named.DroppedPaths, "a path that fits is named")
	assert.Equal(t, bareOrder[:len(named.DroppedPaths)], named.DroppedPaths, "the first of them, in the search's order")

	// On the wire: the same pack, read by a client.
	e := &endpoint{t: t, url: served(t, sized(jsonBytes(allDropped)+1)), token: f.plain[tokenReader]}
	page := e.must(toolMemoryContext, `{"query":"hub","bundle":"ops","type":"Note","passage_bytes":0,"limit":20,"mode":"word"}`)
	assert.Equal(t, []any{}, page["documents"])
	assert.True(t, page["truncated"].(bool))
	assert.Equal(t, float64(len(bareOrder)), page["dropped"])
	paths := make([]string, 0, len(bareOrder))
	for _, p := range page["dropped_paths"].([]any) {
		paths = append(paths, fmt.Sprint(p))
	}
	slices.Sort(paths)
	assert.ElementsMatch(t, bareOrder, paths, "each as a client reads it; the order is the call's own search's, held above on one pack")
}

// packViews is the paths of a pack's entries, in their order.
func packViews(docs []documentView) []string {
	out := make([]string, 0, len(docs))
	for i := range docs {
		out = append(out, docs[i].Path)
	}
	return out
}

// A passage is cut from its chunk, never from a passage already cut: the marker is written once, from
// the prefix kept, and counts the bytes of the chunk left out — not of the passage the pack began with.
func TestContextCutCountsFromTheChunk(t *testing.T) {
	chunk := strings.Repeat("a", 1000)
	// Truncated, as every cut pack says it is: the budget is measured with the key in it.
	whole := contextOutput{Truncated: true, Documents: []documentView{{Path: "notes/one"}}}
	at := func(n int) contextOutput {
		c := whole
		c.Documents = slices.Clone(whole.Documents)
		c.Documents[0].Passage = packPassage(chunk, n)
		return c
	}
	// The pack began with the chunk to 800 bytes; the budget keeps 400 of them.
	budget := jsonBytes(at(400))
	assert.Greater(t, jsonBytes(at(401)), budget, "400 is the largest cap that fits")
	c := at(800)
	sized := New(nil, &Options{Version: testVersion, MaxResultBytes: budget})
	sized.fitContext(&c, []string{chunk}, 800)
	p := c.Documents[0].Passage
	assert.Equal(t, strings.Repeat("a", 400)+" …(+600 bytes)", p, "one marker, counting from the chunk")
	assert.Equal(t, 1, strings.Count(p, "(+"))
	assert.LessOrEqual(t, jsonBytes(c), budget, "the answer stands within its budget")
	assert.True(t, c.Truncated)
}

// A passage's size does not grow with its cap — a whole one carries no marker — so the cap that fits is
// read from the breakpoints down, never by halves alone: halves from the middle meet a cap where the
// longer passage is cut and marked, refuse it and settle below caps that fit.
func TestContextCapReadFromTheBreakpoints(t *testing.T) {
	long, short := strings.Repeat("a", 100), strings.Repeat("b", 51)
	texts := []string{long, short}
	whole := contextOutput{Truncated: true, Documents: []documentView{{Path: "notes/one", Passage: long}, {Path: "notes/two", Passage: short}}}
	at := func(n int) contextOutput {
		c := whole
		c.Documents = slices.Clone(whole.Documents)
		c.Documents[0].Passage, c.Documents[1].Passage = packPassage(long, n), packPassage(short, n)
		return c
	}
	// A remaining budget of 120 bytes for the two passages: the largest cap under it is 53.
	budget := jsonBytes(at(53))
	assert.Greater(t, jsonBytes(at(54)), budget)
	assert.LessOrEqual(t, jsonBytes(at(51)), budget, "51 fits: the short passage whole")
	assert.Greater(t, jsonBytes(at(50)), budget, "50 does not: both cut, both marked")
	c := whole
	New(nil, &Options{Version: testVersion, MaxResultBytes: budget}).fitContext(&c, texts, defaultPassageBytes)
	assert.Equal(t, strings.Repeat("a", 53)+" …(+47 bytes)", c.Documents[0].Passage, "the largest cap that fits, not the 46 the halves alone settle at")
	assert.Equal(t, short, c.Documents[1].Passage, "the short passage stands whole")
	assert.LessOrEqual(t, jsonBytes(c), budget)
}
