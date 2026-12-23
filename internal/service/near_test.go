package service

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// The concept a create stored, as the near tests write it: worded like the
// three concepts of seedContext, with a description after the title.
const (
	nearPath  = "notes/deploying"
	nearTitle = contextTitle
	nearBody  = "The deploy goes through ansible, service by service."
)

// nearFile is the new concept's file.
var nearFile = "---\ntype: Note\ntitle: " + nearTitle + "\ndescription: How the payment service is deployed\n---\n" + nearBody

// storeNear writes the new concept into the context's bundle and reads its
// near.
func storeNear(t *testing.T, svc *Service, reader *store.Token) *Near {
	t.Helper()
	writer := token(t, svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, contextSlug, nearPath, nearFile)
	require.NoError(t, err)
	n, err := svc.NearOf(t.Context(), reader, contextSlug, nearPath)
	require.NoError(t, err)
	return n
}

// NearOf answers the concepts nearest to a concept a write created — one search by its title
// and description, without the reranker, unlogged — the three written like it first, never the
// new concept itself, never a Task. The search is the vector search's, by name: the answer's mode
// is vector under a service whose default is hybrid, and every hit carries the cosine its leg measured.
func TestNearOfAnswersTheNearestConcepts(t *testing.T) {
	rr := &fakeReranker{order: []int{0}}
	fake := embedtest.NewFake(store.VectorDim)
	svc, repo := newService(t, fake)
	svc.search.reranker = rr
	seedContext(t, svc)
	reader := token(t, svc, store.ScopeRead)
	before, err := svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)

	got := storeNear(t, svc, reader)
	assert.Equal(t, ModeVector, got.Mode, "the vector search by name, whatever the service's default")
	assert.Empty(t, got.Fallback)
	assert.LessOrEqual(t, len(got.Related), nearHits, "the nearest three, and no more")
	nearestFirst(t, got.Related)
	assert.NotContains(t, paths(got.Related), nearPath, "never the new concept itself")
	for _, h := range got.Related {
		require.NotNil(t, h.Cosine, "%s: a hit of the vector leg carries its cosine", h.Path)
		assert.LessOrEqual(t, *h.Cosine, float32(1), "a cosine, never above 1")
	}
	plain, err := svc.Search(t.Context(), reader, &Query{Text: nearTitle, Bundle: contextSlug, Unlogged: true})
	require.NoError(t, err)
	assert.Equal(t, ModeHybrid, plain.Mode, "the service's default stands for every other caller")

	after, err := svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	assert.Len(t, after, len(before), "the near search writes no row of the query log")
	assert.Zero(t, rr.seen, "the reranker saw nothing of the near search")

	// A provider that fails: the vector mode answers by the word search, the reason names the
	// provider, and no hit carries a cosine.
	fake.Err = errors.New("provider down")
	weak := New(repo, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	got, err = weak.NearOf(t.Context(), token(t, weak, store.ScopeRead), contextSlug, nearPath)
	require.NoError(t, err)
	assert.Equal(t, modeFTS, got.Mode)
	assert.Contains(t, got.Fallback, "embedding provider failed")
	assert.NotEmpty(t, got.Related)
	for _, h := range got.Related {
		assert.Nil(t, h.Cosine, "%s: the words placed it", h.Path)
	}
}

// Without an embeddings provider the word search answers, and the reason says so; a concept with
// neither a title nor a description answers none, with the reason; a token restricted to another bundle
// meets the bundle as unknown; an unknown path is not found; a failed search is an error, never empty.
func TestNearOfWithoutProviderTitleOrBundle(t *testing.T) {
	f := newServiceFixtureIn(t, contextSlug, Config{})
	seedContext(t, f.svc)
	reader := token(t, f.svc, store.ScopeRead)

	got := storeNear(t, f.svc, reader)
	assert.Equal(t, modeFTS, got.Mode)
	assert.Equal(t, "no embedding provider configured", got.Fallback)
	assert.ElementsMatch(t, storedPaths(contextNotes), paths(got.Related), "found by the words whole: the three written like it, in their rank order")
	for _, h := range got.Related {
		assert.Nil(t, h.Cosine, "%s: the words answered, no cosine stands", h.Path)
	}

	// A file with a title and no description is stored as the write takes it; the title is blanked by
	// a statement of the fixture's — the kind the store has no way of its own to make — as near must answer a concept written with neither.
	_, err := f.db.ExecContext(t.Context(),
		`UPDATE concepts SET data = data || '{"title":"","description":""}' WHERE key = $1`, contextSlug+"/"+nearPath)
	require.NoError(t, err)
	got, err = f.svc.NearOf(t.Context(), reader, contextSlug, nearPath)
	require.NoError(t, err)
	assert.Empty(t, got.Mode)
	assert.Equal(t, noTextReason, got.Fallback)
	assert.Empty(t, got.Related)

	// A token restricted to another bundle.
	_, _, err = f.svc.PutConcept(t.Context(), token(t, f.svc, store.ScopeWrite), "another", "notes/one", "---\ntype: Note\ntitle: Elsewhere\n---\nAnother bundle.")
	require.NoError(t, err)
	_, stranger, err := f.svc.tokens.CreateToken(t.Context(), "agent", "another-bundle", []string{store.ScopeRead}, []string{"another"})
	require.NoError(t, err)
	_, err = f.svc.NearOf(t.Context(), stranger, contextSlug, nearPath)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers as an unknown one")

	_, err = f.svc.NearOf(t.Context(), reader, contextSlug, "notes/nobody")
	require.ErrorIs(t, err, store.ErrNotFound)

	// A store that fails: the near is an error, never an empty answer. The last read of the test.
	require.NoError(t, f.db.Close())
	_, err = f.svc.NearOf(t.Context(), reader, contextSlug, "notes/deploy")
	require.Error(t, err, "a search that fails is an error, not an empty near")
	assert.ErrorContains(t, err, "get bundle kb", "the read that failed is named by the chain")
}
