package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// memory_digest is memory_changes' page where each change says the size of its difference and quotes its first
// changed line. The fixture: a concept stored, edited and deprecated — the three writes a digest is asked about.

const (
	digestPath    = "hosts/digest-a"
	digestContent = "---\ntype: Host\ntitle: Host A\ndescription: The first host.\n---\n# A\n\nFirst line.\n"
	digestEdited  = "Second line.\n\nThird line.\n"
)

// digestFixture makes the three writes through the tools, as an agent does, and answers the reader.
func digestFixture(t *testing.T) *endpoint {
	t.Helper()
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, digestPath, digestContent))
	w.must(toolMemoryEdit, fmt.Sprintf(`{"bundle":"ops","path":%q,"section":"A","content":%q}`, digestPath, digestEdited))
	w.must(toolMemoryDeprecate, fmt.Sprintf(`{"bundle":"ops","path":%q,"superseded_by":"runbooks/restore"}`, digestPath))
	return f.endpoint(t, f.plain[tokenReader])
}

// versionText is a version's content as memory_get answers it: the digest's figures are set against the
// versions read by hand.
func versionText(t *testing.T, e *endpoint, n int) string {
	t.Helper()
	return e.must(toolMemoryGet, fmt.Sprintf(`{"bundle":"ops","path":%q,"version":%d}`, digestPath, n))["content"].(string)
}

// bytesApart is the size of the difference between two texts as a test counts it by hand, with no alignment:
// every line one text has more than the other, with its newline. It equals the digest's figure where no
// line repeats — the fixture's.
func bytesApart(a, b string) int {
	count := func(s string) map[string]int {
		m := map[string]int{}
		for l := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
			m[l]++
		}
		return m
	}
	ca, cb := count(a), count(b)
	n := 0
	for l, k := range ca {
		n += max(k-cb[l], 0) * (len(l) + 1)
	}
	for l, k := range cb {
		n += max(k-ca[l], 0) * (len(l) + 1)
	}
	return n
}

// rowOf is the digest's row of a path and version.
func rowOf(t *testing.T, answer map[string]any, version int) map[string]any {
	t.Helper()
	rows, ok := answer["changes"].([]any)
	require.True(t, ok, "changes: %v", answer)
	for _, r := range rows {
		m := r.(map[string]any)
		if m["path"] == digestPath && m["version"] == float64(version) {
			return m
		}
	}
	t.Fatalf("no row of %s at version %d in %v", digestPath, version, answer)
	return nil
}

// The three writes answer in the feed's order — a creation, an edit, a deprecation — each with its size
// against the versions read by hand and its first changed line; a creation quotes its title and description.
func TestMemoryDigestAnswersACreationAnEditAndADeprecation(t *testing.T) {
	e := digestFixture(t)
	v1, v2, v3 := versionText(t, e, 1), versionText(t, e, 2), versionText(t, e, 3)
	got := e.must(toolMemoryDigest, `{"bundle":"ops","since":0,"limit":100}`)

	put := rowOf(t, got, 1)
	assert.Equal(t, "concept.put", put["kind"])
	assert.Equal(t, float64(len(v1)), put["diff_bytes"], "a creation's difference is its content's bytes")
	assert.Equal(t, "# A", put["first_line"], "a creation's first line is its body's first")
	assert.Equal(t, "Host A", put["title"])
	assert.Equal(t, "The first host.", put["description"])
	assert.Equal(t, "ops", put["bundle"])

	edit := rowOf(t, got, 2)
	assert.Equal(t, "concept.edit", edit["kind"])
	assert.Equal(t, float64(bytesApart(v1, v2)), edit["diff_bytes"], "the edit's difference, as two versions read by hand give it")
	assert.Equal(t, "Second line.", edit["first_line"])
	_, hasTitle := edit["title"]
	assert.False(t, hasTitle, "a title is a creation's alone")

	dep := rowOf(t, got, 3)
	assert.Equal(t, "concept.deprecate", dep["kind"])
	assert.Equal(t, float64(bytesApart(v2, v3)), dep["diff_bytes"])
	assert.Equal(t, "status: deprecated", dep["first_line"], "a frontmatter's change is quoted like any other")
	require.NotNil(t, dep["at"])
	assert.Contains(t, fmt.Sprint(dep["at"]), "T", "at is a time")

	// The actor is the token's name, as the feed answers it — an identifier, never content.
	feed := e.must(toolMemoryChanges, `{"bundle":"ops","since":0,"limit":100}`)
	for _, version := range []int{1, 2, 3} {
		assert.Equal(t, rowOf(t, feed, version)["actor"], rowOf(t, got, version)["actor"])
		assert.NotContains(t, rowOf(t, got, version)["actor"], "First line")
	}

	// The continuation is memory_changes': the whole page fits, nothing more follows.
	assert.Equal(t, false, got["has_more"])
	_, isNumber := got["next_cursor"].(float64)
	assert.True(t, isNumber, "over one log next_cursor is a number")
}

