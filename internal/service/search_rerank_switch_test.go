package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// gammaFirst is a reranker that puts the text with "gamma" first, whatever order the leg gave it:
// the two legs rank the three concepts differently, and the test is about the reranker's order.
type gammaFirst struct{ calls int }

func (g *gammaFirst) Name() string { return "fake-reranker" }

func (g *gammaFirst) Rerank(_ context.Context, _ string, texts []string) ([]rerank.Score, error) {
	g.calls++
	out := make([]rerank.Score, 0, len(texts))
	for i, text := range texts {
		score := float32(0.5)
		if strings.Contains(text, "gamma") {
			score = 0.9
		}
		out = append(out, rerank.Score{Index: i, Value: score})
	}
	return out, nil
}

// searchOver builds a service over the test's server, its graph left as it is.
func searchOver(st store.Store, provider embed.Provider, cfg Config) *Service { //nolint:gocritic // the shape every caller writes; a pointer here would change them all
	return New(st, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg)
}

// The switch of the mode that answers decides whether a configured reranker runs, and a request's own
// choice stands over it: each mode's cells — the switch on and off, the request on, off and absent —
// with a reranker that counts its calls. A leg the reranker does not order answers as a server without
// one does: the same hits, in the same order, with the same scores, and no reranker named.
func TestSearchRerankSwitchPerMode(t *testing.T) {
	client := teststore.Store(t)
	fake := embed.NewFake(store.VectorDim)
	seed := New(client, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, seed, store.ScopeWrite)
	for path, text := range map[string]string{"a": fixtureAlpha, "b": fixtureBeta, "c": "gamma"} {
		_, _, err := seed.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	plain := New(client, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	for _, mode := range []string{ModeHybrid, ModeVector, ModeWord} {
		base, err := plain.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: mode})
		require.NoError(t, err)
		for _, on := range []bool{true, false} {
			for _, ask := range []string{"absent", "on", "off"} {
				t.Run(fmt.Sprintf("%s/switch=%t/rerank=%s", mode, on, ask), func(t *testing.T) {
					rr := &gammaFirst{}
					svc := searchOver(client, fake, Config{Reranker: rr, RerankCandidates: 20, RerankWords: on, RerankVector: on})
					res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: mode,
						RerankOn: ask == "on", SkipRerank: ask == "off"})
					require.NoError(t, err)
					wanted := ask == "on" || ask == "absent" && on
					assert.Equal(t, wanted, rr.calls == 1, "the reranker ran: %v, its calls: %d", wanted, rr.calls)
					if !wanted {
						assert.Equal(t, base.Mode, res.Mode, "no suffix: the mode of a server without a reranker")
						assert.Equal(t, "", res.Reranker, "a reranker that did not run is not named")
						assert.Empty(t, res.Fallback)
						require.Len(t, res.Hits, len(base.Hits))
						for i := range res.Hits {
							assert.Equal(t, base.Hits[i].Path, res.Hits[i].Path, "hit %d", i)
							assert.Equal(t, base.Hits[i].Score, res.Hits[i].Score, "hit %d", i)
						}
						return
					}
					// The word leg answers under its own name, fts; the vector leg under the mode's.
					leg := mode
					if mode == ModeWord {
						leg = modeFTS
					}
					assert.Equal(t, leg+rerankSuffix, res.Mode)
					assert.Equal(t, "fake-reranker", res.Reranker)
					require.Len(t, res.Hits, 3)
					assert.Equal(t, "c", res.Hits[0].Path, "the reranker's order is the answer's")
					assert.InDelta(t, 0.9, res.Hits[0].Score, 1e-6)
				})
			}
		}
	}
}

// A failing reranker is a fallback in either mode, never an error: the leg's own order stands, the
// answer says why and names no reranker.
func TestSearchRerankerFailsInEachMode(t *testing.T) {
	client := teststore.Store(t)
	fake := embed.NewFake(store.VectorDim)
	seed := New(client, fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, seed, store.ScopeWrite)
	for path, text := range map[string]string{"a": fixtureAlpha, "b": fixtureBeta, "c": "gamma"} {
		_, _, err := seed.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	for mode, leg := range map[string]string{ModeVector: ModeVector, ModeWord: modeFTS} {
		svc := searchOver(client, fake, Config{Reranker: &fakeReranker{err: errors.New("down")}, RerankWords: true, RerankVector: true})
		res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: mode})
		require.NoError(t, err, mode)
		assert.Equal(t, leg, res.Mode, mode)
		assert.Contains(t, res.Fallback, "reranker failed", mode)
		assert.Equal(t, "", res.Reranker, mode)
		require.Len(t, res.Hits, 3, mode)
	}
}

// A reranker slower than the bound of a call (CAPSA_RERANK_TIMEOUT_SECONDS, here the client's own
// Timeout) is a failing one: the search's own order stands and the answer says why. The fake endpoint
// holds its answer for three seconds; the bound is one.
func TestSearchRerankerOverItsBound(t *testing.T) {
	// The endpoint holds its answer longer than the bound; the client gives up first. (A handler that
	// waited on its request's context alone would never see an HTTP/1.1 client go away while the
	// body is unread, and the server's Close would wait for it.)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"relevance_score":1}]}`))
	}))
	t.Cleanup(slow.Close)
	bounded, err := rerank.New(&rerank.Config{BaseURL: slow.URL + "/v1", Timeout: time.Second})
	require.NoError(t, err)
	client := teststore.Store(t)
	fake := embed.NewFake(store.VectorDim)
	svc := searchOver(client, fake, Config{Reranker: bounded, RerankWords: true, RerankVector: true})
	writer := token(t, svc, store.ScopeWrite)
	for path, text := range map[string]string{"a": fixtureAlpha, "b": fixtureBeta, "c": "gamma"} {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, ModeVector, res.Mode, "the vector order stands")
	assert.Contains(t, res.Fallback, "reranker failed")
	require.Len(t, res.Hits, 3)
}
