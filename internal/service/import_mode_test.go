package service

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// An import is a sequence of requests with ONE awaited write — its audit row (the store's
// contract, "a sequence of requests"): every awaited write costs one flush interval of the
// write-ahead log, about 100 ms at the server's default. On PostgreSQL a statement is durable
// when its call answers, and the awaited/unawaited wire of the engine is a word the caller
// keeps, not a question the store asks — so the pin here is what stands for it: the write calls
// of a run, in order, the row's Audit last and alone in a run that changed something, absent in
// one that changed nothing.

// modeRecorder is a store that records the write calls an import makes, in order. Reads and
// every method the recorder does not name go through to the store it wraps.
type modeRecorder struct {
	store.Store

	mu    sync.Mutex
	calls []string
}

func (m *modeRecorder) record(name string) {
	m.mu.Lock()
	m.calls = append(m.calls, name)
	m.mu.Unlock()
}

func (m *modeRecorder) UpsertConceptInSeq(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions, opts ...store.SendOption) (store.UpsertConceptResult, error) { //nolint:gocritic // the store's signature
	m.record("UpsertConceptInSeq")
	return m.Store.UpsertConceptInSeq(ctx, c, b, actor, o, opts...)
}

func (m *modeRecorder) UpsertBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, opts ...store.SendOption) (*store.Bundle, error) {
	m.record("UpsertBundle")
	return m.Store.UpsertBundle(ctx, slug, title, description, version, settings, opts...)
}

func (m *modeRecorder) RelinkBundle(ctx context.Context, slug, path string, linksOf func(store.RelinkSource) ([]store.LinkInput, error), opts ...store.SendOption) (int, error) {
	m.record("RelinkBundle")
	return m.Store.RelinkBundle(ctx, slug, path, linksOf, opts...)
}

func (m *modeRecorder) Audit(ctx context.Context, tokenID, actor, action, bundleID, path string, detail json.RawMessage) error {
	m.record("Audit")
	return m.Store.Audit(ctx, tokenID, actor, action, bundleID, path, detail)
}

// take answers the calls so far and forgets them.
func (m *modeRecorder) take() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.calls
	m.calls = nil
	return out
}

// count is how many calls of a name the run made.
func count(calls []string, name string) int {
	n := 0
	for _, c := range calls {
		if c == name {
			n++
		}
	}
	return n
}

func TestImportOfANewBundleAwaitsOneWrite(t *testing.T) {
	svc, repo, _ := faultService(t)
	rec := &modeRecorder{Store: repo}
	svc = New(rec, nil, svc.logger, svc.cfg)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nThe first concept links to [b](b.md).\n",
		fileNameB: "---\ntype: Note\ntitle: B\n---\n# B\n\nNo links.\n",
		"c.md":    "---\ntype: Note\ntitle: C\n---\n# C\n\nNo links either.\n",
	})

	// A new bundle: a concept a write, the bundle made by the first of them; then the relink
	// pass; then the row, last and alone.
	st, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	require.Equal(t, 3, st.Created)
	calls := rec.take()
	assert.Equal(t, 3, count(calls, "UpsertConceptInSeq"), "a concept a write: %v", calls)
	assert.Equal(t, 1, count(calls, "RelinkBundle"), "the pass follows the files: %v", calls)
	require.Len(t, calls, 5, "nothing else is written: %v", calls)
	assert.Equal(t, "Audit", calls[len(calls)-1], "the row is the run's last write")
	assert.Equal(t, 1, count(calls, "Audit"), "the row is the one awaited write")
	assertImportRows(t, svc, rec, 1)

	// The same directory again: a file that says what it stores is taken as it always was, and the
	// write of the same content stores nothing — a no-op a file — and no row is written.
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	require.Zero(t, st.changed(), "the same content stores nothing")
	require.Equal(t, 3, st.Unchanged)
	calls = rec.take()
	assert.Equal(t, 3, count(calls, "UpsertConceptInSeq"), "a file a write: %v", calls)
	assert.Equal(t, 1, count(calls, "RelinkBundle"), "%v", calls)
	require.Len(t, calls, 4, "the pass ends the run, and no row follows it: %v", calls)
	assert.Equal(t, 0, count(calls, "Audit"), "a run that changed nothing writes no row")
	assertImportRows(t, svc, rec, 1)

	// One file changes: its write stores it, the other two are no-ops again, the pass follows, and
	// the row is the run's last write, the one it waited for.
	require.NoError(t, writeFile(root, fileNameA, "---\ntype: Note\ntitle: A\n---\n# A\n\nChanged, and still linking [b](b.md).\n"))
	st, err = svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	require.Equal(t, 1, st.Updated)
	require.Equal(t, 2, st.Unchanged)
	calls = rec.take()
	assert.Equal(t, 3, count(calls, "UpsertConceptInSeq"), "%v", calls)
	assert.Equal(t, 1, count(calls, "RelinkBundle"), "%v", calls)
	assert.Equal(t, 1, count(calls, "Audit"), "%v", calls)
	assert.Equal(t, "Audit", calls[len(calls)-1], "the row is the run's last write")
	assertImportRows(t, svc, rec, 2)
}
