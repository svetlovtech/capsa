package mcp

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noBaseKept is the answers of memory_changes for a call that names no base, as the build before the feed spanned
// several logs gave them: it was made by that build, with the setting off, where every base is the home's — one log.
const noBaseKept = "testdata/changes_no_base.json"

// noBaseReads are the calls the kept file holds: from the beginning, a baseline, a page after the head, a page a
// limit cuts and one from a time.
var noBaseReads = []struct{ name, args string }{
	{"page", `{"since":0}`},
	{"baseline", `{}`},
	{"after the head", `{"since":4100}`},
	{"cut by a limit", `{"since":0,"limit":2}`},
	{"from a time", `{"since_time":"2000-01-01T00:00:00Z"}`},
}

// A token whose every base lives in the home is over one log, and a call that names no base is to-day's answer:
// integers, the same JSON as the build before the feed spanned several logs gave — compared whole.
func TestMemoryChangesNamingNoBaseIsTheKeptAnswer(t *testing.T) {
	f := newFixture(t)
	w := f.endpoint(t, f.plain[tokenWriter])
	w.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/kept-a","content":"---\ntype: Host\n---\n# Kept A\n\nA.\n"}`)
	w.must(toolMemoryEdit, `{"bundle":"ops","path":"hosts/kept-a","section":"Kept A","content":"A, edited."}`)
	w.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/kept-b","content":"---\ntype: Host\n---\n# Kept B\n\nB.\n"}`)
	e := f.endpoint(t, f.plain[tokenReader])
	live := map[string]any{}
	for _, r := range noBaseReads {
		live[r.name] = changesKeptAnswer(t, e.must(toolMemoryChanges, r.args))
	}
	if os.Getenv("CAPSA_CHANGES_KEEP") != "" {
		raw, err := json.MarshalIndent(live, "", " ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(noBaseKept, append(raw, '\n'), 0o644))
		t.Logf("%s is written — commit it", noBaseKept)
	}
	raw, err := os.ReadFile(noBaseKept)
	require.NoError(t, err)
	var kept map[string]any
	require.NoError(t, json.Unmarshal(raw, &kept))
	for _, r := range noBaseReads {
		t.Run(r.name, func(t *testing.T) {
			want, err := json.Marshal(kept[r.name])
			require.NoError(t, err)
			got, err := json.Marshal(live[r.name])
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got))
		})
	}
	// next_cursor is a number over one log, never a text.
	for name, answer := range live {
		_, isNumber := answer.(map[string]any)["next_cursor"].(float64)
		assert.True(t, isNumber, "%s: next_cursor is the log's number", name)
	}
}

// memory_changes takes a cursor, and refuses one as the tool's error, naming the cursor: one that does not decode is
// not a position this server issued and is never read as one, and since beside a cursor is two openings of the feed.
func TestMemoryChangesRefusesTheCursorItCannotOpen(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for _, tc := range []struct{ name, args, words string }{
		{"one that does not decode", `{"cursor":"not-a-position"}`, "the cursor is not one this server issued"},
		{"one of another listing", `{"cursor":"` + listingCursor(t, "paths") + `"}`, "the cursor is not one this server issued"},
		{"since beside a cursor", `{"since":1,"cursor":"bm90IGEgcG9zaXRpb24"}`, "since and cursor are both given"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := e.fails(toolMemoryChanges, tc.args)
			assert.Contains(t, got, "Error: memory_changes: capsa: the feed cannot be opened so")
			assert.Contains(t, got, tc.words)
		})
	}
}

// listingCursor is a cursor of another listing, in the house style.
func listingCursor(t *testing.T, listing string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"l": listing, "p": [][]any{{"", 4}}})
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(raw)
}
