package mcp

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// trash puts a concept in the trash by the service's door, as the HTTP door's DELETE does.
func trash(t *testing.T, f *fixture, slug, path string) {
	t.Helper()
	require.NoError(t, f.svc.TrashConcept(t.Context(), f.token(t, tokenWriter), slug, path))
}

// kindsOf counts the feed's rows of a kind at a path.
func kindsOf(feed map[string]any, kind, path string) int {
	n := 0
	for _, r := range feed["changes"].([]any) {
		row := r.(map[string]any)
		if row[keyKind] == kind && row[keyPath] == path {
			n++
		}
	}
	return n
}

// memory_restore brings a concept back from the trash by the service's door: live again, its version grown by
// one, its audit row the service's — once — and no content in the answer.
func TestMemoryRestoreBringsAConceptBackFromTheTrash(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: A\n---\nA private sentence.\n")
	trash(t, f, opsBundle, "notes/a")
	assert.Contains(t, reader.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`), "Error: memory_get: not found: ops/notes/a", "in the trash, a concept is as an unknown one")
	before := kindsOf(reader.must(toolMemoryChanges, `{"since":0}`), "concept.restore", "notes/a")
	assert.Zero(t, before)

	got := writer.must(toolMemoryRestore, `{"bundle":"ops","path":"notes/a"}`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "notes/a", keyStatus: "stable", "version": float64(2)}, got, "the concept as it stands: the new version, no content")
	for _, absent := range []string{"content", "A private sentence", "changed", "superseded_by"} {
		assert.NotContains(t, got, absent)
	}
	back := reader.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)
	assert.EqualValues(t, 2, back["version"], "memory_get reads it again")
	assert.Contains(t, back[keyContent], "A private sentence.")

	// The service's row, once: the tool adds none.
	feed := reader.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`)
	assert.Equal(t, before+1, kindsOf(feed, "concept.restore", "notes/a"), "one row of concept.restore")
	assert.Equal(t, 1, kindsOf(feed, "concept.delete", "notes/a"), "the delete's row stands")
}

// The refusals, in the house's forms: a path never stored, and one not in the trash, as an unknown one; a
// live path — the write's conflict.
func TestMemoryRestoreRefusesAsTheDoorDoes(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\ntitle: Beacon\n---\nA note.\n")

	// Never stored.
	never := writer.fails(toolMemoryRestore, `{"bundle":"ops","path":"notes/ghost"}`)
	assert.True(t, strings.HasPrefix(never, "Error: memory_restore: not found: ops/notes/ghost"), never)
	assert.Contains(t, never, "the trash holds what a delete took; memory_search or memory_list shows the paths of ops")
	assert.NotContains(t, never, "A note.")
	// An unknown bundle.
	assert.Contains(t, writer.fails(toolMemoryRestore, `{"bundle":"ghost","path":"notes/a"}`), "Error: memory_restore: capsa: bundle not found: ghost; memory_whoami lists the bundles this token may read")

	// A live path: the write's conflict, saying there is nothing to bring back.
	live := writer.fails(toolMemoryRestore, `{"bundle":"ops","path":"notes/beacon"}`)
	assert.Equal(t, "Error: memory_restore: notes/beacon is live, at version 1: nothing to bring back — memory_get reads it", live)
	got := reader(t, f).must(toolMemoryGet, `{"bundle":"ops","path":"notes/beacon"}`)
	assert.EqualValues(t, 1, got["version"], "a refused restore writes nothing")
	assert.Zero(t, kindsOf(reader(t, f).must(toolMemoryChanges, `{"since":0}`), "concept.restore", "notes/beacon"))

	// Live again by a write after the delete: the conflict names the version it stands at.
	f.put(t, opsBundle, "notes/again", "---\ntype: Note\ntitle: Again\n---\nOnce.\n")
	trash(t, f, opsBundle, "notes/again")
	f.put(t, opsBundle, "notes/again", "---\ntype: Note\ntitle: Again\n---\nTwice.\n")
	assert.Equal(t, "Error: memory_restore: notes/again is live, at version 2: nothing to bring back — memory_get reads it",
		writer.fails(toolMemoryRestore, `{"bundle":"ops","path":"notes/again"}`))

	// A token of read alone is refused with the scope it needs.
	assert.Contains(t, reader(t, f).fails(toolMemoryRestore, `{"bundle":"ops","path":"notes/ghost"}`), `this token (reader) has no "write" scope`)

	// The schema refuses an argument the service's door does not take.
	_, text := writer.call(toolMemoryRestore, `{"bundle":"ops","path":"notes/beacon","expected_version":1}`)
	assert.Contains(t, text, "validating", text)
	assert.Contains(t, text, "expected_version")
}

// reader is the fixture's read token on the fixture's server.
func reader(t *testing.T, f *fixture) *endpoint {
	t.Helper()
	return f.endpoint(t, f.plain[tokenReader])
}

// The tool is of the memory group and not of the core set: on a server of the core alone it is an unknown tool,
// as every tool of a group the configuration leaves out.
func TestMemoryRestoreIsUnknownOutsideItsGroup(t *testing.T) {
	f := newFixture(t)
	core := New(f.svc, &Options{Version: testVersion, Groups: []string{GroupCore}})
	e := &endpoint{t: t, url: served(t, core), token: f.plain[tokenAdmin]}
	assert.NotContains(t, mustNames(t, e), toolMemoryRestore)
	status, unknown := e.rpc("tools/call", `{"name":"`+toolMemoryRestore+`","arguments":{"bundle":"ops","path":"notes/a"}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")
}
