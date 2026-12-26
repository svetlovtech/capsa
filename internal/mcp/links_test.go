package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// linkHub seeds the graph memory_links is asked about: a links to b, c and d, and b links back to a.
// b and c carry a title; d carries none, and its title in an answer is the last segment of its path.
func linkHub(t *testing.T, f *fixture) {
	t.Helper()
	for _, p := range []string{"b", "c"} {
		f.put(t, opsBundle, "hosts/"+p, "---\ntype: Host\ntitle: "+strings.ToUpper(p)+"\n---\n# "+strings.ToUpper(p)+"\n\nA host.\n")
	}
	f.put(t, opsBundle, "hosts/d", "---\ntype: Host\n---\n# D\n\nA host with no title of its own.\n")
	f.put(t, opsBundle, "hosts/b", "---\ntype: Host\ntitle: B\n---\n# B\n\nThe registry, as [A](/hosts/a.md) says.\n")
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\ntitle: A\n---\n# A\n\nSee [B](/hosts/b.md), [C](/hosts/c.md) and [D](/hosts/d.md).\n")
}

// toB, toC, toD are a's links that leave it; fromB is the link of b's that reaches a.
func linkRow(path, title, direction string) map[string]any {
	return map[string]any{keyPath: path, keyTitle: title, keyType: "Host", keyKind: "link", "direction": direction}
}

// linkTotal is a page's total as the JSON a client reads carries it.
func linkTotal(page map[string]any) int {
	n, _ := page["total"].(float64)
	return int(n)
}

func linkPaths(t *testing.T, page map[string]any) []string {
	t.Helper()
	links, ok := page["links"].([]any)
	require.True(t, ok, "links is a list")
	out := make([]string, 0, len(links))
	for _, l := range links {
		row, _ := l.(map[string]any)
		out = append(out, fmt.Sprintf("%v", row[keyPath])+" "+fmt.Sprintf("%v", row["direction"]))
	}
	return out
}

// memory_links answers what is linked to a concept, both ways: the links that leave it first, by kind
// then by path, then those that reach it — each with a title never empty, a type and a kind — and how
// many the direction names. The direction keeps one way. A page is walked by its cursor, which belongs
// to the call it was made for alone.
func TestLinksAnswerTheGraph(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	linkHub(t, f)

	page := e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/a"}`)
	assert.Equal(t, []string{"hosts/b out", "hosts/c out", "hosts/d out", "hosts/b in"}, linkPaths(t, page), "those that leave, by path; then those that reach")
	assert.Equal(t, 4, linkTotal(page), "both ways")
	assert.Equal(t, "hosts/a", page[keyPath])
	assert.Equal(t, opsBundle, page[keyBundle])
	assert.False(t, page["has_more"].(bool), "one page")
	assert.NotContains(t, page, "next_cursor")
	assert.NotContains(t, page, "truncated")
	assert.NotContains(t, page, "content", "no content is answered")
	links := page["links"].([]any)
	assert.Equal(t, linkRow("hosts/b", "B", "out"), links[0])
	assert.Equal(t, linkRow("hosts/d", "d", "out"), links[2], "a concept without a title is named by the last segment of its path")
	assert.Equal(t, linkRow("hosts/b", "B", "in"), links[3])
	for _, key := range []string{"Path", "Title", "Type", "Kind", "Direction", "Out"} {
		assert.NotContains(t, links[0], key)
	}

	page = e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/a","direction":"out"}`)
	assert.Equal(t, []string{"hosts/b out", "hosts/c out", "hosts/d out"}, linkPaths(t, page))
	assert.Equal(t, 3, linkTotal(page), "the links that leave alone")
	page = e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/a","direction":"in"}`)
	assert.Equal(t, []string{"hosts/b in"}, linkPaths(t, page))
	assert.Equal(t, 1, linkTotal(page), "the links that reach alone")

	// A second page by the cursor: none twice, none left out, and no page after the last.
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		args := `{"bundle":"ops","path":"hosts/a","limit":2`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page = e.must(toolMemoryLinks, args+`}`)
		for _, p := range linkPaths(t, page) {
			assert.False(t, seen[p], "%s twice", p)
			seen[p] = true
		}
		assert.Equal(t, 4, linkTotal(page), "the same total on every page")
		pages++
		more, _ := page["has_more"].(bool)
		next, _ := page["next_cursor"].(string)
		if !more {
			assert.Empty(t, next, "no cursor after the last page")
			break
		}
		assert.NotEmpty(t, next, "a cursor where a page follows")
		cursor = next
		require.Less(t, pages, 4, "the pages end")
	}
	assert.Equal(t, 2, pages)
	assert.Len(t, seen, 4, "every link came through")

	// The cursor belongs to the call it was made for: another direction, concept or bundle refuses it.
	first := e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/a","limit":2}`)
	cursor, _ = first["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	for _, args := range []string{
		`{"bundle":"ops","path":"hosts/a","direction":"out","cursor":` + js(cursor) + `}`,
		`{"bundle":"ops","path":"hosts/b","cursor":` + js(cursor) + `}`,
		`{"bundle":"beta","path":"hosts/a","cursor":` + js(cursor) + `}`,
		`{"bundle":"ops","path":"hosts/a","cursor":"` + strings.Repeat("A", 16) + `"}`,
	} {
		assert.Contains(t, e.fails(toolMemoryLinks, args), "another call", args)
	}

	// A concept with no links answers an empty page, and counts no read: nothing was shown of it.
	f.put(t, opsBundle, "hosts/alone", "---\ntype: Host\ntitle: Alone\n---\n# Alone\n")
	page = e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/alone"}`)
	assert.Equal(t, []any{}, page["links"], "links is a list, never null")
	assert.Zero(t, linkTotal(page))
	assert.False(t, page["has_more"].(bool))
}

