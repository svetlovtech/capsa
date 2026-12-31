package mcp

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memory_get answers the body alone under a thin envelope when frontmatter is false: the file's frontmatter
// block is left out of the content, and the answer carries path, title, status and version beside it — the
// window's keys only when they say something. The default is as it was: every key, the file as it stands.
// keys names what stays; path, status and version always stay. Each form on one document and on the entries
// of a batch.
func TestMemoryGetAnswersTheBodyUnderAThinEnvelope(t *testing.T) {
	_, e := threeNotes(t)
	whole := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)
	assert.True(t, whole["truncated"] == false, "the default keeps truncated, a key of every answer")
	file, ok := whole["content"].(string)
	require.True(t, ok)
	assert.Equal(t, "---", file[:3], "the default answers the file, its frontmatter block first")

	// The thin form: the body alone, four keys beside it.
	thin := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false}`)
	assert.Equal(t, []string{"content", "path", "status", "title", "version"}, keysOf(thin), "the thin form's keys, and no other")
	body, ok := thin["content"].(string)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(body, "# A\n\n"), "the body begins at its first heading")
	assert.Equal(t, file[len(file)-len(body):], body, "the body is the file's, from the end of its block")
	assert.NotContains(t, body, "type: Note", "the frontmatter is gone from the content")
	assert.Equal(t, "A", thin["title"], "the title is answered from the frontmatter the content left out")
	assert.Equal(t, whole["status"], thin["status"])
	assert.Equal(t, whole["version"], thin["version"])
	assert.Equal(t, "notes/a", thin["path"])

	// A section's text has no block: the flag changes nothing there, and the envelope is the thin one.
	section := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false,"section":"A"}`)
	assert.Equal(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"section":"A"}`)["content"], section["content"])
	assert.Equal(t, []string{"content", "path", "section", "status", "title", "version"}, keysOf(section))

	// The window is the body's: its offset starts after the block, and a cut answers the window's keys with
	// the body's size.
	cut := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false,"limit":10}`)
	assert.Equal(t, []string{"content", "content_bytes", "next_offset", "path", "status", "title", "truncated", "version"}, keysOf(cut))
	assert.Equal(t, true, cut["truncated"])
	assert.Equal(t, float64(len(body)), cut["content_bytes"], "content_bytes is the body's, not the file's")
	tail := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false,"offset":`+
		strconv.Itoa(len(body)-1)+`}`)
	assert.Equal(t, body[len(body)-1:], tail["content"])
	// As on any read, an offset at the end answers an empty window and one past it is refused — of the body.
	end := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false,"offset":`+strconv.Itoa(len(body))+`}`)
	assert.Equal(t, "", end["content"])
	e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false,"offset":`+strconv.Itoa(len(body)+1)+`}`)

	// keys names what stays, on the file as it stands: path, status and version always, the content, and the
	// named keys alone.
	named := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"keys":["type","description"]}`)
	assert.Equal(t, []string{"content", "description", "path", "status", "truncated", "type", "version"}, keysOf(named))
	assert.Equal(t, "Note", named["type"])
	assert.Equal(t, whole["description"], named["description"])
	assert.Equal(t, whole["content"], named["content"], "without frontmatter false the content is the file's")
	assert.Equal(t, false, named["truncated"] == nil, "outside the thin form truncated is a key, false as it stands")
	// keys beside frontmatter false: the body, under the named keys — no title unless it is named.
	both := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true,"frontmatter":false,"keys":["trust_tier"]}`)
	assert.Equal(t, []string{"content", "path", "status", "truncated", "trust_tier", "version"}, keysOf(both), "outside the thin form truncated stays, as on every read")
	assert.Equal(t, body, both["content"])
	// The reads a key names are the call's: an inspected call answers them as they stand.
	withReads := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","keys":["reads"]}`)
	assert.Equal(t, []string{"content", "path", "reads", "status", "truncated", "version"}, keysOf(withReads))
	assert.Equal(t, float64(1), withReads["reads"].(map[string]any)["opened"], "the call is one opening, as every read is")

	// The batch: each entry the thin document, the list's keys as they were.
	rows := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b"],"inspect":true,"frontmatter":false}`))
	require.Len(t, rows, 2)
	for i, title := range []string{"A", "B"} {
		assert.Equal(t, []string{"content", "path", "status", "title", "version"}, keysOf(rows[i]), "the entry %d", i)
		assert.Equal(t, title, rows[i]["title"])
		text, ok := rows[i]["content"].(string)
		require.True(t, ok)
		assert.True(t, strings.HasPrefix(text, "# "+title+"\n\n"), "the entry's content is the body")
		assert.NotContains(t, text, "type: Note")
	}
	named2 := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a"],"inspect":true,"keys":["bundle","type"]}`))
	require.Len(t, named2, 1)
	assert.Equal(t, []string{"bundle", "content", "path", "status", "truncated", "type", "version"}, keysOf(named2[0]))

	// What the schema could not: an empty keys. A name that is no key of a read's answer the schema refuses.
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a","keys":[]}`), "minItems")
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a","keys":["heading"]}`), "enum")
}

