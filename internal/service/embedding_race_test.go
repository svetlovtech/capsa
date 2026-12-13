package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// lateProvider embeds through another provider and holds its first call until released: the
// provider that answers after a later write landed. Its calls are counted; a call whose number is
// in fail gets an error instead.
type lateProvider struct {
	embed.Provider
	calls   atomic.Int32
	fail    map[int32]bool
	entered chan struct{}
	release chan struct{}
}

func (p *lateProvider) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	switch n := p.calls.Add(1); {
	case p.fail[n]:
		return nil, fmt.Errorf("provider down on call %d", n)
	case n == 1:
		close(p.entered)
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return p.Provider.Embed(ctx, texts, kind)
}

// A provider's answer is stored only under the version its chunks were cut from, and only on a
// chunk that has none. Writer A's write commits and its indexing asks the provider, which holds the
// answer; writer B puts another text at the same place — indexed to the end, or left pending when the
// provider fails for it; A's answer arrives last. It lands on neither: one text's vector is never
// stored under another text.
func TestALateEmbeddingDoesNotLandOnANewerText(t *testing.T) {
	f := newServiceFixture(t)
	late := &lateProvider{Provider: embedtest.NewFake(store.VectorDim), entered: make(chan struct{}), release: make(chan struct{})}
	freeA := releaseOnce(t, late.release)
	svc := New(f.repo, late, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, f.svc, store.ScopeWrite)
	ctx := t.Context()
	// A: the put indexes as part of the write, so the put is what waits.
	done := make(chan error, 1)
	go func() {
		_, _, err := svc.PutConcept(ctx, writer, f.slug, "notes/a", "---\ntype: Note\n---\nalpha words here\n")
		done <- err
	}()
	<-late.entered
	// B: the concept is written again with another text, and indexed.
	_, _, err := svc.PutConcept(ctx, writer, f.slug, "notes/a", "---\ntype: Note\n---\nbeta words here\n")
	require.NoError(t, err)
	// A's answer arrives: for a version that is not the concept's any more.
	freeA()
	require.NoError(t, <-done)
	res, err := svc.Search(ctx, writer, &Query{Text: "beta words here", Bundle: f.slug, Mode: ModeVector})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "vector", res.Mode)
	assert.Greater(t, res.Hits[0].Score, float32(0.99), "the current text's vector is the stored one, whole")

	// The same with B's chunk left pending — the provider failed for B —
	// so that only the version stands between A's answer and B's chunk.
	late2 := &lateProvider{Provider: embedtest.NewFake(store.VectorDim), fail: map[int32]bool{2: true}, entered: make(chan struct{}), release: make(chan struct{})}
	freeB := releaseOnce(t, late2.release)
	svc = New(f.repo, late2, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	done = make(chan error, 1)
	go func() {
		_, _, err := svc.PutConcept(ctx, writer, f.slug, notePathB, "---\ntype: Note\n---\ngamma words here\n")
		done <- err
	}()
	<-late2.entered
	_, _, err = svc.PutConcept(ctx, writer, f.slug, notePathB, "---\ntype: Note\n---\ndelta words here\n")
	require.NoError(t, err)
	pending, err := f.repo.ListPendingChunksOf(ctx, f.id(t, notePathB), "fake")
	require.NoError(t, err)
	require.Len(t, pending, 1, "B's chunk waits: the provider failed for it")
	freeB()
	require.NoError(t, <-done)
	pending, err = f.repo.ListPendingChunksOf(ctx, f.id(t, notePathB), "fake")
	require.NoError(t, err)
	assert.Len(t, pending, 1, "A's answer did not land on it: still pending, for the worker")
	res, err = svc.Search(ctx, writer, &Query{Text: "gamma words here", Bundle: f.slug, Mode: ModeVector})
	require.NoError(t, err)
	for _, h := range res.Hits {
		assert.NotEqual(t, notePathB, h.Path, "the previous text's meaning is not what the concept is found by")
	}
}

// countingProvider records every batch of texts it is asked for.
type countingProvider struct {
	embed.Provider
	calls [][]string
}

func (p *countingProvider) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	p.calls = append(p.calls, texts)
	return p.Provider.Embed(ctx, texts, kind)
}

// sectionBody is a body of three sections, each its own chunk: the words of
// section i are wordi, distinct from the others'.
func sectionBody(middle string) string {
	return "## One\n\n" + strings.Repeat("wordone ", 100) + "\n\n## Two\n\n" + middle + "\n\n## Three\n\n" + strings.Repeat("wordthree ", 100) + "\n"
}

// An edit re-embeds what it changed and nothing else: the chunks whose text did not move keep
// their vectors, so the concept is never out of vector search while the provider answers, and
// the provider is asked for one text where it was asked for the whole concept.
func TestAnEditReEmbedsOnlyTheChangedChunk(t *testing.T) {
	f := newServiceFixture(t)
	counting := &countingProvider{Provider: embedtest.NewFake(store.VectorDim)}
	svc := New(f.repo, counting, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, f.svc, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/long", "---\ntype: Note\n---\n"+sectionBody(strings.Repeat("wordtwo ", 100)))
	require.NoError(t, err)
	require.Len(t, counting.calls, 1)
	require.Len(t, counting.calls[0], 3, "three chunks, one call")

	_, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "notes/long", &Edit{Section: "Two", Content: strings.Repeat("replacement ", 100)})
	require.NoError(t, err)
	require.True(t, changed)
	require.Len(t, counting.calls, 2)
	require.Len(t, counting.calls[1], 1, "one text: the chunk that changed")
	assert.Contains(t, counting.calls[1][0], "replacement")
	assert.NotContains(t, counting.calls[1][0], "wordone")

	// Nothing waits, and the unchanged chunks still carry their vectors.
	pending, err := f.repo.ListPendingChunksOf(t.Context(), f.id(t, "notes/long"), "fake")
	require.NoError(t, err)
	assert.Empty(t, pending)
	res, err := svc.Search(t.Context(), writer, &Query{Text: "One " + strings.Repeat("wordone ", 100), Bundle: f.slug, Mode: ModeVector})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	assert.Equal(t, "vector", res.Mode)
	assert.Equal(t, "notes/long", res.Hits[0].Path)
	assert.Greater(t, res.Hits[0].Score, float32(0.99), "One's vector is the one it was cut for")
}
