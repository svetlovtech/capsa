package capsa

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

// A provider's calls reach the route, end to end: a Config whose meter is bound to a repository over the test
// server and to a fake embeddings endpoint that reports its usage; an import, an index pass and a search; one
// flush by hand; GET /api/admin/usage answers their rows — the documents' and the query's — with the tokens the
// endpoint reported, under the model and at the host it was asked.
func TestAProvidersCallsReachTheUsageRoute(t *testing.T) {
	const dim, tokensAText = 256, 3
	embeddings := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		vector := make([]float32, dim)
		vector[0] = 1
		answer := struct {
			Data  []map[string]any `json:"data"`
			Usage map[string]int64 `json:"usage"`
		}{Usage: map[string]int64{"prompt_tokens": int64(tokensAText * len(req.Input)), "total_tokens": int64(tokensAText * len(req.Input))}}
		for i := range req.Input {
			answer.Data = append(answer.Data, map[string]any{"index": i, "embedding": vector})
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(embeddings.Close)

	client := testdb.NewDim(t, dim)
	m := usage.NewMeter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	cfg := &Config{EmbeddingsBaseURL: embeddings.URL, EmbeddingsModel: "m", EmbeddingsDim: dim, Meter: m}
	repo, err := cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	m.Bind(repo)
	provider, err := cfg.NewProvider()
	require.NoError(t, err)
	svc, err := cfg.NewService(repo, provider, cfg.NewLogger())
	require.NoError(t, err)

	// The documents: an import leaves its chunks pending and one pass embeds them — one batch, one exchange.
	imported, err := svc.ImportBundle(t.Context(), "cli:import", "testdata/smoke", "usage-e2e", false, false)
	require.NoError(t, err)
	pass, err := svc.IndexPass(t.Context(), 64)
	require.NoError(t, err)
	require.Positive(t, pass.Embedded)
	assert.Equal(t, imported.Pending, pass.Embedded)
	_, calls := m.Held()
	assert.Equal(t, int64(1), calls, "the pass asked the endpoint once")

	// The query: a search embeds what it was asked — one exchange more.
	plaintext, tok, err := svc.CreateToken(t.Context(), "cli:admin", "e2e", []string{store.ScopeAdmin, store.ScopeRead}, nil)
	require.NoError(t, err)
	_, err = svc.Search(t.Context(), tok, &service.Query{Text: "the colour of the flag", Bundle: "usage-e2e", Limit: 3})
	require.NoError(t, err)
	rows, calls := m.Held()
	assert.Equal(t, int64(2), calls, "a document call and a query call")
	assert.Equal(t, int64(2), rows)
	require.NoError(t, m.Flush(t.Context()))
	rows, calls = m.Held()
	assert.Zero(t, calls, "a flush by hand sends everything held")
	assert.Zero(t, rows)

	h := api.NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/usage?days=1", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+plaintext)
	mux.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var view service.UsageView
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &view))
	assert.Equal(t, 1, view.Days)

	day, host := time.Now().UTC().Format(time.DateOnly), usage.HostOf(embeddings.URL)
	documents := int64(tokensAText * pass.Embedded)
	want := []store.UsageRow{
		{Day: day, Role: "embeddings", Kind: "document", Model: "m", Host: host, Calls: 1, Texts: int64(pass.Embedded), Tokens: documents},
		{Day: day, Role: "embeddings", Kind: "query", Model: "m", Host: host, Calls: 1, Texts: 1, Tokens: tokensAText},
	}
	assert.Equal(t, want, view.Rows)
	sums := []service.UsageSum{
		{Role: "embeddings", Kind: "document", Calls: 1, Texts: int64(pass.Embedded), Tokens: documents},
		{Role: "embeddings", Kind: "query", Calls: 1, Texts: 1, Tokens: tokensAText},
	}
	assert.Equal(t, sums, view.Totals)
	assert.Equal(t, sums, view.Today, "every row is of today")
}
