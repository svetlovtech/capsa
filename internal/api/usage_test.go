package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/internal/usage"
)

// usageAnswer is the route's answer, field for field.
type usageAnswer struct {
	Days    int                `json:"days"`
	Prices  map[string]float64 `json:"prices"`
	Rows    []store.UsageRow   `json:"rows"`
	RowsCut bool               `json:"rows_cut"`
	Totals  []service.UsageSum `json:"totals"`
	Today   []service.UsageSum `json:"today"`
}

// /usage answers the rows of the days asked — today in UTC and the days before it — the newest day first,
// with the sums per role and kind and the dollars at the price that is set: a role without one shows its
// tokens alone, and with no price set the answer carries no dollars at all. A number of days out of range is
// 400. The route is whole-installation data: a bundle-restricted admin token is refused, and no token is admitted.
func TestAdminUsageAnswersTheDaysAsked(t *testing.T) {
	price := 0.5
	repo := teststore.Store(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(repo, nil, logger, service.Config{EmbeddingsUSDPerMTok: &price})
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	// The same rows without a price: the tokens stand alone.
	bare := http.NewServeMux()
	NewHandler(service.New(repo, nil, logger, service.Config{})).Register(bare)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)

	today := time.Now().UTC()
	day := func(ago int) string { return today.AddDate(0, 0, -ago).Format(time.DateOnly) }
	require.NoError(t, repo.GrowUsage(t.Context(), []usage.Delta{
		{Day: day(0), Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 2, Errors: 1, Texts: 128, Tokens: 2_000_000},
		{Day: day(0), Role: "rerank", Kind: "search", Model: "r", Host: "stub:2", Calls: 1, Texts: 20, Tokens: 400},
		{Day: day(1), Role: "embeddings", Kind: "query", Model: "m", Host: "stub:1", Calls: 4, Texts: 4, Tokens: 800},
		{Day: day(40), Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 9, Texts: 9, Tokens: 9},
	}))

	get := func(h http.Handler, query string) (usageAnswer, string) {
		r := call(t, h, methodGET, "/api/admin/usage"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		var got usageAnswer
		require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
		return got, r.raw
	}

	got, raw := get(mux, "")
	assert.Equal(t, 30, got.Days, "thirty days when absent")
	assert.Equal(t, map[string]float64{"embeddings": 0.5}, got.Prices, "a price is present when it is set, and absent otherwise")
	require.Len(t, got.Rows, 3, "today's two rows and yesterday's; forty days ago is outside the days asked")
	days := make([]string, 0, len(got.Rows))
	for _, row := range got.Rows {
		days = append(days, row.Day)
	}
	assert.Equal(t, []string{day(0), day(0), day(1)}, days, "the newest day first")
	assert.Equal(t, []string{"embeddings", "rerank", "embeddings"}, []string{got.Rows[0].Role, got.Rows[1].Role, got.Rows[2].Role},
		"and inside a day by role, kind, model and host")
	assert.Equal(t, "stub:1", got.Rows[0].Host, "a row carries the endpoint's host alone")
	assert.False(t, got.RowsCut)
	assert.NotContains(t, raw, "rows_cut", "said only when the read reached its bound")
	// The answer is names and counts: a row has its ten fields, the answer its five, and nothing a text can ride in.
	var shape map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &shape))
	keys := make([]string, 0, len(shape))
	for k := range shape {
		keys = append(keys, k)
	}
	assert.ElementsMatch(t, []string{"days", "prices", "rows", "totals", "today"}, keys)
	first, _ := shape["rows"].([]any)[0].(map[string]any)
	keys = keys[:0]
	for k := range first {
		keys = append(keys, k)
	}
	assert.ElementsMatch(t, []string{"day", "role", "kind", "model", "host", "calls", "errors", "texts", "tokens", "no_usage"}, keys)
	assert.Equal(t, []service.UsageSum{
		{Role: "embeddings", Kind: "document", Calls: 2, Errors: 1, Texts: 128, Tokens: 2_000_000, USD: new(1.0)},
		{Role: "rerank", Kind: "search", Calls: 1, Texts: 20, Tokens: 400},
		{Role: "embeddings", Kind: "query", Calls: 4, Texts: 4, Tokens: 800, USD: new(0.0004)},
	}, got.Totals)
	assert.Equal(t, got.Totals[:2], got.Today, "today's sums are over today's rows alone")

	one, _ := get(mux, "?days=1")
	assert.Len(t, one.Rows, 2, "one day: today's alone")
	wide, _ := get(mux, "?days=60")
	assert.Len(t, wide.Rows, 4, "sixty days reach the fortieth")
	assert.Equal(t, 60, wide.Days)
	for _, query := range []string{"?days=0", "?days=367", "?days=-1", "?days=x"} {
		r := call(t, mux, methodGET, "/api/admin/usage"+query, admin, "")
		assert.Equal(t, http.StatusBadRequest, r.status, "%s: %s", query, r.raw)
	}

	none, raw := get(bare, "")
	assert.Empty(t, none.Prices, "no price named: the answer names none")
	assert.NotContains(t, raw, `"usd"`, "the tokens stand alone")
	assert.Len(t, none.Rows, 3, "the same rows, at the same days")

	// Whole-installation data: refused to a bundle-restricted admin token; the gate holds without a token.
	r := call(t, mux, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"ops"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, mux, methodGET, "/api/admin/usage", restricted, "").status)
	assert.Equal(t, http.StatusUnauthorized, call(t, mux, methodGET, "/api/admin/usage", "", "").status)
}
