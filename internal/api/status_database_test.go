package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// adminAPIHandler builds the admin handler unmounted, for the tests that tell
// it what the start read of the database: set before Register, as the wiring does.
func adminAPIHandler(t *testing.T) (*service.Service, *Handler, string) {
	t.Helper()
	svc := service.New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	h := NewHandler(svc)
	plaintext, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	return svc, h, plaintext
}

// mount mounts the handler's routes; call takes the handler it serves through.
func mount(h *Handler) http.Handler {
	mux := http.NewServeMux()
	h.Register(mux)
	return mux
}

// The database a start read reaches /status as identifiers and versions — the
// server's version, the two extensions, the ledger read live — and never as
// an address. A handler told nothing answers no database at all.
func TestAdminStatusNamesTheDatabase(t *testing.T) {
	svc, h, admin := adminAPIHandler(t)
	h.DatabaseFrom(
		DatabaseFacts{
			Version:    "17.12",
			Extensions: map[string]string{"vector": "0.8.7", "pg_textsearch": "1.6.1"},
		},
		func(_ context.Context) ([]int, []int, error) {
			return []int{1, 2}, []int{7}, nil
		},
	)
	_, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)

	r := call(t, mount(h), methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	obj := r.obj()
	db, ok := obj["database"].(map[string]any)
	require.True(t, ok, "the answer names the database: %v", obj)
	assert.Equal(t, "17.12", db["version"])
	exts, _ := db["extensions"].(map[string]any)
	require.Len(t, exts, 2)
	assert.Equal(t, "0.8.7", exts["vector"])
	assert.Equal(t, "1.6.1", exts["pg_textsearch"])
	ledger, _ := db["ledger"].(map[string]any)
	require.NotNil(t, ledger, "the ledger is read live")
	applied, _ := ledger["applied"].([]any)
	require.Len(t, applied, 2)
	assert.InDelta(t, 1, applied[0], 0)
	assert.InDelta(t, 2, applied[1], 0)
	pending, _ := ledger["pending"].([]any)
	require.Len(t, pending, 1)
	assert.InDelta(t, 7, pending[0], 0)
	assert.NotContains(t, obj, "url", "no address, whatever the handler was told")
}

func TestAdminStatusNamesNoDatabaseWhenToldNone(t *testing.T) {
	svc, h, admin := adminAPIHandler(t)
	_, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)

	r := call(t, mount(h), methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.NotContains(t, r.obj(), "database")
}

// A ledger that cannot be read fails the route: the screen is not told a
// ledger that was not read.
func TestAdminStatusFailsWhenTheLedgerCannotBeRead(t *testing.T) {
	svc, h, admin := adminAPIHandler(t)
	h.DatabaseFrom(DatabaseFacts{Version: "17.12", Extensions: map[string]string{}},
		func(_ context.Context) ([]int, []int, error) {
			return nil, nil, context.DeadlineExceeded
		},
	)
	_, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)

	r := call(t, mount(h), methodGET, "/api/admin/status", admin, "")
	assert.Equal(t, http.StatusInternalServerError, r.status, r.raw)
}
