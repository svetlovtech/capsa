package capsa

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/usage"
)

// A Config with a meter has the clients it builds report to it — the provider's and the reranker's, one call for each
// exchange, answered or failed — and what they reported is held until a flush. The addresses are a fake server's.
func TestTheClientsOfAConfigReportToItsMeter(t *testing.T) {
	embeddings := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0,0]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`))
	}))
	t.Cleanup(embeddings.Close)
	reranker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":5}}`))
	}))
	t.Cleanup(reranker.Close)

	m := usage.NewMeter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	cfg := &Config{
		EmbeddingsBaseURL: embeddings.URL,
		EmbeddingsModel:   "m",
		EmbeddingsDim:     3,
		RerankBaseURL:     reranker.URL,
		RerankModel:       "r",
		RerankAPI:         "generic",
		Meter:             m,
	}
	provider, err := cfg.NewProvider()
	require.NoError(t, err)
	// The outcomes are the clients' own tests' concern: a call is counted answered or failed alike.
	_, _ = provider.Embed(t.Context(), []string{"a text"}, embed.Query)
	r, err := cfg.NewReranker()
	require.NoError(t, err)
	require.NotNil(t, r)
	_, _ = r.Rerank(t.Context(), "a query", []string{"a", "b"})

	rows, calls := m.Held()
	assert.Equal(t, int64(2), rows, "one row for the embeddings, one for the reranker")
	assert.Equal(t, int64(2), calls, "one call per exchange")

	// A Config without a meter builds the same clients; nobody is told and nothing fails.
	bare := *cfg
	bare.Meter = nil
	provider, err = bare.NewProvider()
	require.NoError(t, err)
	_, _ = provider.Embed(t.Context(), []string{"a text"}, embed.Query)
	rows, calls = m.Held()
	assert.Equal(t, int64(2), calls, "the meter heard nothing of it")
	assert.Equal(t, int64(2), rows)
}
