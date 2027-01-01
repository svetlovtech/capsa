package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// memory_diff is the sections two versions of a concept differ by. The fixture: a concept stored with three
// sections, written again with one changed, one gone and one new.

const (
	diffPath = "hosts/diff-a"
	diffV1   = "---\ntype: Host\ntitle: Host A\n---\n# A\n\nFirst.\n\n## B\n\nSecond.\n\n# C\n\nThird.\n"
	diffV2   = "---\ntype: Host\ntitle: Host A\n---\n# A\n\nFirst changed.\n\n## B\n\nSecond.\n\n# D\n\nFourth.\n"
	diffV3   = "---\ntype: Host\ntitle: Host A\n---\n# A2\n\nFirst changed.\n\n## B\n\nSecond.\n\n# D\n\nFourth.\n"
)

// diffFixture makes the writes through the tools, as an agent does, and answers the reader.
func diffFixture(t *testing.T) *endpoint {
	t.Helper()
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, diffV1))
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, diffV2))
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, diffV3))
	return f.endpoint(t, f.plain[tokenReader])
}

// diffRow is one section of an answer as a test reads it.
type diffRow struct {
	Heading, Change, From, To string
}

// rowsOf reads an answer's sections; their texts stand as memory_get's section read answers them.
func rowsOf(t *testing.T, answer map[string]any) []diffRow {
	t.Helper()
	raw, ok := answer["sections"].([]any)
	require.True(t, ok, "sections: %v", answer)
	rows := make([]diffRow, 0, len(raw))
	for _, r := range raw {
		m := r.(map[string]any)
		row := diffRow{Heading: m["heading"].(string), Change: m["change"].(string)}
		if v, ok := m["from"].(string); ok {
			row.From = strings.TrimPrefix(v, "\n")
		}
		if v, ok := m["to"].(string); ok {
			row.To = strings.TrimPrefix(v, "\n")
		}
		_, from := m["from"]
		_, to := m["to"]
		switch row.Change {
		case "added":
			assert.False(t, from, "an added section has no from")
		case "removed":
			assert.False(t, to, "a removed section has no to")
		case "changed":
			assert.True(t, from && to, "a changed section has both")
		default:
			t.Fatalf("unknown change %q", row.Change)
		}
		rows = append(rows, row)
	}
	return rows
}

// The difference of the latest and the one before it: a changed, a removed and an added section, each with
// the text of its side; the versions are answered. The same pair named by number answers the same.
func TestMemoryDiffAnswersAddedRemovedChanged(t *testing.T) {
	e := diffFixture(t)
	want := []diffRow{
		{"A", "changed", "First.\n\n", "First changed.\n\n"},
		{"C", "removed", "Third.\n", ""},
		{"D", "added", "", "Fourth.\n"},
	}
	for _, args := range []string{
		fmt.Sprintf(`{"bundle":"ops","path":%q,"to":2}`, diffPath),
		fmt.Sprintf(`{"bundle":"ops","path":%q,"from":1,"to":2}`, diffPath),
	} {
		got := e.must(toolMemoryDiff, args)
		assert.Equal(t, float64(1), got["from_version"], args)
		assert.Equal(t, float64(2), got["to_version"], args)
		assert.Equal(t, "ops", got["bundle"])
		assert.Equal(t, diffPath, got["path"])
		assert.Equal(t, want, rowsOf(t, got), args)
		_, more := got["has_more"]
		assert.False(t, more, "the whole difference fits one page")
	}
	// The latest and the one before it: the third version renamed A.
	got := e.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q}`, diffPath))
	assert.Equal(t, float64(2), got["from_version"])
	assert.Equal(t, float64(3), got["to_version"])
	assert.Equal(t, []diffRow{
		{"A", "removed", "First changed.\n\n", ""},
		{"A > B", "removed", "Second.\n\n", ""},
		{"A2", "added", "", "First changed.\n\n"},
		{"A2 > B", "added", "", "Second.\n\n"},
	}, rowsOf(t, got))

	// A first version differs from nothing: every section is added.
	got = e.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"to":1}`, diffPath))
	assert.Equal(t, float64(0), got["from_version"], "nothing stands before a first version")
	assert.Len(t, rowsOf(t, got), 3)
	for _, row := range rowsOf(t, got) {
		assert.Equal(t, "added", row.Change, row.Heading)
	}
}

// A renamed heading reads as removed and added — the sections under it with it; the other sections stand.
func TestMemoryDiffReadsARenamedHeadingAsRemovedAndAdded(t *testing.T) {
	e := diffFixture(t)
	got := e.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"from":2,"to":3}`, diffPath))
	assert.Equal(t, float64(3), got["to_version"])
	assert.Equal(t, []diffRow{
		{"A", "removed", "First changed.\n\n", ""},
		{"A > B", "removed", "Second.\n\n", ""},
		{"A2", "added", "", "First changed.\n\n"},
		{"A2 > B", "added", "", "Second.\n\n"},
	}, rowsOf(t, got))
}

// Two versions whose sections stand equal answer an empty list: the frontmatter is not a section.
func TestMemoryDiffAnswersNothingForEqualSections(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, diffV1))
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath,
		"---\ntype: Host\ntitle: Host A\ntags: [x]\n---\n# A\n\nFirst.\n\n## B\n\nSecond.\n\n# C\n\nThird.\n"))
	e := f.endpoint(t, f.plain[tokenReader])
	got := e.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q}`, diffPath))
	assert.Equal(t, float64(2), got["to_version"])
	assert.Empty(t, rowsOf(t, got))
	_, more := got["has_more"]
	assert.False(t, more)
}

