package capsa

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestServerWiresEverything(t *testing.T) {
	pool := testdb.New(t)
	repo := store.New(pool)
	fake := embed.NewFake(1024)
	srv := NewServer(&Config{IndexInterval: 50 * time.Millisecond, EmbeddingsModel: "fake"}, fake)
	require.NoError(t, srv.Start(context.Background(), pool, quietLogger()))
	assert.True(t, srv.svc.HasEmbeddings())

	// Routes: health open, the admin API behind the admin scope, MCP at /mcp.
	get := func(method, path, token string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, http.NoBody)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	assert.Equal(t, http.StatusUnauthorized, get(http.MethodPost, "/mcp", "").Code, "the MCP endpoint needs a bearer token")
	assert.Equal(t, http.StatusUnauthorized, get(http.MethodGet, "/api/admin/bundles", "").Code)
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/healthz", "").Code)
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/readyz", "").Code)
	adminPage := get(http.MethodGet, "/admin/", "")
	assert.Equal(t, http.StatusOK, adminPage.Code, "the admin page is served")
	assert.Equal(t, http.StatusMovedPermanently, get(http.MethodGet, "/admin", "").Code)
	reader, _, err := srv.svc.CreateToken(context.Background(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, get(http.MethodGet, "/api/admin/bundles", reader).Code, "a read token does not open the admin API")
	assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, get(http.MethodPost, "/mcp", reader).Code, "a read token reaches the MCP endpoint")

	// The worker embeds what a write left pending: simulate with a direct import
	// of a bundle while the provider is down, then let the worker run.
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntype: x\n---\nalpha beta gamma\n"), 0o644))
	fake.Err = context.DeadlineExceeded // any error: the import stores chunks, indexing fails
	_, err = srv.svc.ImportBundle(context.Background(), "test", root, "kb", false, false)
	require.NoError(t, err)
	fake.Err = nil
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		n, err := repo.CountPendingChunks(context.Background(), "")
		require.NoError(t, err)
		if n == 0 || time.Now().After(deadline) {
			assert.Equal(t, 0, n, "the worker embedded the pending chunk")
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done

	// A bad configuration is reported at startup, not at the first request.
	bad := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa", EmbeddingsDim: 7}, nil)
	err = bad.Start(context.Background(), pool, quietLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1024")
	mismatch := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, embed.NewFake(8))
	err = mismatch.Start(context.Background(), pool, quietLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dimensions")
}

func TestServerWithoutProvider(t *testing.T) {
	pool := testdb.New(t)
	srv := NewServer(&Config{DatabaseURL: "postgres://u:p@db:5432/capsa"}, nil)
	require.NoError(t, srv.Start(context.Background(), pool, quietLogger()))
	assert.False(t, srv.svc.HasEmbeddings())
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/bundles", http.NoBody))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, srv.RunWorker(ctx), "nothing to index for: the worker returns at once")
}
