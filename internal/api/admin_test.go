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
	return adminOver(t, store.New(testdb.New(t)))
}

// adminAPISealed is adminAPI over a repository that seals content at rest.
func adminAPISealed(t *testing.T) (*service.Service, http.Handler, string) {
	t.Helper()
	box, err := store.NewBox([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	repo := store.New(testdb.New(t))
	repo.SetBox(box)
	return adminOver(t, repo)
}

// adminOver mounts the admin routes over repo, without an embeddings provider
// (search answers through the full-text index), and mints an admin token.
func adminOver(t *testing.T, repo *store.Repo) (*service.Service, http.Handler, string) {
	t.Helper()
	svc := service.New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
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

	for _, path := range []string{"stats", "status", "queries", "audit", "tokens"} {
		assert.Equal(t, http.StatusForbidden, call(t, h, "GET", "/api/admin/"+path, restricted, "").status, path)
	}
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/bundles", restricted, `{"slug":"x"}`).status)
	assert.Equal(t, http.StatusForbidden, call(t, h, "POST", "/api/admin/tokens", restricted, `{"name":"x"}`).status)
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/stats", admin, "").status, "the unrestricted admin sees everything")
}

// hitPaths lists "bundle/path" of every hit of a search answer.
func hitPaths(hits any) []string {
	list, _ := hits.([]any)
	out := make([]string, 0, len(list))
	for _, h := range list {
		m, _ := h.(map[string]any)
		out = append(out, m["bundle"].(string)+"/"+m["path"].(string))
	}
	return out
}

// The search preview answers what memory_search answers, with the admin token
// as the caller: full-text here (no provider in this test), logged in the
// query log, and held to the token's bundle restriction whether or not the
// request names a bundle.
func TestAdminSearchPreview(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for slug, body := range map[string]string{"ops": "Деплой canary first", "beta": "canary in beta too"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, "howto/deploy", "---\ntype: How-to\n---\n"+body+"\n")
		require.NoError(t, err)
	}
	_, _, err = svc.PutConcept(t.Context(), tok, "ops", "howto/rollback", "---\ntype: How-to\n---\nRollback only\n")
	require.NoError(t, err)
	reader, _, err := svc.CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	for _, c := range []struct {
		name, path, token string
		status            int
	}{
		{"no token", "/api/admin/search?q=canary", "", http.StatusUnauthorized},
		{"read token", "/api/admin/search?q=canary", reader, http.StatusForbidden},
		{"empty query", "/api/admin/search?q=&bundle=ops", admin, http.StatusBadRequest},
		{"unknown bundle", "/api/admin/search?q=canary&bundle=ghost", admin, http.StatusNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := call(t, h, "GET", c.path, c.token, "")
			assert.Equal(t, c.status, r.status, r.raw)
		})
	}

	r := call(t, h, "GET", "/api/admin/search?q=canary&bundle=ops", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	res := r.obj()
	assert.Equal(t, "fts", res["mode"], "no provider: the full-text index answers")
	assert.Equal(t, []string{"ops/howto/deploy"}, hitPaths(res["hits"]))
	assert.Equal(t, "no embedding provider configured", res["fallback_reason"])

	r = call(t, h, "GET", "/api/admin/search?q=canary", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.ElementsMatch(t, []string{"ops/howto/deploy", "beta/howto/deploy"}, hitPaths(r.obj()["hits"]), "every bundle when none is named")

	r = call(t, h, "GET", "/api/admin/search?q=canary&limit=999", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.LessOrEqual(t, len(r.obj()["hits"].([]any)), 50, "the service's maximum holds")

	// The preview is a search: the query log records it like any other, under
	// the one tool name the service gives a search.
	r = call(t, h, "GET", "/api/admin/queries?limit=10", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	logged, _ := r.obj()["queries"].([]any)
	assert.Len(t, logged, 3)
	for _, q := range logged {
		assert.Equal(t, "memory_search", q.(map[string]any)["Tool"])
	}

	// A restricted admin token searches its bundles only.
	restricted, _, err := svc.CreateToken(t.Context(), "test", "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	r = call(t, h, "GET", "/api/admin/search?q=canary", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"ops/howto/deploy"}, hitPaths(r.obj()["hits"]), "no bundle named: still only its own")
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/search?q=canary&bundle=ops", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", "/api/admin/search?q=canary&bundle=beta", restricted, "").status, "a foreign bundle reads as not found")
}

// The editor's write: a whole file into an existing bundle, versioned the way
// memory_put versions it, with a stale editor refused through expected_version.
func TestAdminPutConcept(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, "POST", "/api/admin/bundles", admin, `{"slug":"ops"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	path := "/api/admin/bundles/ops/concepts/howto/deploy"
	first := "---\ntype: How-to\n---\nДеплой canary\n"
	second := "---\ntype: How-to\ntitle: Deploy\n---\nДеплой canary first\n"

	r = call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q}`, first))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, float64(1), r.obj()["version"])
	assert.Equal(t, true, r.obj()["created"], "a new path creates the concept")

	r = call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q}`, first))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, float64(1), r.obj()["version"], "unchanged content is a no-op")
	assert.Equal(t, false, r.obj()["created"])

	r = call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q,"expected_version":1}`, second))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, float64(2), r.obj()["version"], "a changed file is a new version")

	for _, c := range []struct {
		name, path, body, detail string
		status                   int
	}{
		{"stale editor", path, fmt.Sprintf(`{"content":%q,"expected_version":1}`, second+"\n"), "is at version 2", http.StatusConflict},
		{"expected a new concept", path, fmt.Sprintf(`{"content":%q,"expected_version":0}`, second), "is at version 2", http.StatusConflict},
		{"expected an existing concept", "/api/admin/bundles/ops/concepts/howto/missing", fmt.Sprintf(`{"content":%q,"expected_version":1}`, second), "does not exist", http.StatusConflict},
		{"not a concept", path, `{"content":"no frontmatter here"}`, "", http.StatusBadRequest},
		{"reserved path", "/api/admin/bundles/ops/concepts/index", fmt.Sprintf(`{"content":%q}`, second), "", http.StatusBadRequest},
		{"malformed body", path, `{"content":`, "", http.StatusUnprocessableEntity},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := call(t, h, "PUT", c.path, admin, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
			if c.detail != "" {
				assert.Contains(t, r.obj()["detail"], c.detail)
			}
		})
	}
	r = call(t, h, "GET", path, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, float64(2), r.obj()["version"], "a refused write changed nothing")

	r = call(t, h, "PUT", "/api/admin/bundles/ghost/concepts/howto/x", admin, fmt.Sprintf(`{"content":%q}`, second))
	assert.Equal(t, http.StatusNotFound, r.status, "an unknown bundle is not created by a write")
	r = call(t, h, "GET", "/api/admin/bundles", admin, "")
	list, _ := r.body.([]any)
	assert.Len(t, list, 1, "still only ops")

	r = call(t, h, "PUT", "/api/admin/bundles/ops/concepts/howto/fresh", admin, fmt.Sprintf(`{"content":%q,"expected_version":0}`, first))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, float64(1), r.obj()["version"], "expected_version 0 on a new path creates it")

	reader, _, err := svc.CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, "PUT", path, reader, fmt.Sprintf(`{"content":%q}`, second)).status)

	// Every write is audited under the admin token's name.
	r = call(t, h, "GET", "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var puts int
	for _, e := range r.obj()["audit"].([]any) {
		if m := e.(map[string]any); m["Action"] == "concept.put" {
			puts++
			assert.Equal(t, "admin:admin", m["Actor"])
		}
	}
	assert.Equal(t, 4, puts, "create, no-op, new version and the new path are each one concept.put")
}

