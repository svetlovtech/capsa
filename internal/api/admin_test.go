package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// adminAPI mounts the admin routes the way the server does, on a plain mux,
// and returns the service, the mux and an admin token's plaintext.
func adminAPI(t *testing.T) (*service.Service, http.Handler, string) {
	t.Helper()
	svc := service.New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	plaintext, _, err := svc.CreateToken(t.Context(), "test", "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	return svc, mux, plaintext
}

type resp struct {
	status int
	body   any
	raw    string
}

// obj is the JSON object of the body (nil for a bare array).
func (r resp) obj() map[string]any {
	m, _ := r.body.(map[string]any)
	return m
}

func call(t *testing.T, h http.Handler, method, path, jwt, body string) resp {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw := rec.Body.String()
	out := resp{status: rec.Code, raw: raw}
	_ = json.Unmarshal([]byte(raw), &out.body)
	return out
}

func TestAdminRoutes(t *testing.T) {
	svc, h, jwt := adminAPI(t)

	// Fail closed: no token, a bad token, and a token without the admin scope.
	assert.Equal(t, http.StatusUnauthorized, call(t, h, "GET", "/api/admin/bundles", "", "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, "GET", "/api/admin/bundles", "not-a-token", "").status)
	reader, _, err := svc.CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, "GET", "/api/admin/bundles", reader, "").status)

	r := call(t, h, "POST", "/api/admin/bundles", jwt, `{"slug":"ops","title":"Operations"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	r = call(t, h, "POST", "/api/admin/bundles", jwt, `{"slug":"ops"}`)
	assert.Equal(t, http.StatusConflict, r.status, "a slug is unique")
	r = call(t, h, "POST", "/api/admin/bundles", jwt, `{"slug":"Bad Slug"}`)
	assert.Equal(t, http.StatusBadRequest, r.status)

	// A token with write scope, restricted to the bundle; the plaintext comes once.
	r = call(t, h, "POST", "/api/admin/tokens", jwt, `{"name":"agent","scopes":["read","write"],"bundles":["ops"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	plaintext, _ := r.obj()["token"].(string)
	require.True(t, strings.HasPrefix(plaintext, "mem_"))
	r = call(t, h, "POST", "/api/admin/tokens", jwt, `{"name":"x","scopes":["root"]}`)
	assert.Equal(t, http.StatusBadRequest, r.status)
	r = call(t, h, "POST", "/api/admin/tokens", jwt, `{"name":"y","bundles":["ghost"]}`)
	assert.Equal(t, http.StatusNotFound, r.status)

	// The agent writes a concept through the service (the MCP path is tested in mcp).
	tok, err := svc.Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, "ops", "howto/x", "---\ntype: How-to\n---\nДеплой\n")
	require.NoError(t, err)

	r = call(t, h, "GET", "/api/admin/bundles", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	list, _ := r.body.([]any)
	require.Len(t, list, 1)
	assert.Equal(t, "ops", list[0].(map[string]any)["slug"])

	r = call(t, h, "GET", "/api/admin/bundles/ops/concepts", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	assert.Len(t, r.obj()["concepts"], 1)
	r = call(t, h, "GET", "/api/admin/bundles/ops/concepts/howto/x", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "How-to", r.obj()["type"])
	assert.Contains(t, r.obj()["content"], "Деплой")
	r = call(t, h, "GET", "/api/admin/bundles/ops/concepts/howto/ghost", jwt, "")
	assert.Equal(t, http.StatusNotFound, r.status)
	r = call(t, h, "GET", "/api/admin/bundles/ghost/concepts", jwt, "")
	assert.Equal(t, http.StatusNotFound, r.status)

	r = call(t, h, "GET", "/api/admin/tokens", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	listed := r.obj()["tokens"].([]any)
	assert.Len(t, listed, 3, "admin, reader and agent")
	var id string
	for _, item := range listed {
		if m := item.(map[string]any); m["name"] == "agent" {
			id = m["id"].(string)
		}
	}
	require.NotEmpty(t, id)
	r = call(t, h, "GET", "/api/admin/stats", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	assert.Equal(t, float64(3), r.obj()["tokens"])
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/queries?limit=5", jwt, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/audit?limit=5", jwt, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/bundles/ops/episodes", jwt, "").status)

	r = call(t, h, "DELETE", "/api/admin/tokens/"+id, jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	_, err = svc.Authenticate(t.Context(), plaintext)
	assert.ErrorIs(t, err, service.ErrForbidden)

	r = call(t, h, "DELETE", "/api/admin/bundles/ops", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, http.StatusNotFound, call(t, h, "DELETE", "/api/admin/bundles/ops", jwt, "").status)
}

// An admin token restricted to one bundle sees that bundle only: its
// concepts and episodes yes, the whole-installation routes (statistics, logs,
// tokens, bundle creation) and the other bundle no.
func TestAdminTokenBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{"ops", "beta"} {
		r := call(t, h, "POST", "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":%q}`, slug, slug))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	restricted, _, err := svc.CreateToken(t.Context(), "test", "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)

	r := call(t, h, "GET", "/api/admin/bundles", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.body.([]any)
	require.Len(t, list, 1, "only the token's bundle is listed")
	assert.Equal(t, "ops", list[0].(map[string]any)["slug"])

	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/bundles/ops/concepts", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", "/api/admin/bundles/beta/concepts", restricted, "").status, "a foreign bundle reads as not found")
	assert.Equal(t, http.StatusForbidden, call(t, h, "DELETE", "/api/admin/bundles/beta", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "DELETE", "/api/admin/bundles/ghost", restricted, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, "DELETE", "/api/admin/bundles/ops", restricted, "").status, "its own bundle it may delete")

	for _, path := range []string{"stats", "queries", "audit", "tokens"} {
		assert.Equal(t, http.StatusForbidden, call(t, h, "GET", "/api/admin/"+path, restricted, "").status, path)
	}
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/bundles", restricted, `{"slug":"x"}`).status)
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/tokens", restricted, `{"name":"x"}`).status)
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/stats", admin, "").status, "the unrestricted admin sees everything")
}
