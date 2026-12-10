package postgres_test

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The links' suite — the neighbours, the dependencies, the relink pass — over the PostgreSQL store.
func TestSuiteLinks(t *testing.T) {
	storetest.Links(t, newEmptyStore)
}

// linkConcept stores a concept with its links through the one write. hash is the hash of its file: a write with
// another one is a new version.
func linkConcept(t *testing.T, s *postgres.Store, b *store.Bundle, path, content, hash string, links ...store.LinkInput) {
	t.Helper()
	_, err := s.UpsertConceptIn(t.Context(), &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Content: content, ContentHash: hash},
		b, "ann", store.WriteOptions{Links: links})
	require.NoError(t, err)
}

// A source rewritten between the read and the pass is not linked again: the pass answers that it wrote nothing, and
// the links of the later write stand.
func TestARelinkOfARewrittenSourceWritesNothing(t *testing.T) {
	s := newEmptyStore(t).(*postgres.Store)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	linkConcept(t, s, b, "b", "b\n", "1")
	linkConcept(t, s, b, "a", "---\ntype: Note\n---\nlinks: b\n", "1", store.LinkInput{Kind: "link", Path: "b"})
	sources, err := s.RelinkSources(ctx, "kb", "")
	require.NoError(t, err)
	require.Len(t, sources, 2)

	// The file of a is written again before its pass comes: the pass holds the version of the first write.
	linkConcept(t, s, b, "a", "---\ntype: Note\n---\nlinks: b\n\nwritten again\n", "2", store.LinkInput{Kind: "link", Path: "b"})
	edges, relinked, err := s.RelinkTo(ctx, sources[0], nil) // a pass that would drop the link
	require.NoError(t, err)
	assert.Equal(t, 0, edges)
	assert.False(t, relinked)
	n, err := s.CountLinks(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the link the later write made stands")
}

// Four relinks of one source, each at the version it read, run at once: every one answers its two edges, and the
// table's constraint leaves two.
func TestFourRelinkWritersLeaveOneEdgeEach(t *testing.T) {
	s := newEmptyStore(t).(*postgres.Store)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	linkConcept(t, s, b, "c", "c\n", "1")
	linkConcept(t, s, b, "b", "b\n", "1")
	linkConcept(t, s, b, "a", "a\n", "1")
	sources, err := s.RelinkSources(ctx, "kb", "")
	require.NoError(t, err)
	require.Len(t, sources, 3)

	links := []store.LinkInput{{Kind: "link", Path: "b"}, {Kind: "link", Path: "c"}}
	const writers = 4
	start := make(chan struct{})
	counts, errs := make(chan int, writers), make(chan error, writers)
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			<-start
			edges, relinked, err := s.RelinkTo(ctx, sources[0], links)
			if err != nil {
				errs <- err
				return
			}
			if !relinked {
				errs <- errors.New("the source was answered as rewritten")
				return
			}
			counts <- edges
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	close(counts)
	for err := range errs {
		require.NoError(t, err)
	}
	for edges := range counts {
		assert.Equal(t, 2, edges)
	}
	n, err := s.CountLinks(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	nb, err := s.ListNeighbors(ctx, sources[0].ID)
	require.NoError(t, err)
	assert.Len(t, nb, 2)
}
