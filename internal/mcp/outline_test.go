package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// outlined is a file of six headings on three levels, each with a text longer than a small budget
// cuts: a section read of it answers content_bytes, the figure an outline's entry carries.
func outlined(long string) string {
	return "---\ntype: How-to\ntitle: Runbook\n---\nIntro text.\n\n# Start\n\nStart " + long + "\n\n## Check\n\nCheck one. " + long + //nolint:dupword // each heading's text opens with its word: the fixture's shape
		"\n\n### Deep\n\nDeep " + long + "\n\n## Stop\n\nStop " + long + "\n\n# After\n\nAfter " + long + "\n\n## Last\n\nLast " + long + "\n" //nolint:dupword // the same
}

// entries is an answer's outline as the test reads it.
func entries(t *testing.T, answer map[string]any) []map[string]any {
	t.Helper()
	raw, ok := answer["outline"].([]any)
	require.True(t, ok, "memory_get with outline answers outline: %v", answer["outline"])
	out := make([]map[string]any, 0, len(raw))
	for _, row := range raw {
		m, ok := row.(map[string]any)
		require.True(t, ok, "an entry is an object: %v", row)
		out = append(out, m)
	}
	return out
}

// outlineOf is one entry: its heading, level and bytes.
func outlineOf(heading string, level, bytes int) map[string]any {
	return map[string]any{"heading": heading, "level": float64(level), "bytes": float64(bytes)}
}

// openedOf is a concept answer's count of openings.
func openedOf(m map[string]any) float64 { return m["reads"].(map[string]any)["opened"].(float64) }

// memory_get with outline answers the headings of a file in their order, each with its level and the
// size of its section's text, and no body. It composes with section, version, inspect and near, is
// bounded, and takes neither offset nor limit. An answer made without outline carries none of it.
func TestMemoryGetAnswersAnOutline(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "runbooks/outline", outlined(strings.Repeat("Check the row counts. ", 30)))
	path := `{"bundle":"ops","path":"runbooks/outline"`
	get := func(args string) map[string]any { return e.must(toolMemoryGet, path+args) }

	// The whole file: six headings on three levels, in their order, and no body — content_bytes is
	// the whole file's. A section read of each heading answers the same length: its content's, and
	// content_bytes under a budget that cuts it.
	whole := get(`,"outline":true}`)
	assert.Equal(t, "", whole["content"], "no body")
	assert.Equal(t, false, whole["truncated"])
	assert.NotContains(t, whole, "outline_total")
	assert.NotContains(t, whole, "next_offset")
	file, err := f.svc.GetConcept(t.Context(), f.token(t, tokenReader), opsBundle, "runbooks/outline")
	require.NoError(t, err)
	assert.EqualValues(t, len(file.Content), whole["content_bytes"], "content_bytes is the whole file's")
	assert.Equal(t, "Runbook", whole[keyTitle], "the other fields are the concept's")
	rows := entries(t, whole)
	require.Len(t, rows, 6)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 700})
	small := f.endpoint(t, f.plain[tokenReader])
	for i, want := range []struct {
		heading string
		level   int
	}{{"Start", 1}, {"Check", 2}, {"Deep", 3}, {"Stop", 2}, {"After", 1}, {"Last", 2}} {
		assert.Equal(t, outlineOf(want.heading, want.level, intOf(rows[i]["bytes"])), rows[i])
		section := path + `,"section":"` + want.heading + `"}`
		assert.EqualValues(t, len(e.must(toolMemoryGet, section)["content"].(string)), rows[i]["bytes"], "the size of %s is its section text's", want.heading)
		cut := small.must(toolMemoryGet, section)
		assert.Equal(t, true, cut["truncated"], "the small budget cuts the section")
		assert.Equal(t, rows[i]["bytes"], cut["content_bytes"], "the size of %s is what its section read answers as content_bytes", want.heading)
	}

	// With a section: the headings under it alone, to the next heading of its level or above;
	// section, next_section and content_bytes are the section's, as on any read of a section —
	// next_section is the heading that follows, of any level.
	under := get(`,"outline":true,"section":"Start"}`)
	assert.Equal(t, []map[string]any{rows[1], rows[2], rows[3]}, entries(t, under))
	assert.Equal(t, "Start", under["section"])
	assert.Equal(t, "Check", under["next_section"])
	assert.EqualValues(t, len(e.must(toolMemoryGet, path+`,"section":"Start"}`)["content"].(string)), under["content_bytes"], "content_bytes is the section's")
	assert.Equal(t, []map[string]any{rows[2]}, entries(t, get(`,"outline":true,"section":"Check"}`)), "a section's outline is its own, not its parent's")
	leaf := get(`,"outline":true,"section":"Deep"}`)
	assert.Contains(t, compact(t, leaf), `"outline":[]`, "the outline of a section without a sub-heading is an empty list")
	assert.Equal(t, "Stop", leaf["next_section"])
	// A heading the body lacks is refused as on any read, and its headings are named.
	assert.Contains(t, e.fails(toolMemoryGet, path+`,"outline":true,"section":"Ghost"}`), `no heading "Ghost" in runbooks/outline; its headings: Start, Start > Check`)

	// A body without a heading answers an empty outline, never an error.
	f.put(t, opsBundle, "notes/plain", "---\ntype: Note\n---\nJust text, no heading.\n")
	plain := `{"bundle":"ops","path":"notes/plain"`
	assert.Contains(t, compact(t, e.must(toolMemoryGet, plain+`,"outline":true}`)), `"outline":[]`, "no heading: an empty list")
	assert.Contains(t, e.fails(toolMemoryGet, plain+`,"outline":true,"section":"Anything"}`), "it has no headings", "a section of it is refused as on any read")

	// The version named: that version's outline, under the concept's fields as they stand.
	files := []string{
		"---\ntype: Note\n---\n# One\n\nFirst.\n\n## Steps\n\nFirst steps.\n",
		"---\ntype: Note\n---\n# One\n\nFirst.\n\n## Steps\n\nSecond steps.\n\n## Checks\n\nChecks.\n",
	}
	for _, c := range files {
		f.put(t, opsBundle, "notes/versioned", c)
	}
	versioned := `{"bundle":"ops","path":"notes/versioned"`
	old := e.must(toolMemoryGet, versioned+`,"outline":true,"version":1}`)
	assert.Equal(t, []map[string]any{outlineOf("One", 1, len("\nFirst.\n\n")), outlineOf("Steps", 2, len("\nFirst steps.\n"))}, entries(t, old))
	assert.Equal(t, float64(1), old["version"])
	assert.Equal(t, float64(2), old["latest_version"])
	assert.Equal(t, false, old["current"])
	assert.Contains(t, compact(t, e.must(toolMemoryGet, versioned+`,"outline":true,"version":1,"section":"Steps"}`)), `"outline":[]`)
	assert.Len(t, entries(t, e.must(toolMemoryGet, versioned+`,"outline":true}`)), 3)

	// An outline is a read — one opening — and inspected it counts nothing; near is answered as on
	// any read.
	before := openedOf(e.must(toolMemoryGet, plain+`,"outline":true,"inspect":true}`))
	assert.Equal(t, float64(1), before, "the one call above alone counted")
	assert.Equal(t, before, openedOf(e.must(toolMemoryGet, plain+`,"outline":true,"inspect":true,"near":true}`)), "an inspected outline counts nothing")
	assert.Equal(t, before+1, openedOf(e.must(toolMemoryGet, plain+`,"outline":true,"near":true}`)), "an opening, as any read")
	edges := e.must(toolMemoryGet, path+`,"near":true}`)
	assert.Equal(t, edges["near"], get(`,"outline":true,"near":true}`)["near"], "the near edges as on any read")
	assert.Equal(t, edges["near_pending"], get(`,"outline":true,"near":true}`)["near_pending"])

	// Neither offset nor limit: an outline is whole.
	for _, args := range []string{`,"offset":10`, `,"limit":10`} {
		assert.Equal(t, "Error: memory_get: outline takes neither offset nor limit: the headings under one section are asked with section",
			e.fails(toolMemoryGet, path+`,"outline":true`+args+`}`), args)
	}

	// An answer made without outline is to-day's: no outline in it.
	assert.NotContains(t, e.must(toolMemoryGet, path+"}"), "outline")

	// A token of the write scope alone is refused: memory_get is of read.
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryGet, path+`,"outline":true}`), `has no "read" scope`)
}

