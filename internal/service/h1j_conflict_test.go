package service

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// conflictTransport answers a transaction conflict — what the server says
// when another request wrote what this one had read (H1j: two writers on the
// one audit counter) — to every request whose body carries a marker, and
// passes everything else to the harness's own server.
type conflictTransport struct {
	base    http.RoundTripper
	markers []string
	hits    atomic.Int64
}

func (c *conflictTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if len(c.markers) > 0 && req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		for _, marker := range c.markers {
			if bytes.Contains(body, []byte(marker)) {
				c.hits.Add(1)
				return &http.Response{
					StatusCode: http.StatusConflict,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":"transaction_conflict","msg":"fake","retryable":true}`)),
					Request:    req,
				}, nil
			}
		}
	}
	return c.base.RoundTrip(req)
}

// ErrConflict after the last attempt reaches the service's caller typed and
// as a retryable answer (H1j): the error is the store's — ErrConflict, with
// how many sends it was given — its text says nothing was written and that
// it can be sent again, nothing of the write is in the graph, the repository
// counted the resends and the exhaustion, and the same call made after the
// conflicts end commits.
func TestAWriteThatKeepsConflictingIsARetryableAnswer(t *testing.T) {
	base := testdb.New(t)
	tr := &conflictTransport{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	repo := store.New(client)
	svc := New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)

	// The door: every request that carries a concept's audit action conflicts.
	tr.markers = []string{`"concept.put"`}
	before := repo.Resends()
	_, created, err := svc.PutConcept(t.Context(), writer, "kb", "notes/x", "---\ntype: Note\n---\n# A note\n\nText.\n")
	require.Error(t, err)
	assert.False(t, created)
	require.ErrorIs(t, err, store.ErrConflict, "typed: the caller tells it from a version conflict")
	require.NotErrorIs(t, err, ErrVersionConflict)
	var ce *store.ConflictError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 32, ce.Attempts, "the default policy: thirty-two sends")
	assert.Contains(t, err.Error(), "nothing written — it can be sent again")
	assert.Equal(t, int64(32), tr.hits.Load())

	// Nothing of it committed: the bundle a first put makes is not there
	// either, so the read answers before it looks for the concept — and the
	// count says what happened.
	_, err = svc.GetConcept(t.Context(), writer, "kb", "notes/x")
	require.ErrorIs(t, err, ErrNoBundle, "no empty bundle is left behind by a refused write")
	_, err = svc.bundle(t.Context(), "kb")
	require.ErrorIs(t, err, ErrNoBundle)
	counted := repo.Resends()
	assert.Equal(t, int64(1), counted.Exhausted-before.Exhausted)
	assert.Equal(t, int64(31), counted.Resends-before.Resends, "one resend after each of the first thirty-one conflicts")

	// Retryable: the conflicts end, and the same call commits.
	tr.markers = nil
	_, created, err = svc.PutConcept(t.Context(), writer, "kb", "notes/x", "---\ntype: Note\n---\n# A note\n\nText.\n")
	require.NoError(t, err)
	assert.True(t, created)
	_, err = svc.GetConcept(t.Context(), writer, "kb", "notes/x")
	assert.NoError(t, err)
}
