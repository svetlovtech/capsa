package capsa

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The store door's server: /readyz probes the store's database, and the status view names what the start read
// of it — the version, the two extensions and the ledger — never an address. On the tests' own PostgreSQL
// server, with the two extensions.
func TestServerOnTheStoreAnswersReadyAndNamesTheDatabase(t *testing.T) {
	p := doorDatabase(t)
	cfg := doorConfig(p.URL)
	st, facts, read, err := cfg.NewStore(context.Background())
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	srv := NewServer(cfg, nil)
	srv.DatabaseFrom(facts, read)
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))

	get := func(path, token string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		req.RemoteAddr, req.Host = "127.0.0.1:4000", "127.0.0.1:8116"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	assert.Equal(t, http.StatusOK, get("/healthz", "").Code)
	assert.Equal(t, http.StatusOK, get("/readyz", "").Code, "the store's database answers the probe")

	admin, _, err := srv.svc.Tokens().CreateToken(context.Background(), "test", "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	rec := get("/api/admin/status", admin)
	require.Equal(t, http.StatusOK, rec.Code)
	var status struct {
		Database *struct {
			Version    string            `json:"version"`
			Extensions map[string]string `json:"extensions"`
			Ledger     *struct {
				Applied []int `json:"applied"`
				Pending []int `json:"pending"`
			} `json:"ledger"`
		} `json:"database"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.NotNil(t, status.Database, "the status view names the database")
	assert.NotEmpty(t, status.Database.Version)
	assert.Contains(t, status.Database.Extensions, "vector")
	assert.Contains(t, status.Database.Extensions, "pg_textsearch")
	require.NotNil(t, status.Database.Ledger, "the ledger is read live")
	assert.NotEmpty(t, status.Database.Ledger.Applied, "a start applied this binary's migrations")
	assert.Empty(t, status.Database.Ledger.Pending)
}