func TestLinksRefusals(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, "beta", "notes/x", "---\ntype: Note\ntitle: x\n---\nNote x.\n")
	f.put(t, opsBundle, "notes/y", "---\ntype: Note\ntitle: y\n---\nNote y.\n")

	// An unknown concept answers as memory_get answers it: the same words, the tool's name apart.
	for _, args := range []string{`{"bundle":"ops","path":"hosts/a"}`, `{"bundle":"beta","path":"notes/nowhere"}`} {
		get := e.fails(toolMemoryGet, args)
		assert.Contains(t, get, "not found", args)
		assert.Equal(t, strings.Replace(get, toolMemoryGet, toolMemoryLinks, 1), e.fails(toolMemoryLinks, args), args)
	}

	// A base the token may not read reads as an unknown one: the same answer, and no link of it named.
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	lean := f.endpoint(t, restricted)
	for _, tool := range []string{toolMemoryGet, toolMemoryLinks} {
		assert.Contains(t, lean.fails(tool, `{"bundle":"beta","path":"notes/x"}`), "not found", tool)
	}
	assert.Contains(t, lean.fails(toolMemoryLinks, `{"bundle":"beta","path":"notes/x","cursor":"e30"}`), "another call")

	// A token without the read scope is refused with the scope it needs.
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryLinks, `{"bundle":"ops","path":"hosts/a"}`), `this token (write-only) has no "read" scope`)

	// What the schema refuses: a direction that is none of the three, a limit over its bound.
	for args, want := range map[string]string{
		`{"bundle":"ops","path":"hosts/a","direction":"sideways"}`: "direction",
		`{"bundle":"ops","path":"hosts/a","limit":101}`:            "limit",
		`{"bundle":"ops","path":"hosts/a","limit":0}`:              "limit",
		`{"bundle":"ops"}`: keyPath,
		`{"bundle":"ops","path":"hosts/a","dirs":"out"}`: "dirs",
	} {
		text := e.fails(toolMemoryLinks, args)
		assert.Contains(t, text, "validating", args)
		assert.Contains(t, text, want, args)
	}
}

// A hub's page is cut to the byte budget: the links left out are the next page's, the cursor goes after
// the last one kept, and the answer says it was cut.
func TestLinksPageFitsTheByteBudget(t *testing.T) {
	f := newFixture(t)
	for i := range 40 {
		f.put(t, opsBundle, fmt.Sprintf("hosts/hub-%02d", i), fmt.Sprintf("---\ntype: Host\ntitle: Hub %02d\n---\n# Hub %02d\n\nA host.\n", i, i))
	}
	var body strings.Builder
	for i := range 40 {
		fmt.Fprintf(&body, "[Hub %02d](/hosts/hub-%02d.md) ", i, i)
	}
	f.put(t, opsBundle, "hosts/hub", "---\ntype: Host\ntitle: Hub\n---\n# Hub\n\n"+body.String()+"\n")
	srv := New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1500})
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenReader]}

	page := e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/hub","limit":100}`)
	kept := len(page["links"].([]any))
	assert.Less(t, kept, 40, "the page was cut")
	assert.Positive(t, kept)
	assert.Equal(t, 40, linkTotal(page), "and total is what the direction names")
	assert.True(t, page["truncated"].(bool), "the answer says rows were left out")
	assert.True(t, page["has_more"].(bool))
	cursor, _ := page["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	seen := map[string]bool{}
	for _, p := range linkPaths(t, page) {
		seen[p] = true
	}
	for cursor != "" {
		page = e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/hub","limit":100,"cursor":`+js(cursor)+`}`)
		for _, p := range linkPaths(t, page) {
			assert.False(t, seen[p], "%s twice", p)
			seen[p] = true
		}
		more, _ := page["has_more"].(bool)
		cursor, _ = page["next_cursor"].(string)
		if !more {
			assert.Empty(t, cursor)
			assert.NotContains(t, page, "truncated", "the last page is whole")
			break
		}
		require.NotEmpty(t, cursor)
	}
	assert.Len(t, seen, 40, "every link came through, none twice")
}

// memory_get answers a neighbour with its title and its type.
func TestGetAnswersTitledNeighbors(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	linkHub(t, f)
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"hosts/a"}`)
	neighbors := get["neighbors"].([]any)
	require.Len(t, neighbors, 4)
	for _, n := range neighbors {
		row, _ := n.(map[string]any)
		assert.Equal(t, "Host", row[keyType], "%v", row[keyPath])
		assert.NotEqual(t, "", row[keyTitle], "%v: a title never empty", row[keyPath])
	}
	assert.Contains(t, neighbors, map[string]any{keyPath: "hosts/d", keyTitle: "d", keyType: "Host", keyKind: "link", "out": true})
}
