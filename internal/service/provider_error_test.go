package service

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// marker stands for what must never leave a provider: a text that was sent, a key.
const marker = "MARKER-what-was-sent"

// echo stands for a provider that answers 400 with what it was sent, the key among it.
func echo(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(marker + r.Header.Get("Authorization") + string(body)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A provider that echoes what it was sent: every path a failure takes carries the class the client
// names. The paths are a log line of a search and of a write, the reason of an answer and the error of
// an indexing pass. What was sent is in none of them.
func TestAProvidersFailureCarriesItsClassOnEveryPath(t *testing.T) {
	stub := echo(t)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: stub.URL, APIKey: marker + "-key", Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	rr, err := rerank.New(&rerank.Config{BaseURL: stub.URL, APIKey: marker + "-key", Model: "m"})
	require.NoError(t, err)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	repo := store.New(testdb.New(t))
	plain := New(repo, emb, logger, Config{})
	writer := token(t, plain, store.ScopeWrite)
	for path, body := range map[string]string{"a": "canary one", "b": "canary two"} {
		_, _, err := plain.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+body+"\n")
		require.NoError(t, err)
	}

	// The embeddings endpoint: the words answer, and the reason names the class.
	res, err := plain.Search(t.Context(), writer, &Query{Text: "canary", Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, "embedding provider failed: embedding the query: embed 0..1 of 1 with m: embeddings API status 400", res.Fallback)
	assert.Len(t, res.Hits, 2, "the word search answers")

	// The reranker: the order stands, and the reason names the class.
	withRerank := New(repo, emb, logger, Config{Reranker: rr, RerankCandidates: 20, RerankWords: true})
	res, err = withRerank.Search(t.Context(), writer, &Query{Text: "canary", Bundle: "kb"})
	require.NoError(t, err)
	assert.Equal(t, "reranker failed: rerank rerank:m: rerank: status 400", res.Fallback)
	assert.Len(t, res.Hits, 2)

	// An indexing pass ends in the class.
	_, err = withRerank.IndexPending(t.Context(), 10)
	require.Error(t, err)
	assert.ErrorContains(t, err, "embeddings API status 400")

	assert.NotContains(t, logs.String(), marker, "no log line")
	assert.NotContains(t, res.Fallback, marker, "no answer")
	assert.NotContains(t, err.Error(), marker, "no error")
}
