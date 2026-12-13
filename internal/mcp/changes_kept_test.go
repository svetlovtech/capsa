package mcp

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// changesKept is the answers of memory_changes for a base of the home as the build before a base's own log was
// read gave them: it was made by that build, with the setting off, where every base is the home's.
const changesKept = "testdata/changes_home.json"

// changesReads are the calls the kept file holds: a page from the beginning, a baseline, a page after the head and
// a page of one concept — every one naming the base.
var changesReads = []struct{ name, args string }{
	{"page", `{"bundle":"ops","since":0}`},
	{"baseline", `{"bundle":"ops"}`},
	{"after the head", `{"bundle":"ops","since":4100}`},
	{"one concept", `{"bundle":"ops","path":"hosts/kept-b","since":0}`},
}

// changesKeptAnswer is one answer with what cannot be kept written as its place: a row's time is the database's
// clock, and a token's id is made when the token is. Everything else — the order, the kinds, the paths, the
// versions, the cursors, has_more and next_cursor — is the answer's own.
func changesKeptAnswer(t *testing.T, page map[string]any) map[string]any {
	t.Helper()
	rows, ok := page["changes"].([]any)
	require.True(t, ok, "changes is a list")
	for _, r := range rows {
		row := r.(map[string]any)
		require.Contains(t, row, "at")
		require.Contains(t, row, "token_id")
		row["at"], row["token_id"] = "<at>", "<token>"
	}
	return page
}

// A feed that names a base of the home is to-day's answer: the JSON of memory_changes, compared whole with the
// kept one, for every way the tool is asked with a bundle.
func TestMemoryChangesOfABaseOfTheHomeIsTheKeptAnswer(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/kept-a","content":"---\ntype: Host\n---\n# Kept A\n\nA.\n"}`)
	w.must(toolMemoryEdit, `{"bundle":"ops","path":"hosts/kept-a","section":"Kept A","content":"A, edited."}`)
	w.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/kept-b","content":"---\ntype: Host\n---\n# Kept B\n\nB.\n"}`)
	e := f.endpoint(t, f.plain[tokenReader])
	live := map[string]any{}
	for _, r := range changesReads {
		live[r.name] = changesKeptAnswer(t, e.must(toolMemoryChanges, r.args))
	}
	if os.Getenv("CAPSA_CHANGES_KEEP") != "" {
		raw, err := json.MarshalIndent(live, "", " ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(changesKept, append(raw, '\n'), 0o644))
		t.Logf("%s is written — commit it", changesKept)
	}
	raw, err := os.ReadFile(changesKept)
	require.NoError(t, err)
	var kept map[string]any
	require.NoError(t, json.Unmarshal(raw, &kept))
	for _, r := range changesReads {
		t.Run(r.name, func(t *testing.T) {
			want, err := json.Marshal(kept[r.name])
			require.NoError(t, err)
			got, err := json.Marshal(live[r.name])
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got))
		})
	}
}
