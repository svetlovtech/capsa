package api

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
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// marker stands for what must never leave a provider: a text that was sent, a key.
const marker = "MARKER-what-was-sent"

// echoProvider stands for a provider that answers 400 with what it was sent, the key among it.
func echoProvider(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(marker + r.Header.Get("Authorization") + string(body)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A provider that echoes what it was sent: the HTTP answer's fallback_reason names the class the
// client names, and no byte of the answer is in the HTTP answer or in a log line.
func TestAdminSearchNamesTheClassOfAProvidersFailure(t *testing.T) {
	stub := echoProvider(t)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: stub.URL, APIKey: marker + "-key", Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	rr, err := rerank.New(&rerank.Config{BaseURL: stub.URL, APIKey: marker + "-key", Model: "m"})
	require.NoError(t, err)
	var logs bytes.Buffer
	svc := service.New(teststore.Store(t), emb, slog.New(slog.NewTextHandler(&logs, nil)), service.Config{Reranker: rr, RerankCandidates: 20, RerankWords: true})
	handler := NewHandler(svc)
	h := http.NewServeMux()
	handler.Register(h)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for path, body := range map[string]string{"a": "canary one", "b": "canary two"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slugOps, path, "---\ntype: Note\n---\n"+body+"\n")
		require.NoError(t, err)
	}

	r := call(t, h, methodGET, "/api/admin/search?q=canary&mode=word", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "reranker failed: rerank rerank:m: rerank: status 400", r.obj()["fallback_reason"])
	assert.NotContains(t, r.raw, marker, "no HTTP answer")
	assert.NotContains(t, logs.String(), marker, "no log line")
}