// The envelope of a batch is thin by default: an entry carries no type, trust_tier, tags or reads — they come
// when keys names them — and path, status and version stay always; the single call's default is as it was. An
// entry that answers no reads counts its opening all the same. The same of a sections list.
func TestMemoryGetBatchAnswersAThinEnvelope(t *testing.T) {
	f, e := threeNotes(t)
	one := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)
	thin := []string{"bundle", "content", "description", "path", "stale", "status", "title", "truncated", "version"}
	for _, key := range batchKeys {
		if key != "tags" { // the fixture's documents carry none: one call leaves the key out too
			assert.Contains(t, one, key, "one call's default keeps %s", key)
		}
	}
	rows := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b"],"inspect":true}`))
	require.Len(t, rows, 2)
	for i := range rows {
		assert.Equal(t, thin, keysOf(rows[i]), "the entry %d", i)
	}
	// Without keys the reads are not answered, and the opening is counted all the same.
	before := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)["reads"].(map[string]any)["opened"].(float64)
	listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a","notes/b"]}`))
	after := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)["reads"].(map[string]any)["opened"].(float64)
	assert.Equal(t, before+1, after, "an entry that answers no reads counts its opening once")
	// keys names them: they come back, beside the content, the read's keys and the three that always stay.
	named := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","paths":["notes/a"],"keys":["bundle","type","trust_tier","tags","reads"],"inspect":true}`))
	require.Len(t, named, 1)
	assert.Equal(t, []string{"bundle", "content", "path", "reads", "status", "truncated", "trust_tier", "type", "version"}, keysOf(named[0]), "no description or stale: keys names what stays")
	assert.Equal(t, one["type"], named[0]["type"], "the named key is the call's")
	assert.Equal(t, one["trust_tier"], named[0]["trust_tier"])
	assert.Contains(t, named[0], "reads")
	// A sections list answers the same envelope.
	f.put(t, opsBundle, "notes/runbook", outlined(strings.Repeat("Row. ", 3)))
	sections := listed(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/runbook","sections":["Start","Deep"],"inspect":true}`))
	require.Len(t, sections, 2)
	for i := range sections {
		assert.Equal(t, []string{"bundle", "content", "description", "next_section", "path", "section", "stale", "status", "title", "truncated", "version"}, keysOf(sections[i]), "the entry %d", i)
	}
}

// Every score an answer writes stands at two decimals: a search's hits in every mode, and the near edges
// memory_get and memory_store answer. The order is the array's; the digits of a float chose nothing.
func TestScoresAreWrittenAtTwoDecimals(t *testing.T) {
	_, e := threeNotes(t)
	twoDecimals := func(t *testing.T, score any) {
		t.Helper()
		n, ok := score.(float64)
		require.True(t, ok, "a score is a number: %v", score)
		// n*100 is not an exact integer for every two-decimal value in a float64 (0.29*100 is 28.999999999999996):
		// the check is against the nearest integer, within a tolerance.
		assert.InDelta(t, math.Round(n*100), n*100, 1e-9, "two decimals: %v", score)
	}
	for _, mode := range []string{"word", "vector", "hybrid"} {
		got := e.must(toolMemorySearch, `{"query":"alpha","bundle":"ops","mode":"`+mode+`"}`)
		hits, ok := got["hits"].([]any)
		require.True(t, ok, "%s: %v", mode, got["hits"])
		require.NotEmpty(t, hits, "%s answers", mode)
		for _, hit := range hits {
			twoDecimals(t, hit.(map[string]any)["score"])
		}
	}
	// The near edges: the fake's vectors of the words, the pass made.
	f, e := threeNotes(t)
	_, err := f.svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = f.svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)
	got := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","near":true}`)
	edges, ok := got["near"].([]any)
	require.True(t, ok, "the edges are made: %v", got)
	require.NotEmpty(t, edges)
	for _, edge := range edges {
		twoDecimals(t, edge.(map[string]any)["score"])
	}
}
