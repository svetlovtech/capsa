package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// An import over HTTP carries the `embeddings` object beside the counts, as the command's document does. The
// chunks are the server's worker's to embed, so nothing was sent; where no endpoint is set the object says
// that nothing left this host, and how many wait is the import's own count.
func TestV1ImportCarriesTheEmbeddingsObject(t *testing.T) {
	f := newV1Fix(t)
	newBundle(t, &f, "where")
	_, files := ownFiles(t)
	r := importOverHTTP(t, &f, "where", "", filesOf(files)...)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	var got map[string]any
	require.NoError(t, json.Unmarshal(r.body, &got))
	assert.Equal(t, map[string]any{"endpoint": nil, "note": service.EmbeddingsNone}, got["embeddings"])
	assert.Contains(t, got, "pending_chunks", "the import's count, once")
	assert.NotContains(t, got["embeddings"], "sent")
}

// An import over HTTP carries the fallback's host in `embeddings` — `fallback`, a host alone — once the fallback
// answered in this server, and not before: asked is not answered. The import itself sent
// nothing: the key says the server's worker had a batch come back from the second address, where the first did
// not answer in a way that can change.
func TestV1ImportNamesTheFallbackThatAnswered(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	base := down.URL
	down.Close() // a connection error: the fallback is asked
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) //nolint:errchkjson // a test double answers whatever it is asked
		vec := make([]float64, store.VectorDim)
		for i := range vec {
			vec[i] = 0.01
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": vec})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data}) //nolint:errchkjson // a map of numbers
	}))
	t.Cleanup(mirror.Close)
	primary, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: base, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	second, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: mirror.URL, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	fo := embed.NewFailover(primary, second, "mirror.example")
	svc := service.New(teststore.Store(t), fo, slog.New(slog.DiscardHandler),
		service.Config{EmbeddingsBaseURL: "https://u:p@api.example.com/v1"})
	h := http.NewServeMux()
	NewHandler(svc).Register(h)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	full, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "full", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	f := v1Fix{svc: svc, h: h, admin: admin, full: full}
	newBundle(t, &f, "where")
	_, files := ownFiles(t)
	embOf := func() map[string]any {
		r := importOverHTTP(t, &f, "where", "", filesOf(files)...)
		require.Equal(t, http.StatusOK, r.status, string(r.body))
		var got map[string]any
		require.NoError(t, json.Unmarshal(r.body, &got))
		emb, ok := got["embeddings"].(map[string]any)
		require.True(t, ok, "the answer carries the object: %v", got)
		return emb
	}
	emb := embOf()
	assert.Equal(t, "https://***@api.example.com", emb["endpoint"])
	assert.NotContains(t, emb, "fallback", "set, and not answered yet: the first address alone")
	assert.False(t, svc.FallbackAnswered())

	_, err = fo.Embed(t.Context(), []string{"a text"}, embed.Document)
	require.NoError(t, err, "the fallback answered: it is counted in this server")
	emb = embOf()
	assert.Equal(t, "https://***@api.example.com", emb["endpoint"], "the first address stays as it is")
	assert.Equal(t, "mirror.example", emb["fallback"], "the host the provider was built with, and nothing else of the address")
}