// A first changed line is cut to its two hundred bytes at a rune's edge.
func TestMemoryDigestCutsTheFirstLine(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, digestPath, digestContent))
	long := strings.Repeat("é", 150) // 300 bytes
	w.must(toolMemoryEdit, fmt.Sprintf(`{"bundle":"ops","path":%q,"section":"A","content":%q}`, digestPath, long+"\n"))
	e := f.endpoint(t, f.plain[tokenReader])
	row := rowOf(t, e.must(toolMemoryDigest, `{"bundle":"ops","since":0}`), 2)
	line := row["first_line"].(string)
	assert.LessOrEqual(t, len(line), 200)
	assert.True(t, strings.HasSuffix(line, "é") || len(line) < 200, "cut at a rune's edge")
	assert.Equal(t, "é", line[len(line)-len("é"):])
}

// The byte budget cuts a digest by its rows: a prefix keeps memory_changes' continuation of that prefix,
// the rest is the next page; a budget that cannot hold one row is refused, never an empty page.
func TestMemoryDigestIsCutByTheByteBudget(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	for i := range 8 {
		w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":"hosts/digest-%d","content":"---\ntype: Host\n---\n# H%d\n\nLine %d.\n"}`, i, i, i))
	}
	tight := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: budgetFloor})), token: f.plain[tokenReader]}
	cut := tight.must(toolMemoryDigest, `{"bundle":"ops","since":0}`)
	assert.LessOrEqual(t, len(compact(t, cut)), budgetFloor)
	assert.Equal(t, true, cut["has_more"])
	kept := cut["changes"].([]any)
	assert.NotEmpty(t, kept)
	assert.Less(t, len(kept), 8, "the page was cut")

	rest := tight.must(toolMemoryDigest, fmt.Sprintf(`{"bundle":"ops","since":%s}`, jsonNumber(int(cut["next_cursor"].(float64)))))
	seen := map[string]bool{}
	for _, r := range append(kept, rest["changes"].([]any)...) {
		seen[r.(map[string]any)["path"].(string)] = true
	}
	assert.Len(t, seen, 8, "the two pages name every change once")

	// A budget that cannot hold one change's row is an error naming the budget; the refusal is within
	// the budget too (docs/mcp.md §4): under one this small its own text is cut, and its head names it.
	tiny := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: 60})), token: f.plain[tokenReader]}
	refused := tiny.fails(toolMemoryDigest, `{"bundle":"ops","since":0}`)
	assert.Contains(t, refused, "the byte budget (", "an error naming the budget, not an empty page")
	assert.Contains(t, refused, markerAt, "the refusal's text is within the budget")
	// A baseline needs no row.
	assert.Empty(t, tiny.must(toolMemoryDigest, `{}`)["changes"])
}

// A token restricted to one bundle digests that bundle's changes alone, bundle named or not; the other's
// bundle is refused as an unknown one. The versions are read under the same rule: a row is never described
// from a bundle the token may not read.
func TestMemoryDigestHoldsTheRestrictionByBundle(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, digestPath, digestContent))
	w.must(toolMemoryStore, `{"bundle":"other","path":"hosts/other","content":"---\ntype: Host\n---\n# Other\n\nElsewhere.\n"}`)
	plain, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	e := &endpoint{t: t, url: served(t, f.srv), token: plain}
	for _, args := range []string{`{"since":0}`, `{"bundle":"ops","since":0}`} {
		rows := e.must(toolMemoryDigest, args)["changes"].([]any)
		require.NotEmpty(t, rows)
		for _, r := range rows {
			m := r.(map[string]any)
			assert.Equal(t, opsBundle, m["bundle"])
			assert.NotEqual(t, "hosts/other", m["path"])
		}
	}
	assert.Contains(t, e.fails(toolMemoryDigest, `{"bundle":"other","since":0}`), "other")
}