// The byte budget cuts a difference by its sections: a page keeps its continuation, the next page the rest,
// asked with the arguments the first was; a cursor is refused with others, and a budget that cannot hold
// the first section's row is refused, never an empty page.
func TestMemoryDiffIsCutByTheByteBudget(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	v1, v2 := strings.Builder{}, strings.Builder{}
	for i := range 12 {
		fmt.Fprintf(&v1, "## S%d\n\nBefore %d.\n\n", i, i) //nolint:errchkjson // a strings.Builder's WriteString never fails
		fmt.Fprintf(&v2, "## S%d\n\nAfter %d.\n\n", i, i)  //nolint:errchkjson // the same
	}
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, "---\ntype: Host\n---\n"+v1.String()))
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, "---\ntype: Host\n---\n"+v2.String()))

	tight := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: 400})), token: f.plain[tokenReader]}
	first := tight.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q}`, diffPath))
	assert.LessOrEqual(t, len(compact(t, first)), 400)
	assert.Equal(t, true, first["has_more"])
	cursor, ok := first["next_cursor"].(string)
	require.True(t, ok, "next_cursor is a text: %v", first)
	kept := rowsOf(t, first)
	require.NotEmpty(t, kept)
	assert.Less(t, len(kept), 12, "the page was cut")

	seen := map[string]bool{}
	for _, row := range kept {
		seen[row.Heading] = true
	}
	// The pages go on while has_more stands, each within the budget, each asked with the cursor and the
	// arguments of the first.
	cursor, pages := cursor, 1
	for more := true; more; {
		page := tight.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"cursor":%q}`, diffPath, cursor))
		assert.LessOrEqual(t, len(compact(t, page)), 400)
		assert.Equal(t, float64(1), page["from_version"], "the pages answer one pair of versions")
		assert.Equal(t, float64(2), page["to_version"])
		for _, row := range rowsOf(t, page) {
			assert.False(t, seen[row.Heading], "a section stands in one page alone: %s", row.Heading)
			seen[row.Heading] = true
		}
		more = page["has_more"] == true
		if more {
			cursor = page["next_cursor"].(string)
		}
		pages++
	}
	assert.Greater(t, pages, 2, "the difference took several pages")
	assert.Len(t, seen, 12, "the pages name every section once")

	// A cursor is continued with the arguments it was made with.
	assert.Contains(t, tight.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":"hosts/other","cursor":%q}`, cursor)), "cursor")
	assert.Contains(t, tight.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"to":2,"cursor":%q}`, diffPath, cursor)), "cursor")
	assert.Contains(t, tight.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"cursor":"not-a-cursor"}`, diffPath)), "cursor")

	// A budget that cannot hold the first section's row is an error naming the budget. The refusal is
	// within the budget too (docs/mcp.md §4): under one this small — below the least the configuration
	// permits — its own text is cut, and its head names the budget.
	tiny := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: 60})), token: f.plain[tokenReader]}
	refused := tiny.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q}`, diffPath))
	assert.Contains(t, refused, "the byte budget (", "an error naming the budget, not an empty page")
	assert.Contains(t, refused, markerAt, "the refusal's text is within the budget")
}

// A version that is not kept is not found, and the versions that are kept are named; a concept that is not
// there is not found; a from at or after to is refused.
func TestMemoryDiffRefusesAnUnknownVersionAndABadOrder(t *testing.T) {
	e := diffFixture(t)
	text := e.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"to":9}`, diffPath))
	assert.Contains(t, text, "has no version 9")
	assert.Contains(t, text, "3, 2, 1")
	e.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"from":9,"to":9}`, diffPath))
	assert.Contains(t, e.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q,"from":3,"to":1}`, diffPath)), "from stands before to")
	assert.Contains(t, e.fails(toolMemoryDiff, `{"bundle":"ops","path":"hosts/none"}`), "hosts/none")
	assert.Contains(t, e.fails(toolMemoryDiff, `{"bundle":"ops","path":" "}`), "path")
}

// A token without the read scope is refused; a token restricted to one bundle finds another's concept as
// an unknown one.
func TestMemoryDiffHoldsTheScopeAndTheRestrictionByBundle(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%q}`, diffPath, diffV1))
	w.must(toolMemoryStore, fmt.Sprintf(`{"bundle":"other","path":%q,"content":%q}`, diffPath, diffV1))
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q}`, diffPath)), `no "read" scope`)

	plain, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	e := &endpoint{t: t, url: served(t, f.srv), token: plain}
	assert.Len(t, rowsOf(t, e.must(toolMemoryDiff, fmt.Sprintf(`{"bundle":"ops","path":%q}`, diffPath))), 3)
	assert.Contains(t, e.fails(toolMemoryDiff, fmt.Sprintf(`{"bundle":"other","path":%q}`, diffPath)), "other")
}