// An outline is bounded: at most 200 headings, the rest counted in outline_total; and by the byte
// budget, the headings that fit remaining, in their order, the answer saying so the same way.
func TestMemoryGetOutlineIsBounded(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	var many strings.Builder
	many.WriteString("---\ntype: Note\n---\n")
	for i := range 201 {
		fmt.Fprintf(&many, "## Part %d\n\nText %d.\n\n", i+1, i+1)
	}
	f.put(t, opsBundle, "notes/many", many.String())
	args := `{"bundle":"ops","path":"notes/many","outline":true}`

	capped := e.must(toolMemoryGet, args)
	rows := entries(t, capped)
	require.Len(t, rows, 200, "at most 200 headings")
	assert.Equal(t, "Part 1", rows[0]["heading"])
	assert.Equal(t, "Part 200", rows[199]["heading"])
	assert.Equal(t, true, capped["truncated"])
	assert.Equal(t, float64(201), capped["outline_total"])

	// The byte budget: fewer remain, the first in their order, and the answer is within the budget.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1500})
	small := f.endpoint(t, f.plain[tokenReader])
	starved := small.must(toolMemoryGet, args)
	rows = entries(t, starved)
	assert.Less(t, len(rows), 200, "the budget holds fewer")
	assert.NotEmpty(t, rows)
	assert.Equal(t, "Part 1", rows[0]["heading"])
	assert.Equal(t, fmt.Sprintf("Part %d", len(rows)), rows[len(rows)-1]["heading"], "the headings that remain are the first, in their order")
	assert.Equal(t, true, starved["truncated"])
	assert.Equal(t, float64(201), starved["outline_total"])
	assert.LessOrEqual(t, len(compact(t, starved)), 1500, "the answer is within the budget")
}