// A bundle-restricted admin token writes to its own bundles only: 403 for a
// foreign one, 404 for none.
func TestAdminPutConceptBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{"ops", "beta"} {
		r := call(t, h, "POST", "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	restricted, _, err := svc.CreateToken(t.Context(), "test", "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	body := fmt.Sprintf(`{"content":%q}`, "---\ntype: How-to\n---\nДеплой\n")
	assert.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/howto/deploy", restricted, body).status, "its own bundle")
	assert.Equal(t, http.StatusForbidden, call(t, h, "PUT", "/api/admin/bundles/beta/concepts/howto/deploy", restricted, body).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "PUT", "/api/admin/bundles/ghost/concepts/howto/deploy", restricted, body).status)
	r := call(t, h, "GET", "/api/admin/bundles/beta/concepts", admin, "")
	assert.Empty(t, r.obj()["concepts"], "the refused write stored nothing")
}

// The status route is what the console's first screen reads: is vector search
// available, and is the stored content sealed.
func TestAdminStatus(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, "ops", "howto/deploy", "---\ntype: How-to\n---\nДеплой\n")
	require.NoError(t, err)

	r := call(t, h, "GET", "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, false, r.obj()["embeddings"], "no provider configured")
	assert.Equal(t, float64(0), r.obj()["sealed_values"])
	assert.Greater(t, r.obj()["plaintext_values"].(float64), float64(0))

	restricted, _, err := svc.CreateToken(t.Context(), "test", "ops-admin", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, "GET", "/api/admin/status", restricted, "").status, "whole-installation data")
	reader, _, err := svc.CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, "GET", "/api/admin/status", reader, "").status)

	svc, h, admin = adminAPISealed(t)
	tok, err = svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, "ops", "howto/deploy", "---\ntype: How-to\ntitle: Deploy\n---\nДеплой\n")
	require.NoError(t, err)
	r = call(t, h, "GET", "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Greater(t, r.obj()["sealed_values"].(float64), float64(0), "every content value of the concept is sealed")
	assert.Equal(t, float64(0), r.obj()["plaintext_values"])
}
