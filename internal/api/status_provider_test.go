package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// renamedProvider answers to another model's name with the same vectors:
// what a model switch looks like to the service.
type renamedProvider struct{ embed.Provider }

func (p renamedProvider) Name() string { return "other-model" }

// With a provider the status pair's arithmetic changes twice: the write
// indexed its chunks at once — indexed over all of them, nothing stale, and
// the poll carries no rows — and a switch of the model's name makes every
// stored vector another model's, none ranked and every one counted stale,
// the bundle's row all pending, the totals unchanged.
func TestAdminStatusWithAProvider(t *testing.T) {
	repo := store.New(testdb.New(t))
	svc := service.New(repo, embed.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	handler := NewHandler(svc)
	h := http.NewServeMux()
	handler.Register(h)

	admin, _, err := svc.CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	writer, _, err := svc.CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)

	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"ops"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	tok, err := svc.Authenticate(t.Context(), writer)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, pathDeploy, "---\ntype: How-to\n---\nDeploy\n\nShip the service, then roll it back.\n\n## Steps\n\nOne step.\n")
	require.NoError(t, err)

	// The write embedded its chunks at once: indexed over all of them,
	// nothing stale, and the poll's answer carries no rows.
	r = call(t, h, methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj := r.obj()
	require.NotNil(t, obj, r.raw)
	assert.Equal(t, true, obj["embeddings"])
	total, _ := obj["chunks_total"].(float64)
	assert.Greater(t, total, float64(0), "the concept's chunks are counted")
	indexed, _ := obj["chunks_indexed"].(float64)
	assert.InDelta(t, total, indexed, 0, "the write indexed its chunks")
	assert.InDelta(t, float64(0), obj["stale_embeddings"], 0)
	assert.NotContains(t, obj, "bundles", "the poll's answer carries no row: the listing is asked apart")

	r = call(t, h, methodGET, "/api/admin/status?rows=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj = r.obj()
	require.NotNil(t, obj, r.raw)
	rows, _ := obj["bundles"].([]any)
	require.Len(t, rows, 1, "a row a bundle, by slug")
	row, _ := rows[0].(map[string]any)
	require.NotNil(t, row, r.raw)
	assert.Equal(t, slugOps, row["slug"])
	chunks, _ := row["chunks"].(float64)
	idx, _ := row["indexed"].(float64)
	pending, _ := row["pending"].(float64)
	assert.InDelta(t, chunks, idx, 0, "every chunk of the bundle carries a vector of the identity")
	assert.InDelta(t, float64(0), pending, 0)
	assert.InDelta(t, total, chunks, 0, "the row's chunks are the totals")

	// The same repo under another model's name: a vector of another known
	// model is never ranked — none indexed, every one stale — and the row
	// waits whole, its chunks unchanged.
	svc2 := service.New(repo, renamedProvider{embed.NewFake(store.VectorDim)}, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	handler2 := NewHandler(svc2)
	h2 := http.NewServeMux()
	handler2.Register(h2)

	r = call(t, h2, methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj = r.obj()
	require.NotNil(t, obj, r.raw)
	total2, _ := obj["chunks_total"].(float64)
	assert.InDelta(t, total, total2, 0, "the totals hold under the switch")
	assert.InDelta(t, float64(0), obj["chunks_indexed"], 0, "a vector of another known model is never ranked")
	stale, _ := obj["stale_embeddings"].(float64)
	assert.Greater(t, stale, float64(0))
	assert.InDelta(t, total2, stale, 0, "every stored vector is another model's")

	r = call(t, h2, methodGET, "/api/admin/status?rows=1", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj = r.obj()
	require.NotNil(t, obj, r.raw)
	rows, _ = obj["bundles"].([]any)
	require.Len(t, rows, 1)
	row, _ = rows[0].(map[string]any)
	require.NotNil(t, row, r.raw)
	assert.Equal(t, slugOps, row["slug"])
	chunks2, _ := row["chunks"].(float64)
	assert.InDelta(t, chunks, chunks2, 0, "the bundle's chunks are unchanged")
	assert.InDelta(t, float64(0), row["indexed"], 0, "none of them carries the new model's vector")
	assert.InDelta(t, chunks2, row["pending"], 0, "every one waits for the index pass")
}

// A provider that is configured and fails is named by its class alone:
// /status answers `provider_error` — one of the five — for each class the
// last indexing pass failed by; it is absent before any pass and after a
// pass that embedded everything it tried, while `embeddings` stays true,
// since a provider is configured. And nothing more comes out: with the
// client's own error — whose text carries the address it called and the key
// it sent — the answer has the class and neither.
func TestAdminStatusNamesTheProviderFailureByClassAlone(t *testing.T) {
	fake := embed.NewFake(store.VectorDim)
	svc := service.New(store.New(testdb.New(t)), fake, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	handler := NewHandler(svc)
	h := http.NewServeMux()
	handler.Register(h)

	admin, _, err := svc.CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)

	status := func() map[string]any {
		r := call(t, h, methodGET, "/api/admin/status", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		obj := r.obj()
		require.NotNil(t, obj, r.raw)
		assert.Equal(t, true, obj["embeddings"], "a provider is configured, failing or not")
		return obj
	}

	// Chunks written while the provider refuses them wait for a pass.
	write := func(path string) {
		_, _, err := svc.PutConcept(t.Context(), tok, slugOps, path, "---\ntype: How-to\n---\nDeploy\n\n"+path+"\n\n## Steps\n\nOne step.\n")
		require.NoError(t, err)
	}
	write("howto/one")
	assert.NotContains(t, status(), "provider_error", "until a pass has run in this process")

	for _, class := range embed.Classes {
		fake.Class = class
		write("howto/" + string(class))
		_, _ = svc.IndexPass(t.Context(), 10)
		obj := status()
		assert.Equal(t, string(class), obj["provider_error"], "the last pass's class, as the route answers it")
		assert.Contains(t, []any{"unauthorized", "timeout", "unreachable", "refused", "other"}, obj["provider_error"], "one of the five, and nothing else")
	}

	// The model takes everything: the pass embeds it all, and the field is gone.
	fake.Class = ""
	_, err = svc.IndexPass(t.Context(), 10)
	require.NoError(t, err)
	assert.NotContains(t, status(), "provider_error", "a clean pass leaves nothing to say")
}

// The client's own error names the address it called and the key it sent;
// the status repeats neither — the class alone.
func TestAdminStatusCarriesNoWordOfTheProviderSError(t *testing.T) {
	const sent = "sk-live-0123456789abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + sent + ` for ` + r.Host + `"}}`))
	}))
	t.Cleanup(srv.Close)
	provider, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: srv.URL, APIKey: sent, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	svc := service.New(store.New(testdb.New(t)), provider, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	handler := NewHandler(svc)
	h := http.NewServeMux()
	handler.Register(h)

	admin, _, err := svc.CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, pathDeploy, "---\ntype: How-to\n---\nDeploy\n\nShip the service.\n\n## Steps\n\nOne step.\n")
	require.NoError(t, err, "the concept is stored; its chunks wait")
	_, _ = svc.IndexPass(t.Context(), 10)

	r := call(t, h, methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj := r.obj()
	require.NotNil(t, obj, r.raw)
	assert.Equal(t, "unauthorized", obj["provider_error"])
	assert.Equal(t, true, obj["embeddings"])
	for _, word := range []string{sent, "Incorrect", srv.URL, srv.Listener.Addr().String(), "embeddings API"} {
		assert.NotContains(t, r.raw, word, "the answer carries the class and no word of the message")
	}
}
