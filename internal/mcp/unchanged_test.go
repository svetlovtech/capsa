package mcp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// unchangedServer is a server whose ledger is on, over the fixture's service, with a clock the test moves.
func (f *fixture) unchangedServer(t *testing.T, window time.Duration) (*Server, *time.Time) {
	t.Helper()
	srv := New(f.svc, &Options{Version: testVersion, Wake: f.wake, UnchangedWindow: window})
	clock := time.Date(2026, time.December, 31, 12, 0, 0, 0, time.UTC)
	srv.now = func() time.Time { return clock }
	return srv, &clock
}

// opened is the count of a read's openings as the answer carries it.
func opened(t *testing.T, answer map[string]any) float64 {
	t.Helper()
	reads, ok := answer["reads"].(map[string]any)
	if !ok {
		return 0
	}
	v, ok := reads["opened"].(float64)
	if !ok {
		return 0
	}
	return v
}

// The same token reading the same version of a whole file again inside the window gets the marker, not the
// file: the read is not counted again, force answers the file, a changed version and another token and the
// window's end answer the file, an inspected or a partial read neither leaves a mark nor gets the marker.
func TestMemoryGetUnchanged(t *testing.T) {
	f := newFixture(t)
	f.put(t, "ops", "notes/a", conceptFile)
	f.put(t, "ops", "notes/b", conceptFile)
	srv, clock := f.unchangedServer(t, 30*time.Minute)
	w := f.served(t, srv, f.plain[tokenWriter])
	read := `{"bundle":"ops","path":"notes/a"}`

	first := w.must(toolMemoryGet, read)
	content, ok := first["content"].(string)
	require.True(t, ok, "the first read answers the file")
	assert.EqualValues(t, 1, opened(t, first))
	assert.NotContains(t, first, "unchanged")

	again := w.must(toolMemoryGet, read)
	assert.Equal(t, true, again["unchanged"])
	assert.Equal(t, "notes/a", again[keyPath])
	assert.EqualValues(t, 1, again[keyVersion])
	assert.Equal(t, "2026-12-31T12:00:00Z", again["read_at"])
	assert.EqualValues(t, len(content), again["content_bytes"])
	assert.Len(t, again, 6, "the marker stands alone: bundle, path, version, unchanged, read_at, content_bytes")

	forced := w.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","force":true}`)
	assert.NotContains(t, forced, "unchanged")
	assert.Equal(t, content, forced["content"])
	assert.EqualValues(t, 2, opened(t, forced), "the re-read counted nothing; the forced read counts once")

	// A window past, the file again — and the read is counted.
	*clock = clock.Add(31 * time.Minute)
	late := w.must(toolMemoryGet, read)
	assert.NotContains(t, late, "unchanged")
	assert.EqualValues(t, 3, opened(t, late))

	// A changed version answers the file; its own re-read gets the marker at the new version.
	f.put(t, "ops", "notes/a", conceptFile+"\nA line more.\n")
	changed := w.must(toolMemoryGet, read)
	assert.NotContains(t, changed, "unchanged")
	assert.EqualValues(t, 2, changed[keyVersion])
	assert.Equal(t, true, w.must(toolMemoryGet, read)["unchanged"])
	assert.EqualValues(t, 2, w.must(toolMemoryGet, read)[keyVersion])

	// Another token reads the file, whatever the first one read.
	r := f.served(t, srv, f.plain[tokenReader])
	other := r.must(toolMemoryGet, read)
	assert.NotContains(t, other, "unchanged")
	assert.Equal(t, true, r.must(toolMemoryGet, read)["unchanged"], "and its own re-read gets the marker")

	// An inspected read never leaves a mark: the read after it answers the file. And it never gets the marker.
	inspect := `{"bundle":"ops","path":"notes/b","inspect":true}`
	assert.NotContains(t, w.must(toolMemoryGet, inspect), "unchanged")
	assert.NotContains(t, w.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`), "unchanged")
	assert.NotContains(t, w.must(toolMemoryGet, inspect), "unchanged", "a look is answered as it stands")

	// A partial read is outside the rule: neither marked nor answered by the marker.
	for _, args := range []string{
		`{"bundle":"ops","path":"notes/b","section":"contabo-main"}`,
		`{"bundle":"ops","path":"notes/b","frontmatter":false}`,
		`{"bundle":"ops","path":"notes/b","keys":["title"]}`,
		`{"bundle":"ops","path":"notes/b","outline":true}`,
	} {
		assert.NotContains(t, w.must(toolMemoryGet, args), "unchanged", args)
	}
	// force stands with path alone: beside another argument the call is refused.
	for _, args := range []string{
		`{"bundle":"ops","path":"notes/b","force":true,"outline":true}`,
		`{"bundle":"ops","path":"notes/b","force":true,"section":"contabo-main"}`,
		`{"bundle":"ops","path":"notes/b","force":true,"inspect":true}`,
		`{"bundle":"ops","paths":["notes/b"],"force":true}`,
	} {
		assert.Contains(t, w.fails(toolMemoryGet, args), "force stands with path alone", args)
	}

	// The window off: every read answers the file.
	off := f.endpoint(t, f.plain[tokenWriter])
	assert.NotContains(t, off.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`), "unchanged")
	assert.NotContains(t, off.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`), "unchanged")
}

// The ledger is bounded: past its bound the oldest read is forgotten, and a key marked again survives the
// eviction of its older place.
func TestUnchangedLedgerIsBounded(t *testing.T) {
	l := newUnchangedLedger(time.Hour)
	require.NotNil(t, l)
	now := time.Date(2026, time.December, 31, 12, 0, 0, 0, time.UTC)
	tok := &store.Token{ID: "t"}
	for i := range unchangedMax + 1 {
		l.mark(readKey(tok, "ops", "notes/old", 1), now)
		l.mark(readKey(tok, "ops", "notes/"+string(rune('a'+i%26))+string(rune('0'+i)), 1), now.Add(time.Duration(i)*time.Second))
	}
	_, ok := l.seen(readKey(tok, "ops", "notes/old", 1), now)
	assert.True(t, ok, "a key marked again outlives the eviction of its older place")
	_, ok = l.seen(readKey(tok, "ops", "notes/a0", 1), now)
	assert.False(t, ok, "the oldest place is forgotten past the bound")
	assert.Nil(t, newUnchangedLedger(0), "a window of zero is no ledger")
	l.mark(readKey(tok, "ops", "x", 1), now)
	_, ok = l.seen(readKey(tok, "ops", "x", 1), now.Add(2*time.Hour))
	assert.False(t, ok, "a row past the window is forgotten as it is met")
}
