package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// sentMarker stands for what must never leave a provider: a text that was sent, a key.
const sentMarker = "MARKER-what-was-sent"

// echoProvider stands for a provider that answers 400 with what it was sent, the key among it.
func echoProvider(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(sentMarker + r.Header.Get("Authorization") + string(body)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A provider that echoes what it was sent: the tool's answer names the class the client names, and
// no byte of the answer is in the answer or in a log line. An agent's context is what the answer enters.
func TestSearchAnswerNamesTheClassOfAProvidersFailure(t *testing.T) {
	stub := echoProvider(t)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: stub.URL, APIKey: sentMarker + "-key", Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	rr, err := rerank.New(&rerank.Config{BaseURL: stub.URL, APIKey: sentMarker + "-key", Model: "m"})
	require.NoError(t, err)
	var logs bytes.Buffer
	svc := service.New(store.New(testdb.New(t)), emb, slog.New(slog.NewTextHandler(&logs, nil)), service.Config{Reranker: rr, RerankCandidates: 20, RerankWords: true})
	f := &fixture{srv: New(svc, Options{Version: testVersion}), svc: svc, plain: map[string]string{}}
	plain, _, err := svc.CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	f.plain[tokenWriter] = plain
	f.put(t, "kb", "a", "---\ntype: Note\n---\ncanary one\n")
	f.put(t, "kb", "b", "---\ntype: Note\n---\ncanary two\n")

	e := f.endpoint(t, plain)
	const args = `{"bundle":"kb","query":"canary"}`
	assert.Equal(t, "reranker failed: rerank rerank:m: rerank: status 400", e.must(toolMemorySearch, args)["fallback_reason"])
	_, text := e.call(toolMemorySearch, args)
	assert.NotContains(t, text, sentMarker, "no tool answer")
	assert.NotContains(t, logs.String(), sentMarker, "no log line")
}

// A create's near answers the class too: its fallback_reason is the search's, and what the provider sent is in
// neither the answer nor a log line.
func TestStoreAnswerNamesTheClassOfAProvidersFailureInNear(t *testing.T) {
	stub := echoProvider(t)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: stub.URL, APIKey: sentMarker + "-key", Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	var logs bytes.Buffer
	svc := service.New(store.New(testdb.New(t)), emb, slog.New(slog.NewTextHandler(&logs, nil)), service.Config{})
	f := &fixture{srv: New(svc, Options{Version: testVersion}), svc: svc, plain: map[string]string{}}
	plain, _, err := svc.CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	f.plain[tokenWriter] = plain
	f.put(t, "kb", "b", "---\ntype: Note\ntitle: canary two\n---\ncanary two\n")
	e := f.endpoint(t, plain)

	args := `{"bundle":"kb","path":"a","content":` + js("---\ntype: Note\ntitle: canary one\n---\ncanary one\n") + `}`
	put := e.must(toolMemoryStore, args)
	near, ok := put["near"].(map[string]any)
	require.True(t, ok, "a create answers near")
	assert.Equal(t, "embedding provider failed: embedding the query: embed 0..1 of 1 with m: embeddings API status 400", near["fallback_reason"])
	raw, err := json.Marshal(put)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), sentMarker, "no tool answer")
	assert.NotContains(t, logs.String(), sentMarker, "no log line")
}
