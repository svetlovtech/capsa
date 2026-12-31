package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// With the test server: the facets on a fixture of several types and folders, through the tool.
func TestSearchAnswersFacets(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for i := range 4 {
		f.put(t, opsBundle, "notes/n"+pad(i), "---\ntype: Note\ntitle: n"+pad(i)+"\n---\n# n"+pad(i)+"\n\nРеестр порта и его карты "+pad(i)+".\n")
	}
	for i := range 2 {
		f.put(t, opsBundle, "runbooks/r"+pad(i), "---\ntype: Runbook\ntitle: r"+pad(i)+"\n---\n# r"+pad(i)+"\n\nРеестр порта "+pad(i)+".\n")
	}
	got := e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","mode":"word","facets":true,"limit":3}`)
	facets, ok := got["facets"].(map[string]any)
	require.True(t, ok, "facets asked for: answered, %v", got)
	assert.Equal(t, []any{map[string]any{"key": "Note", "n": float64(4)}, map[string]any{"key": "Runbook", "n": float64(2)}}, facets["by_type"])
	assert.Equal(t, []any{map[string]any{"key": "notes", "n": float64(4)}, map[string]any{"key": "runbooks", "n": float64(2)}}, facets["by_folder"])
	assert.Len(t, got["hits"], 3, "the page is the limit's; the facets count the candidates before the cut")

	// A filter is applied before the count: the facets say where the answer lives now.
	got = e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","mode":"word","facets":true,"type":"Runbook"}`)
	facets = got["facets"].(map[string]any)
	assert.Equal(t, []any{map[string]any{"key": "Runbook", "n": float64(2)}}, facets["by_type"])

	// Not asked for: the key is absent.
	plain := e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","mode":"word"}`)
	assert.NotContains(t, plain, "facets")
}

// With the test server: several queries in one call — the groups in the queries' order, the refusals, a
// row of the query log a query, and the token's restriction by base on every query.
func TestSearchAnswersSeveralQueriesInOneCall(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/registry", "---\ntype: Note\ntitle: registry\n---\n# Реестр порта\n\nРеестр порта и его карты.\n")
	f.put(t, opsBundle, "notes/deploy", "---\ntype: Note\ntitle: deploy\n---\n# Деплой\n\nДеплой идёт через ansible.\n") //nolint:dupword // the word stands in the heading and in the body: the fixture's text
	f.put(t, "beta", "deploy", "---\ntype: Note\ntitle: beta\n---\n# Деплой\n\nДеплой беты.\n")                          //nolint:dupword // the word stands in the heading and in the body: the fixture's text

	got := e.must(toolMemorySearch, `{"queries":["деплой","реестр","реестр"],"bundle":"ops","mode":"word"}`)
	groups, ok := got["groups"].([]any)
	require.True(t, ok, "queries given: groups answered, %v", got)
	require.Len(t, groups, 3)
	assert.Empty(t, got["hits"], "the answer's own hits are empty: each group carries its own")
	for i, query := range []string{"деплой", "реестр", "реестр"} {
		g := groups[i].(map[string]any)
		assert.Equal(t, query, g["query"], "the groups stand in the queries' order")
		assert.Equal(t, "fts", g["mode"])
		require.Len(t, g["hits"], 1)
		assert.Equal(t, "notes/"+map[string]string{"деплой": "deploy", "реестр": "registry"}[query], g["hits"].([]any)[0].(map[string]any)["path"])
	}
	assert.NotContains(t, groups[0].(map[string]any), "groups", "a group carries no groups")

	// The choosing arguments apply to each: a limit is each group's, and facets are each group's own.
	got = e.must(toolMemorySearch, `{"queries":["реестр порта","деплой"],"bundle":"ops","mode":"word","limit":1,"facets":true}`)
	groups = got["groups"].([]any)
	first, second := groups[0].(map[string]any), groups[1].(map[string]any)
	assert.Len(t, second["hits"], 1)
	assert.Equal(t, []any{map[string]any{"key": "notes", "n": float64(1)}}, first["facets"].(map[string]any)["by_folder"])
	assert.Equal(t, []any{map[string]any{"key": "notes", "n": float64(1)}}, second["facets"].(map[string]any)["by_folder"])
	assert.Equal(t, "notes/registry", first["hits"].([]any)[0].(map[string]any)["path"])
	assert.Equal(t, "notes/deploy", second["hits"].([]any)[0].(map[string]any)["path"])
	assert.NotContains(t, got, "facets", "the answer's own facets are a group's when there are groups")

	// The refusals, before any search: the two together, neither, and nothing but space. Neither is the
	// schema's refusal — one or the other (anyOf) — and it names both properties.
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр","queries":["деплой"],"bundle":"ops"}`), "query and queries")
	neither := e.fails(toolMemorySearch, `{"bundle":"ops"}`)
	assert.Contains(t, neither, `missing properties: ["query"]`)
	assert.Contains(t, neither, `missing properties: ["queries"]`)
	assert.Contains(t, e.fails(toolMemorySearch, `{"queries":["реестр","  "],"bundle":"ops"}`), "nothing but space")

	// A row of the query log a query — five for the two calls, the newest first — and none for a refused call.
	rows, err := f.repo.RecentQueries(t.Context(), 20)
	require.NoError(t, err)
	logged := make([]string, 0, len(rows))
	for _, row := range rows {
		logged = append(logged, row.Query)
	}
	assert.Equal(t, []string{"деплой", "реестр порта", "реестр", "реестр", "деплой"}, logged)

	// The restriction by base holds on every query: a token of ops alone is never answered beta, by any query.
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	r := &endpoint{t: t, url: served(t, f.srv), token: restricted}
	got = r.must(toolMemorySearch, `{"queries":["деплой","реестр"],"mode":"word"}`)
	for _, g := range got["groups"].([]any) {
		for _, h := range g.(map[string]any)["hits"].([]any) {
			assert.Equal(t, opsBundle, h.(map[string]any)["bundle"])
		}
	}
	// A query naming a foreign bundle is refused on every query, as an unknown one is.
	assert.Contains(t, r.fails(toolMemorySearch, `{"queries":["деплой"],"bundle":"beta"}`), "bundle not found: beta")
}

// With the test server: the listing a group's hit is — the projection, the title, the bundle where none is named.
func TestSearchGroupsHitsAreShapedAsOneAnswers(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/registry", "---\ntype: Note\n---\n# Реестр порта\n\nРеестр порта и его карты.\n")
	got := e.must(toolMemorySearch, `{"queries":["реестр порта"],"mode":"word","fields":["path","score"]}`)
	groups := got["groups"].([]any)
	hits := groups[0].(map[string]any)["hits"].([]any)
	require.Len(t, hits, 1)
	keys := sortedKeys(t, hits[0].(map[string]any))
	assert.Equal(t, []string{"path", "score"}, keys, "the projection applies to a group's hits")
	assert.Equal(t, "notes/registry", hits[0].(map[string]any)["path"])
}
