package service

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// An import is a sequence of requests with ONE awaited write — its audit row (store/doc.go, "A
// sequence of requests"): every awaited write costs one flush interval of the write-ahead log, about
// 100 ms at the server's default. Counted through the product on 2026-12-05, an import of a new bundle
// awaited two — the relink pass's last request and the row — and one into a stored bundle three. These
// tests count what leaves: one awaited write a run, the row, and nothing else.

// modeTransport notes every write that leaves: the write sender sets X-Helix-Await-Durable on
// each (true, or false for Unawaited); a read carries none and is not noted. The note says the mode
// and which of the import actions the body names — identifiers, never a text.
type modeTransport struct {
	base http.RoundTripper

	mu    sync.Mutex
	notes []modeNote
}

type modeNote struct {
	awaited bool
	actions []string
}

var importActions = []string{auditBundleImport}

func (m *modeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	mode := req.Header.Get("X-Helix-Await-Durable")
	if mode == "" {
		return m.base.RoundTrip(req) // a read, or an index check: never a write of the service
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	note := modeNote{awaited: mode == "true"}
	for _, action := range importActions {
		if bytes.Contains(body, []byte(`"`+action+`"`)) {
			note.actions = append(note.actions, action)
		}
	}
	m.mu.Lock()
	m.notes = append(m.notes, note)
	m.mu.Unlock()
	return m.base.RoundTrip(req)
}

// take answers the notes so far and forgets them.
func (m *modeTransport) take() []modeNote {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.notes
	m.notes = nil
	return out
}

// split divides the notes into the awaited writes and the unawaited ones.
func split(notes []modeNote) (awaited, unawaited []modeNote) {
	for _, n := range notes {
		if n.awaited {
			awaited = append(awaited, n)
		} else {
			unawaited = append(unawaited, n)
		}
	}
	return awaited, unawaited
}

func newModeService(t *testing.T) (*Service, *modeTransport) {
	t.Helper()
	base := testdb.New(t)
	tr := &modeTransport{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	svc := New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	return svc, tr
}

// oneAwaited asserts what a run that changed something leaves behind: one
// awaited write, the row of action, and unawaited writes beside it.
func oneAwaited(t *testing.T, tr *modeTransport, action string, unawaited int) {
	t.Helper()
	awaited, others := split(tr.take())
	require.Len(t, awaited, 1, "one awaited write a run: the rest are %d unawaited", len(others))
	assert.Equal(t, []string{action}, awaited[0].actions, "the awaited write is the import's row")
	assert.Len(t, others, unawaited, "every other write of the sequence goes unawaited")
}

func TestImportOfANewBundleAwaitsOneWrite(t *testing.T) {
	svc, tr := newModeService(t)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n# A\n\nThe first concept links to [b](b.md).\n",
		fileNameB: "---\ntype: Note\ntitle: B\n---\n# B\n\nNo links.\n",
		"c.md":    "---\ntype: Note\ntitle: C\n---\n# C\n\nNo links either.\n",
	})

	// A new bundle: a concept a request, the bundle created by the first;
	// then the relink pass, three requests; then the row.
	_, err := svc.ImportBundle(t.Context(), "import", root, "new", false, false)
	require.NoError(t, err)
	oneAwaited(t, tr, auditBundleImport, 3+3)

	// The same directory again: nothing changes in the graph, and no row is written. The bundle's
	// record is not sent, three writes change nothing, and the pass ends awaited, for no row follows it.
	_, err = svc.ImportBundle(t.Context(), "import", root, "new", false, false)
	require.NoError(t, err)
	awaited, others := split(tr.take())
	require.Len(t, awaited, 1, "one awaited write a run: the rest are %d unawaited", len(others))
	assert.Empty(t, awaited[0].actions, "the pass's last request, not a row")
	assert.Len(t, others, 3+2, "every other write of the sequence goes unawaited")

	// One file changes: the same shape as the first, beside the record, which says the same.
	require.NoError(t, writeFile(root, fileNameA, "---\ntype: Note\ntitle: A\n---\n# A\n\nChanged, and still linking [b](b.md).\n"))
	_, err = svc.ImportBundle(t.Context(), "import", root, "new", false, false)
	require.NoError(t, err)
	oneAwaited(t, tr, auditBundleImport, 3+3)
}
