package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// adminAPI mounts the admin routes the way the server does, on a plain mux,
// and returns the service, the mux and an admin token's plaintext.
func adminAPI(t *testing.T) (*service.Service, http.Handler, string) {
	t.Helper()
	return adminOver(t, teststore.Store(t))
}

// adminOver mounts the admin routes over st, without an embeddings provider
// (search answers through the full-text index), and mints an admin token.
func adminOver(t *testing.T, st store.Store) (*service.Service, http.Handler, string) {
	t.Helper()
	svc := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{})
	storesOf[svc] = st
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	plaintext, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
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
	assert.Equal(t, http.StatusUnauthorized, call(t, h, methodGET, "/api/admin/bundles", "", "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles", "not-a-token", "").status)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/bundles", reader, "").status)

	r := call(t, h, methodPOST, "/api/admin/bundles", jwt, `{"slug":"ops","title":"Operations"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	r = call(t, h, methodPOST, "/api/admin/bundles", jwt, `{"slug":"ops"}`)
	assert.Equal(t, http.StatusConflict, r.status, "a slug is unique")
	r = call(t, h, methodPOST, "/api/admin/bundles", jwt, `{"slug":"Bad Slug"}`)
	assert.Equal(t, http.StatusBadRequest, r.status)

	// A token with write scope, restricted to the bundle; the plaintext comes once.
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","scopes":["read","write"],"bundles":["ops"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	plaintext, _ := r.obj()["token"].(string)
	require.True(t, strings.HasPrefix(plaintext, "sk-capsa-"))
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"x","scopes":["root"]}`)
	assert.Equal(t, http.StatusBadRequest, r.status)
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"y","bundles":["ghost"]}`)
	assert.Equal(t, http.StatusNotFound, r.status)

	// The agent writes a concept through the service (the MCP path is tested in mcp).
	tok, err := svc.Tokens().Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, "howto/x", "---\ntype: How-to\n---\nДеплой\n")
	require.NoError(t, err)

	r = call(t, h, methodGET, "/api/admin/bundles", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	list, _ := r.body.([]any)
	require.Len(t, list, 1)
	assert.Equal(t, slugOps, list[0].(map[string]any)["slug"])

	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	assert.Len(t, r.obj()["concepts"], 1)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts/howto/x", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "How-to", r.obj()["type"])
	assert.Contains(t, r.obj()["content"], "Деплой")
	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts/howto/ghost", jwt, "")
	assert.Equal(t, http.StatusNotFound, r.status)
	r = call(t, h, methodGET, "/api/admin/bundles/ghost/concepts", jwt, "")
	assert.Equal(t, http.StatusNotFound, r.status)

	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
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
	r = call(t, h, methodGET, "/api/admin/stats", jwt, "")
	require.Equal(t, http.StatusOK, r.status)
	assert.InDelta(t, float64(3), r.obj()["tokens"], 0)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/queries?limit=5", jwt, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/audit?limit=5", jwt, "").status)

	r = call(t, h, "DELETE", "/api/admin/tokens/"+id, jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	_, err = svc.Tokens().Authenticate(t.Context(), plaintext)
	require.ErrorIs(t, err, service.ErrForbidden)

	// The revoked token is listed under the name it was called, under `name`.
	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	kept := map[string]any{}
	for _, item := range r.obj()["tokens"].([]any) {
		if m := item.(map[string]any); m["id"] == id {
			kept = m
		}
	}
	assert.Equal(t, "agent", kept[keyName], "the name it was called")
	assert.Equal(t, "agent", kept["called"])
	assert.Contains(t, kept, "revoked_at")
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","scopes":["read"]}`)
	assert.Equal(t, http.StatusCreated, r.status, "a name is free again once its token is revoked: %s", r.raw)

	r = call(t, h, "DELETE", "/api/admin/bundles/ops", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, http.StatusNotFound, call(t, h, "DELETE", "/api/admin/bundles/ops", jwt, "").status)
}

// An admin token restricted to one bundle sees that bundle only: its
// concepts yes, the whole-installation routes (statistics, logs,
// tokens, the users, bundle creation) and the other bundle no.
func TestAdminTokenBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{slugOps, slugBeta} {
		r := call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":%q}`, slug, slug))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	r := call(t, h, methodGET, "/api/admin/bundles", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.body.([]any)
	require.Len(t, list, 1, "only the token's bundle is listed")
	assert.Equal(t, slugOps, list[0].(map[string]any)["slug"])

	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/concepts", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/concepts", restricted, "").status, "a foreign bundle reads as not found")
	// The same rule on a write: a foreign bundle is not found, like an unknown one; its own is open.
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks", restricted, `{"path":"tasks/x","title":"t","body":"b"}`).status)
	assert.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks", restricted, `{"path":"tasks/x","title":"t","body":"b"}`).status, "its own bundle it may write")
	assert.Equal(t, http.StatusNotFound, call(t, h, "DELETE", "/api/admin/bundles/beta", restricted, "").status, "a foreign bundle is not deleted: not found")
	assert.Equal(t, http.StatusNotFound, call(t, h, "DELETE", "/api/admin/bundles/ghost", restricted, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, "DELETE", "/api/admin/bundles/ops", restricted, "").status, "its own bundle it may delete")

	for _, path := range []string{"stats", "status", "usage", "queries", "audit", "tokens", "users"} {
		assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/"+path, restricted, "").status, path)
	}
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, "/api/admin/bundles", restricted, `{"slug":"x"}`).status)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodPOST, "/api/admin/tokens", restricted, `{"name":"x"}`).status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/stats", admin, "").status, "the unrestricted admin sees everything")

	// A line of the console holds the restriction as every line does: the base the token is given reaches the
	// handler, another is 404 as an unknown one — for the admin token restricted to the base, and for a token of
	// the line's own scope restricted likewise. A token without the line's scope is refused by the gate, naming
	// it, before any base is looked at.
	// A base of its own for the three tokens: ops above was deleted, and a token's restriction is to the bundle's id.
	const con = "con"
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"`+con+`"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles/"+con+"/tasks", admin, `{"path":"tasks/first","title":"First"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles/"+con+"/tasks", admin, `{"path":"tasks/second","title":"Second"}`).status)
	adm, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, base := range []string{con, slugBeta} {
		_, _, err := svc.PutConcept(t.Context(), adm, base, "howto/x", "---\ntype: How-to\n---\nzephyr\n")
		require.NoError(t, err)
	}
	conAdmin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "con-admin", []string{store.ScopeAdmin}, []string{con})
	require.NoError(t, err)
	opsRead, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "con-read", []string{store.ScopeRead}, []string{con})
	require.NoError(t, err)
	opsWrite, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "con-write", []string{store.ScopeWrite}, []string{con})
	require.NoError(t, err)
	type onBase struct{ own, other, unknown int }
	board := func(tok, slug string) int {
		return call(t, h, methodGET, "/api/admin/bundles/"+slug+"/tasks/board", tok, "").status
	}
	move := func(tok, slug, task string) int {
		return call(t, h, methodPOST, "/api/admin/bundles/"+slug+"/tasks/move", tok, `{"path":"`+task+`","to":"in_progress"}`).status
	}
	good, hidden, gated := http.StatusOK, http.StatusNotFound, http.StatusForbidden
	for name, c := range map[string]struct {
		token               string
		board, move         onBase // the board is behind read, the move behind write
		boardN, moveN, task string // the scope a refusal names on each, and the task the token moves
	}{
		"the admin scope": {conAdmin, onBase{good, hidden, hidden}, onBase{good, hidden, hidden}, "", "", "tasks/first"},
		"read":            {opsRead, onBase{good, hidden, hidden}, onBase{gated, gated, gated}, "", "write", "tasks/first"},
		"write":           {opsWrite, onBase{gated, gated, gated}, onBase{good, hidden, hidden}, "read", "", "tasks/second"},
	} {
		for slug, want := range map[string]int{con: c.board.own, slugBeta: c.board.other, "ghost": c.board.unknown} {
			assert.Equal(t, want, board(c.token, slug), "%s: the board of %s", name, slug)
		}
		for slug, want := range map[string]int{con: c.move.own, slugBeta: c.move.other, "ghost": c.move.unknown} {
			assert.Equal(t, want, move(c.token, slug, c.task), "%s: the move of %s", name, slug)
		}
		if c.boardN != "" {
			assert.Contains(t, call(t, h, methodGET, "/api/admin/bundles/"+con+"/tasks/board", c.token, "").obj()["detail"], `"`+c.boardN+`"`, name)
		}
		if c.moveN != "" {
			assert.Contains(t, call(t, h, methodPOST, "/api/admin/bundles/"+con+"/tasks/move", c.token, `{"path":"`+c.task+`","to":"in_progress"}`).obj()["detail"], `"`+c.moveN+`"`, name)
		}
	}
	// The search and the pulse name no base: they answer over the base the token is given, and a concept worded
	// alike in another base is no hit of the token's.
	r = call(t, h, methodGET, "/api/admin/search?q=zephyr", conAdmin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	require.NotEmpty(t, hitPaths(r.obj()["hits"]), "the concept of the token's bundle is a hit")
	for _, path := range hitPaths(r.obj()["hits"]) {
		assert.True(t, strings.HasPrefix(path, con+"/"), "a hit outside the token's bundle: %s", path)
	}
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/pulse", conAdmin, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/pulse", opsRead, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/pulse", opsWrite, "").status, "write is not read")
}

// A token's webhook is the whole installation's, as the tokens are: PUT /api/admin/tokens/{id}/webhook
// refuses an admin token restricted to one base before the body is read — on a token of another base, on one
// of its own and on an id that is no token's, so it learns none — and nothing changes: each webhook stands
// as the administrator set it, and no answer carries a secret.
func TestAdminTokenWebhookBundleRestriction(t *testing.T) {
	st := teststore.Store(t)
	svc, h, admin := adminOver(t, st)
	for _, slug := range []string{slugOps, slugBeta} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug)).status)
	}
	const address, elsewhere = "https://93.184.216.34/incoming", "https://93.184.216.34/elsewhere"

	// A token of another base and one of the caller's own, each given a webhook by the administrator: the
	// secret is shown the once, to the administrator alone.
	type hooked struct{ id, secret string }
	mint := func(name, slug string) hooked {
		r := call(t, h, methodPOST, "/api/admin/tokens", admin, `{"name":"`+name+`","scopes":["read"],"bundles":["`+slug+`"],"webhook":"`+address+`"}`)
		require.Equal(t, http.StatusCreated, r.status, r.raw)
		id, hasID := r.obj()["id"].(string)
		secret, hasSecret := r.obj()["webhook_secret"].(string)
		require.True(t, hasID && hasSecret, r.raw)
		require.True(t, webhookSecretForm.MatchString(secret), "the secret is shown the once, in its form")
		return hooked{id, secret}
	}
	foreign, own := mint("foreign", slugBeta), mint("own", slugOps)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	path := func(id string) string { return "/api/admin/tokens/" + id + "/webhook" }
	for _, c := range []struct {
		name, id, body string
	}{
		{"set on a token of another base", foreign.id, `{"url":"` + elsewhere + `"}`},
		{"clear a token of another base", foreign.id, `{}`},
		{"set on a token of its own base", own.id, `{"url":"` + elsewhere + `"}`},
		{"clear a token of its own base", own.id, `{}`},
		{"an id that is no token's", "no-such-id", `{"url":"` + elsewhere + `"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := call(t, h, "PUT", path(c.id), restricted, c.body)
			assert.Equal(t, http.StatusForbidden, r.status, r.raw)
			assert.Len(t, r.obj(), 1, "the refusal alone, no view of a token: %s", r.raw)
			assert.NotContains(t, r.raw, "webhook_secret", "no answer carries a secret")
			assert.NotContains(t, r.raw, foreign.secret)
			assert.NotContains(t, r.raw, own.secret)
		})
	}

	// Nothing changed: each webhook stands as the administrator set it.
	for _, tok := range []hooked{foreign, own} {
		row, err := st.GetToken(t.Context(), tok.id)
		require.NoError(t, err)
		assert.Equal(t, address, row.WebhookURL, "the address of %s stands", tok.id)
		assert.Equal(t, tok.secret, row.WebhookSecret, "the secret of %s stands", tok.id)
	}

	// The administrator's own token goes through: the door refuses the restriction alone.
	r := call(t, h, "PUT", path(foreign.id), admin, `{"url":"`+address+`"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.NotEqual(t, foreign.secret, r.obj()["webhook_secret"], "a new secret at the change")
}

// TestAdminForeignBundleIsUnknown walks every line of the admin API that takes a bundle's slug. A
// token restricted to another bundle gets 404 on each, a read and a write alike, with the body the
// same route answers a slug that does not exist: the token learns no slug it was not given. Its own
// bundle reaches the handlers, and a read-only token gets the scope's 403 — except on a line of the
// console behind read, which it reaches.
func TestAdminForeignBundleIsUnknown(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{slugOps, slugBeta} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug)).status)
	}
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, `{"path":"tasks/first","title":"First"}`).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	adminPath := func(pattern, slug string) string {
		return prefix + strings.NewReplacer("{slug}", slug, "{path...}", "howto/x", "{n}", "1").Replace(pattern)
	}
	walked := map[string]bool{}
	for _, rt := range (&Handler{}).routes() {
		if !rt.admin || !strings.Contains(rt.pattern, "{slug}") {
			continue
		}
		name := rt.method + " " + rt.pattern
		walked[name] = true
		r := call(t, h, rt.method, adminPath(rt.pattern, slugBeta)+v1Query(rt.pattern), restricted, v1Body(rt))
		unknown := call(t, h, rt.method, adminPath(rt.pattern, "ghost")+v1Query(rt.pattern), restricted, v1Body(rt))
		assert.Equal(t, http.StatusNotFound, r.status, "%s of a foreign bundle: %s", name, r.raw)
		assert.Equal(t, http.StatusNotFound, unknown.status, "%s of an unknown bundle", name)
		assert.Equal(t, unknown.raw, strings.Replace(r.raw, slugBeta, "ghost", 1), "%s: a foreign bundle answers as an unknown one", name)
		assert.NotContains(t, r.raw, "may not access", name)
		// A line of the console behind read reaches a read-only token; any other line is behind more, and the
		// token gets the scope's 403.
		ro := call(t, h, rt.method, adminPath(rt.pattern, slugBeta)+v1Query(rt.pattern), reader, v1Body(rt))
		if rt.bearerScope() == store.ScopeRead {
			assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, ro.status, "%s: behind read, a read-only token is answered", name)
		} else {
			assert.Equal(t, http.StatusForbidden, ro.status, "%s: a read-only token gets the scope's 403", name)
		}
	}
	for _, name := range []string{
		"PUT /bundles/{slug}/concepts/{path...}", "DELETE /bundles/{slug}", "POST /bundles/{slug}/lint/fix", "POST /bundles/{slug}/import",
		"GET /bundles/{slug}/export",
		"POST /bundles/{slug}/tasks", "POST /bundles/{slug}/tasks/claim", "POST /bundles/{slug}/tasks/claim-next",
		"POST /bundles/{slug}/tasks/renew", "POST /bundles/{slug}/tasks/complete", "POST /bundles/{slug}/tasks/fail",
		"POST /bundles/{slug}/tasks/release", "POST /bundles/{slug}/tasks/cancel", "POST /bundles/{slug}/tasks/reopen", "POST /bundles/{slug}/tasks/receipt",
		"POST /bundles/{slug}/tasks/reorder", "POST /bundles/{slug}/tasks/notes", "POST /bundles/{slug}/tasks/edit",
		"POST /bundles/{slug}/tasks/move", "POST /bundles/{slug}/restore/{path...}",
	} {
		assert.True(t, walked[name], "%s was walked", name)
	}

	// The writes the admin API alone has: its own bundle reaches them.
	base := prefix + "/bundles/ops/tasks"
	assert.Equal(t, http.StatusOK, call(t, h, methodPOST, base+"/edit", restricted, `{"path":"tasks/first","title":"Renamed"}`).status, "the card's editor")
	assert.Equal(t, http.StatusOK, call(t, h, methodPOST, base+"/reorder", restricted, `{"path":"tasks/first","rank":1}`).status, "the reorder")
	assert.Equal(t, http.StatusOK, call(t, h, methodPOST, base+"/move", restricted, `{"path":"tasks/first","to":"in_progress"}`).status, "a move")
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

// stubReranker stands in for a cross-encoder: every text scores by its place,
// the first highest; fail makes it answer an error.
type stubReranker struct{ fail bool }

func (s *stubReranker) Name() string { return "stub-reranker" }

func (s *stubReranker) Rerank(_ context.Context, _ string, texts []string) ([]rerank.Score, error) {
	if s.fail {
		return nil, errors.New("stub is down")
	}
	out := make([]rerank.Score, len(texts))
	for i := range texts {
		out[i] = rerank.Score{Index: i, Value: float32(len(texts)-i) / 10}
	}
	return out, nil
}

// The playground's route: a leg may be named, the reranker left out, and the answer says what placed
// each hit, the score before the reranker and how long the search took; the token's bundle restriction
// holds on a named leg as on the server's choice. No log line carries the query, not even the warning
// of a reranker that failed, which names the error alone.
func TestAdminSearchPlayground(t *testing.T) {
	var logs bytes.Buffer
	rr := &stubReranker{}
	svc := service.New(teststore.Store(t), embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(&logs, nil)), service.Config{Reranker: rr, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	handler := NewHandler(svc)
	h := http.NewServeMux()
	handler.Register(h)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, c := range []struct{ slug, path, body string }{
		{slugOps, pathDeploy, "Деплой canary first"},
		{slugBeta, pathDeploy, "canary in beta too"},
		{slugOps, "howto/rollback", "Rollback only"},
	} {
		_, _, err := svc.PutConcept(t.Context(), tok, c.slug, c.path, "---\ntype: How-to\n---\n"+c.body+"\n")
		require.NoError(t, err)
	}
	// A restricted token names bundles that exist.
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-only", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	hits := func(res map[string]any) []map[string]any {
		list, _ := res["hits"].([]any)
		out := make([]map[string]any, 0, len(list))
		for _, h := range list {
			m, _ := h.(map[string]any)
			out = append(out, m)
		}
		return out
	}
	search := func(query string) map[string]any {
		r := call(t, h, methodGET, "/api/admin/search?q=canary"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		res := r.obj()
		assert.GreaterOrEqual(t, res["latency_ms"], float64(0), "every answer says how long it took")
		return res
	}

	// The server's choice: the hybrid, then the reranker — each hit keeps
	// the fused score beside the reranker's.
	res := search("")
	assert.Equal(t, "hybrid+rerank", res["mode"], "the fake provider answers and the reranker ranks the fused order")
	assert.Equal(t, "stub-reranker", res["reranker"])
	assert.Empty(t, res["fallback_reason"], "a chosen leg is not a fallback")
	require.NotEmpty(t, hits(res))
	for _, hit := range hits(res) {
		assert.Contains(t, []any{"vector", "word"}, hit["source"], "the hit names the leg that placed it")
		assert.Contains(t, hit, "search_score", "the fused score stays beside the reranker's")
		assert.NotContains(t, hit, "embedding", "never a vector in the answer")
		if hit["source"] == "vector" {
			assert.Equal(t, "fake", hit["embedding_model"], "the hit names the model that made its vector")
			assert.Equal(t, false, hit["pending"], "a vector leg ranks the configured model's chunks alone")
		}
	}

	// Rerank off: the fused order as the legs made it, and no second score.
	res = search("&rerank=off")
	assert.Equal(t, "hybrid", res["mode"])
	for _, hit := range hits(res) {
		assert.Contains(t, []any{"vector", "word"}, hit["source"])
		assert.NotContains(t, hit, "search_score")
	}

	// The hybrid, named: the same answer the default gives.
	res = search("&mode=hybrid&rerank=off")
	assert.Equal(t, "hybrid", res["mode"])

	// The word leg, named: BM25's answer with no vector built, and no
	// fallback reason — the caller asked for it. With the reranker on it is
	// reranked like the vector leg, and keeps its BM25 score beside.
	res = search("&mode=word")
	assert.Equal(t, "fts+rerank", res["mode"])
	assert.NotContains(t, res, "fallback_reason")
	require.NotEmpty(t, hits(res))
	for _, hit := range hits(res) {
		assert.Equal(t, "word", hit["source"])
		assert.Contains(t, hit, "search_score", "the BM25 score stays beside the reranker's")
	}
	res = search("&mode=word&rerank=off")
	assert.Equal(t, "fts", res["mode"])

	// The restriction holds on a named leg that resolves no bundle.
	res = search("&mode=word&rerank=off")
	assert.Equal(t, "fts", res["mode"])
	_ = res
	r := call(t, h, methodGET, "/api/admin/search?q=canary&mode=word", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	require.NotEmpty(t, hits(r.obj()))
	for _, hit := range hits(r.obj()) {
		assert.Equal(t, slugOps, hit["bundle"], "a restricted token sees its bundles alone")
	}

	// What the route refuses: a leg that is not one, a rerank that is not
	// on or off.
	for _, query := range []string{"&mode=nope", "&rerank=maybe", "&stale=maybe", "&created_after=yesterday", "&created_before=", "&updated_after=yesterday", "&updated_before="} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/search?q=canary"+query, admin, "").status, query)
	}

	// A reranker that fails leaves the vector's order and says why.
	rr.fail = true
	res = search("&mode=vector")
	assert.Equal(t, "vector", res["mode"])
	assert.Equal(t, "reranker failed: rerank stub-reranker: stub is down", res["fallback_reason"])

	// The console reads whether the server has a reranker from /status.
	r = call(t, h, methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "stub-reranker", r.obj()["reranker"])

	assert.Contains(t, logs.String(), "stub is down", "the reranker's failure is logged")
	assert.NotContains(t, logs.String(), "canary", "the query never reaches a log line")
}

// /status says a reranker's switch per mode beside its name, and neither when no reranker is
// configured; the route's rerank chooses for one search over the switch of the mode that answers.
func TestAdminSearchRerankSwitches(t *testing.T) {
	st := teststore.Store(t)
	fake := embedtest.NewFake(store.VectorDim)
	off := service.New(st, fake, slog.New(slog.DiscardHandler), service.Config{Reranker: &stubReranker{}})
	admin, _, err := off.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := off.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, _, err = off.PutConcept(t.Context(), tok, slugOps, pathDeploy, "---\ntype: How-to\n---\nДеплой canary first\n")
	require.NoError(t, err)
	// Two concepts, both found: the reranker is asked only when a leg answers more than one hit.
	_, _, err = off.PutConcept(t.Context(), tok, slugOps, pathRollback, "---\ntype: How-to\n---\nCanary rollback second\n")
	require.NoError(t, err)
	words := service.New(st, fake, slog.New(slog.DiscardHandler), service.Config{Reranker: &stubReranker{}, RerankWords: true})
	plain := service.New(st, fake, slog.New(slog.DiscardHandler), service.Config{})

	status := func(svc *service.Service) map[string]any {
		h := http.NewServeMux()
		NewHandler(svc).Register(h)
		r := call(t, h, methodGET, "/api/admin/status", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r.obj()
	}
	assert.Equal(t, map[string]any{"words": false, "vector": false}, status(off)["rerank"], "both switches off")
	assert.Equal(t, map[string]any{"words": true, "vector": false}, status(words)["rerank"], "on for the words, off for the vectors")
	none := status(plain)
	assert.NotContains(t, none, "rerank", "no reranker configured: no switch is answered")
	assert.NotContains(t, none, "reranker")

	h := http.NewServeMux()
	NewHandler(words).Register(h)
	search := func(query string) map[string]any {
		r := call(t, h, methodGET, "/api/admin/search?q=canary"+query, admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return r.obj()
	}
	res := search("")
	assert.Equal(t, "hybrid", res["mode"], "absent: the vector switch leaves the reranker out")
	assert.NotContains(t, res, "reranker")
	assert.Equal(t, "hybrid+rerank", search("&rerank=on")["mode"], "on asks for it over the switch")
	assert.Equal(t, "fts+rerank", search("&mode=word")["mode"], "absent: the word switch lets it run")
	assert.Equal(t, "fts", search("&mode=word&rerank=off")["mode"], "off leaves it out over the switch")
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/search?q=canary&rerank=maybe", admin, "").status)
}

// /status names the installation's tool groups as CAPSA_TOOLS leaves them — the three on by default, the
// list's own, core alone — in the order the README documents them, which is not the parsed list's.
func TestAdminStatusNamesTheToolGroups(t *testing.T) {
	st := teststore.Store(t)
	plain := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	admin, _, err := plain.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	for _, c := range []struct{ variable, want string }{
		{"", "memory,tasks,lint"},
		{"memory", "memory"},
		{"core", "core"},
		{"tasks,literal", "memory,tasks,literal"},
	} {
		groups, err := plugin.ParseGroups(c.variable)
		require.NoError(t, err)
		svc := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{Tools: groups})
		h := http.NewServeMux()
		NewHandler(svc).Register(h)
		r := call(t, h, methodGET, "/api/admin/status", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		listed, _ := r.obj()["tools"].([]any)
		names := make([]string, 0, len(listed))
		for _, name := range listed {
			names = append(names, name.(string))
		}
		assert.Equal(t, strings.Split(c.want, ","), names, "CAPSA_TOOLS=%q", c.variable)
	}
}

// The search preview answers what memory_search answers, with the admin token
// as the caller: full-text here (no provider in this test), logged in the
// query log, and held to the token's bundle restriction whether or not the
// request names a bundle.
func TestAdminSearchPreview(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for slug, body := range map[string]string{slugOps: "Деплой canary first", slugBeta: "canary in beta too"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, pathDeploy, "---\ntype: How-to\n---\n"+body+"\n")
		require.NoError(t, err)
	}
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, "howto/rollback", "---\ntype: How-to\n---\nRollback only\n")
	require.NoError(t, err)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)

	for _, c := range []struct {
		name, path, token string
		status            int
	}{
		{"no token", "/api/admin/search?q=canary", "", http.StatusUnauthorized},
		{"a write token", "/api/admin/search?q=canary", writer, http.StatusForbidden},
		{"empty query", "/api/admin/search?q=&bundle=ops", admin, http.StatusBadRequest},
		{detailUnknownBundle, "/api/admin/search?q=canary&bundle=ghost", admin, http.StatusNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := call(t, h, methodGET, c.path, c.token, "")
			assert.Equal(t, c.status, r.status, r.raw)
		})
	}

	// A read token reaches the console's search, as it reaches /api/v1's: the playground is behind read.
	r := call(t, h, methodGET, "/api/admin/search?q=canary", reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.ElementsMatch(t, []string{opsDeployPath, "beta/howto/deploy"}, hitPaths(r.obj()["hits"]), "every bundle: the token is unrestricted")

	r = call(t, h, methodGET, "/api/admin/search?q=canary&bundle=ops", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	res := r.obj()
	assert.Equal(t, "fts", res["mode"], "no provider: the full-text index answers")
	assert.Equal(t, []string{opsDeployPath}, hitPaths(res["hits"]))
	assert.Equal(t, "no embedding provider configured", res["fallback_reason"])

	r = call(t, h, methodGET, "/api/admin/search?q=canary", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.ElementsMatch(t, []string{opsDeployPath, "beta/howto/deploy"}, hitPaths(r.obj()["hits"]), "every bundle when none is named")

	r = call(t, h, methodGET, "/api/admin/search?q=canary&limit=999", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.LessOrEqual(t, len(r.obj()["hits"].([]any)), 50, "the service's maximum holds")

	// The preview is a search: the query log records it like any other, under
	// the one tool name the service gives a search.
	r = call(t, h, methodGET, "/api/admin/queries?limit=10", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	logged, _ := r.obj()["queries"].([]any)
	assert.Len(t, logged, 4, "the administrator's three and the read token's: a search by any caller is logged")
	for _, q := range logged {
		assert.Equal(t, "memory_search", q.(map[string]any)["tool"])
	}

	// A restricted admin token searches its bundles only.
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	r = call(t, h, methodGET, "/api/admin/search?q=canary", restricted, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{opsDeployPath}, hitPaths(r.obj()["hits"]), "no bundle named: still only its own")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/search?q=canary&bundle=ops", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/search?q=canary&bundle=beta", restricted, "").status, "a foreign bundle reads as not found")
}

// The editor's write: a whole file into an existing bundle, versioned the way
// memory_store versions it, with a stale editor refused through expected_version.
func TestAdminPutConcept(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	path := "/api/admin/bundles/ops/concepts/howto/deploy"
	first := "---\ntype: How-to\n---\nДеплой canary\n"
	second := "---\ntype: How-to\ntitle: Deploy\n---\nДеплой canary first\n"

	r = call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q}`, first))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["version"], 0)
	assert.Equal(t, true, r.obj()["created"], "a new path creates the concept")

	r = call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q}`, first))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["version"], 0, "unchanged content is a no-op")
	assert.Equal(t, false, r.obj()["created"])

	r = call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q,"expected_version":1}`, second))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(2), r.obj()["version"], 0, "a changed file is a new version")

	for _, c := range []struct {
		name, path, body, detail string
		status                   int
	}{
		{"stale editor", path, fmt.Sprintf(`{"content":%q,"expected_version":1}`, second+"\n"), "is at version 2", http.StatusConflict},
		{"expected a new concept", path, fmt.Sprintf(`{"content":%q,"expected_version":0}`, second), "exists, at version 2", http.StatusConflict},
		{"expected an existing concept", "/api/admin/bundles/ops/concepts/howto/missing", fmt.Sprintf(`{"content":%q,"expected_version":1}`, second), "does not exist", http.StatusNotFound},
		{"not a concept", path, `{"content":"no frontmatter here"}`, "", http.StatusBadRequest},
		{"reserved path", "/api/admin/bundles/ops/concepts/index", fmt.Sprintf(`{"content":%q}`, second), "", http.StatusBadRequest},
		{"a task's addressee with an upper-case letter", "/api/admin/bundles/ops/concepts/tasks/assigned", `{"content":"---\ntype: Task\nstatus: open\nx-capsa-assign: Ada\n---\ndo it\n"}`, "addressee", http.StatusBadRequest},
		{"a task's addressee as a list", "/api/admin/bundles/ops/concepts/tasks/assigned", `{"content":"---\ntype: Task\nstatus: open\nx-capsa-assign: [alice, bob]\n---\ndo it\n"}`, "addressee", http.StatusBadRequest},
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
	r = call(t, h, methodGET, path, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(2), r.obj()["version"], 0, "a refused write changed nothing")
	// A task whose addressee is not one login as the accounts are named is an invalid request, and nothing is stored.
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ops/concepts/tasks/assigned", admin, "").status, "the refused task is not stored")

	r = call(t, h, "PUT", "/api/admin/bundles/ghost/concepts/howto/x", admin, fmt.Sprintf(`{"content":%q}`, second))
	assert.Equal(t, http.StatusNotFound, r.status, "an unknown bundle is not created by a write")
	r = call(t, h, methodGET, "/api/admin/bundles", admin, "")
	list, _ := r.body.([]any)
	assert.Len(t, list, 1, "still only ops")

	r = call(t, h, "PUT", "/api/admin/bundles/ops/concepts/howto/fresh", admin, fmt.Sprintf(`{"content":%q,"expected_version":0}`, first))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["version"], 0, "expected_version 0 on a new path creates it")

	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, "PUT", path, reader, fmt.Sprintf(`{"content":%q}`, second)).status)

	// Every write is audited under the admin token's name.
	r = call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var puts int
	for _, e := range r.obj()["audit"].([]any) {
		if m := e.(map[string]any); m["action"] == "concept.put" {
			puts++
			assert.Equal(t, "admin:admin", m["actor"])
		}
	}
	assert.Equal(t, 4, puts, "create, no-op, new version and the new path are each one concept.put")
}

// A bundle-restricted admin token writes to its own bundles only: a foreign
// bundle is not found, 404, like none.
func TestAdminPutConceptBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{slugOps, slugBeta} {
		r := call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	body := fmt.Sprintf(`{"content":%q}`, "---\ntype: How-to\n---\nДеплой\n")
	assert.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/howto/deploy", restricted, body).status, "its own bundle")
	assert.Equal(t, http.StatusNotFound, call(t, h, "PUT", "/api/admin/bundles/beta/concepts/howto/deploy", restricted, body).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "PUT", "/api/admin/bundles/ghost/concepts/howto/deploy", restricted, body).status)
	r := call(t, h, methodGET, "/api/admin/bundles/beta/concepts", admin, "")
	assert.Empty(t, r.obj()["concepts"], "the refused write stored nothing")
}

// preReadDoor is the store as a write's own pre-read meets another request's write: the read of one
// concept as it stands under its path (StoredConceptOf on store.Store — the pre-read a write makes
// by itself, before its one request) runs a step of the test's own once the row is read, and answers
// that row. Every other request goes to the store itself, so the step's own write lands whole.
type preReadDoor struct {
	store.Store
	path string
	step func()
}

func (d *preReadDoor) StoredConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	c, err := d.Store.StoredConceptOf(ctx, b, path)
	if err == nil && path == d.path && d.step != nil {
		step := d.step
		d.step = nil
		step()
	}
	return c, err
}

// The editor's write is not written over a write that landed after the editor read its version:
// expected_version is the write's own condition — the service's, as on every door — so the store
// refuses a PUT whose concept moved on under it (409, naming the two versions), and the later write
// stands.
func TestAPutsExpectedVersionIsTheWritesCondition(t *testing.T) {
	door := &preReadDoor{Store: teststore.Store(t), path: "howto/deploy"}
	svc, h, admin := adminOver(t, door)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	path := "/api/admin/bundles/ops/concepts/howto/deploy"
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", path, admin, `{"content":"---\ntype: How-to\n---\nДеплой\n"}`).status)
	agent, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "agent", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	writer, err := svc.Tokens().Authenticate(t.Context(), agent)
	require.NoError(t, err)

	// The other hand: an agent's write of the concept lands once the PUT has read the concept for its
	// own write — the version the editor opened was the stored one until then.
	const edited = "---\ntype: How-to\n---\nДеплой\nAn agent's line.\n"
	door.step = func() {
		_, _, err := svc.PutConcept(t.Context(), writer, slugOps, "howto/deploy", edited)
		require.NoError(t, err)
	}
	r := call(t, h, "PUT", path, admin, `{"content":"---\ntype: How-to\n---\nДеплой\nThe editor's line.\n","expected_version":1}`)
	assert.Equal(t, http.StatusConflict, r.status, "the write met the concept at another version: %s", r.raw)
	assert.Contains(t, r.obj()["detail"], "is at version 2, not 1", "the refusal names the two versions")
	assert.Nil(t, door.step, "the step ran once")

	r = call(t, h, methodGET, path, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, edited, r.obj()["content"], "the agent's text stands")
	assert.InDelta(t, float64(2), r.obj()["version"], 0, "and no version was written over it")
}

// expected_version on a PUT is the service's one rule, the write carrying it, as on memory_store and
// on the edit: a negative version is 400; a version that moved is 409, and 0 over a path where a
// concept stands — in the trash too — is the store's refusal, which leaves it there; a version named
// for a path where nothing stands is 404, as a concept not there is on every route — the conflict of
// a missing concept is a not-found too (store.VersionConflictError) — and so is the version a concept
// in the trash was deleted at: the trash keeps the version, and the write that names it is refused
// inside the write itself, with other content or the same; 0 on a free path creates (201); absent,
// nothing is checked. The file is judged before the write asks the version: one that is not a
// concept is 400, whatever the version says. An unknown bundle is 404, before the body is read.
func TestAPutsExpectedVersionMeansWhatItMeansOnEveryDoor(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	const base = "/api/admin/bundles/ops/concepts/howto/"
	first := "---\ntype: How-to\n---\nДеплой\n"
	second := "---\ntype: How-to\ntitle: Deploy\n---\nДеплой canary first\n"
	third := "---\ntype: How-to\ntitle: Deploy\n---\nДеплой canary first\n\nAnd a line.\n"
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", base+"deploy", admin, fmt.Sprintf(`{"content":%q,"expected_version":0}`, first)).status)
	require.Equal(t, http.StatusOK, call(t, h, "PUT", base+"deploy", admin, fmt.Sprintf(`{"content":%q,"expected_version":1}`, second)).status)
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", base+"gone", admin, fmt.Sprintf(`{"content":%q}`, first)).status)
	require.Equal(t, http.StatusNoContent, call(t, h, "DELETE", base+"gone", admin, "").status, "a concept in the trash")

	for _, c := range []struct {
		name, path, body, detail string
		status                   int
	}{
		{"a negative version", base + "deploy", fmt.Sprintf(`{"content":%q,"expected_version":-1}`, third), "invalid expected_version", http.StatusBadRequest},
		{"a version that moved", base + "deploy", fmt.Sprintf(`{"content":%q,"expected_version":1}`, third), "is at version 2, not 1", http.StatusConflict},
		{"0 over a concept that is there", base + "deploy", fmt.Sprintf(`{"content":%q,"expected_version":0}`, third), "exists, at version 2", http.StatusConflict},
		{"0 over a concept in the trash", base + "gone", fmt.Sprintf(`{"content":%q,"expected_version":0}`, third), "exists, at version 1", http.StatusConflict},
		{"the version a concept in the trash was deleted at, with other content", base + "gone", fmt.Sprintf(`{"content":%q,"expected_version":1}`, third), "does not exist", http.StatusNotFound},
		{"the version a concept in the trash was deleted at, with its own content", base + "gone", fmt.Sprintf(`{"content":%q,"expected_version":1}`, first), "does not exist", http.StatusNotFound},
		{"a version named for a path where nothing stands", base + "missing", fmt.Sprintf(`{"content":%q,"expected_version":1}`, third), "does not exist", http.StatusNotFound},
		{"a file that is not a concept, whatever the version", base + "deploy", `{"content":"no frontmatter here","expected_version":7}`, "", http.StatusBadRequest},
		{"an unknown bundle", "/api/admin/bundles/ghost/concepts/howto/x", fmt.Sprintf(`{"content":%q,"expected_version":0}`, third), "", http.StatusNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := call(t, h, "PUT", c.path, admin, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
			if c.detail != "" {
				assert.Contains(t, r.obj()["detail"], c.detail)
			}
		})
	}
	r := call(t, h, methodGET, base+"deploy", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, second, r.obj()["content"], "a refused write changed nothing")
	assert.InDelta(t, float64(2), r.obj()["version"], 0)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, base+"gone", admin, "").status, "the concept in the trash stays there: 0 creates only, and a named version brings nothing back")

	r = call(t, h, "PUT", base+"fresh", admin, fmt.Sprintf(`{"content":%q,"expected_version":0}`, first))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, true, r.obj()["created"], "0 on a free path creates it")
	r = call(t, h, "PUT", base+"deploy", admin, fmt.Sprintf(`{"content":%q}`, third))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(3), r.obj()["version"], 0, "absent is no check")
}

// The trash keeps the version a concept was deleted at, and a concept in the trash answers as an unknown one on
// every read: a PUT that names that version is refused as over a concept that is not there — 404, with other
// content or the concept's own — and nothing brings it back. The write itself judges it, where a delete that lands
// after any read is seen too. A version that differs answers as it does for a live concept (409, naming the two
// versions), and a PUT with no expected_version makes the concept live: the way back besides the restore.
func TestAPutsNamedVersionNeverRestoresADeletedConcept(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	const base = "/api/admin/bundles/ops/concepts/howto/"
	own := "---\ntype: How-to\n---\nДеплой\n"
	other := "---\ntype: How-to\ntitle: Deploy\n---\nДеплой canary first\n"
	for _, c := range []struct {
		file, name, body, detail string
		status                   int
		live                     bool
	}{
		{"a", "the version it was deleted at, other content", fmt.Sprintf(`{"content":%q,"expected_version":1}`, other), "does not exist", http.StatusNotFound, false},
		{"b", "the version it was deleted at, its own content", fmt.Sprintf(`{"content":%q,"expected_version":1}`, own), "does not exist", http.StatusNotFound, false},
		{"c", "a version that differs", fmt.Sprintf(`{"content":%q,"expected_version":2}`, other), "is at version 1, not 2", http.StatusConflict, false},
		{"d", "no expected_version", fmt.Sprintf(`{"content":%q}`, other), "", http.StatusOK, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := base + c.file
			require.Equal(t, http.StatusCreated, call(t, h, "PUT", path, admin, fmt.Sprintf(`{"content":%q}`, own)).status, "made, version 1")
			require.Equal(t, http.StatusNoContent, call(t, h, "DELETE", path, admin, "").status, "in the trash")

			r := call(t, h, "PUT", path, admin, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
			if c.detail != "" {
				assert.Contains(t, r.obj()["detail"], c.detail)
			}
			r = call(t, h, methodGET, path, admin, "")
			if c.live {
				require.Equal(t, http.StatusOK, r.status, r.raw)
				assert.Equal(t, other, r.obj()["content"], "live again, with the PUT's content")
				assert.InDelta(t, float64(2), r.obj()["version"], 0)
				return
			}
			assert.Equal(t, http.StatusNotFound, r.status, "it answers as an unknown one")
			trash := call(t, h, methodGET, "/api/admin/bundles/ops/trash", admin, "")
			require.Equal(t, http.StatusOK, trash.status, trash.raw)
			assert.Contains(t, pathsOf(trash.obj()["concepts"]), "howto/"+c.file, "still in the trash")
		})
	}
}

// The status route is what the console's first screen reads: is vector search available, and how
// many chunks carry a stale vector.
func TestAdminStatus(t *testing.T) {
	svc, h, admin := adminAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, pathDeploy, "---\ntype: How-to\n---\nДеплой\n")
	require.NoError(t, err)

	r := call(t, h, methodGET, "/api/admin/status", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, false, r.obj()["embeddings"], "no provider configured")
	assert.InDelta(t, float64(0), r.obj()["stale_embeddings"], 0, "no model configured: no vector is another model's")
	for _, gone := range []string{"key", "encrypted", "sealing", "content_key", "sealed_values", "plaintext_values"} {
		assert.NotContains(t, r.raw, "\""+gone+"\"", "no field of the status speaks of sealing: %s", gone)
	}
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/status", restricted, "").status, "whole-installation data")
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, methodGET, "/api/admin/status", reader, "").status)
}

// The task routes: create, list, claim (the next one and by path), renew,
// complete, fail and release, with the statuses of docs/tasks.md: a
// conflict is 409, a bad task or request 400, a missing one 404.
func TestAdminTasks(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)

	r := call(t, h, methodPOST, urlTasks, admin, `{"title":"First","body":"1. Do it"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, "tasks/first", r.obj()["path"])
	assert.Equal(t, "open", r.obj()["status"])
	assert.InDelta(t, float64(1), r.obj()["version"], 0)
	r = call(t, h, methodPOST, urlTasks, admin, `{"title":"Second","path":"tasks/second","depends_on":["tasks/first"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	for name, c := range map[string]struct {
		path, body, detail string
		status             int
	}{
		"taken path":         {urlTasks, `{"title":"Again","path":"tasks/second"}`, "already exists", http.StatusConflict},
		"unknown dependency": {urlTasks, `{"title":"Bad","depends_on":["tasks/ghost"]}`, "not a task of the bundle", http.StatusNotFound},
		"no title":           {urlTasks, `{"description":"no title"}`, "needs a title", http.StatusBadRequest},
		"malformed body":     {urlTasks, `{"title":`, "", http.StatusUnprocessableEntity},
		detailUnknownBundle:  {"/api/admin/bundles/ghost/tasks", `{"title":"x"}`, detailNotFound, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodPOST, c.path, admin, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
		})
	}

	r = call(t, h, methodGET, urlTasks, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	tasks := r.obj()["tasks"].([]any)
	require.Len(t, tasks, 2)
	assert.Equal(t, "tasks/first", tasks[0].(map[string]any)["path"], "in path order")
	assert.Equal(t, []any{"tasks/first"}, tasks[1].(map[string]any)["blocked_by"])
	assert.Empty(t, r.obj()["next_cursor"])
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks?status=open", admin, "")
	assert.Len(t, r.obj()["tasks"].([]any), 2)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/admin/bundles/ops/tasks?status=pending", admin, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/tasks", admin, "").status)

	// The queue: one ready task, then nothing — task null, not an error.
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim-next", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	task := r.obj()["task"].(map[string]any)
	assert.Equal(t, "tasks/first", task["path"])
	assert.Equal(t, "admin:admin", task["holder"], "audited and versioned under the admin actor")
	assert.Contains(t, task["lease_expires_at"], "T")
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim-next", admin, `{"prefix":"tasks/second"}`)
	assert.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Nil(t, r.obj()["task"], "task: null")
	assert.Contains(t, r.raw, `"task":null`)

	// A blocked task cannot be claimed (a bad request: nothing to claim
	// yet); a task nobody holds cannot be closed (a conflict).
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"tasks/second"}`)
	assert.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "not ready")
	assert.Equal(t, http.StatusConflict, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/complete", admin, `{"path":"tasks/second"}`).status)
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"tasks/first"}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "in progress, held by admin:admin")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"tasks/ghost"}`).status)

	// Renewal extends the lease under the holder; a fail records the reason.
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/renew", admin, `{"path":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(2), r.obj()["version"], 0, "a renewal writes no version")
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/fail", admin, `{"path":"tasks/first","reason":"the migration lock"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, statusFailed, r.obj()["status"])
	assert.InDelta(t, float64(3), r.obj()["version"], 0)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/concepts/tasks/first", admin, "")
	assert.Contains(t, r.obj()["content"], "## Outcome\n\nthe migration lock")
	// A closed task is not claimed; release of it is a conflict.
	assert.Equal(t, http.StatusConflict, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/release", admin, `{"path":"tasks/first"}`).status)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"tasks/first"}`).status, "a failed task is not open")

	// Cancel and reopen: the failed task is open again by any
	// admin token, an open one is cancelled the same way, a claimed one by
	// the token that holds it alone — another's is 403 — and a cancelled
	// task is out of the queue.
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/reopen", admin, `{"path":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "open", r.obj()["status"])
	assert.InDelta(t, float64(4), r.obj()["version"], 0)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/reopen", admin, `{"path":"tasks/first"}`).status, "an open task is not reopened")
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/cancel", admin, `{"path":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, statusCancelled, r.obj()["status"])
	assert.InDelta(t, float64(5), r.obj()["version"], 0)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/cancel", admin, `{"path":"tasks/first"}`).status, "a cancelled task is not cancelled again")
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/reopen", admin, `{"path":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(6), r.obj()["version"], 0)
	// The holder is another admin token here: the route needs the admin scope.
	rivalKey, rival, err := svc.Tokens().CreateToken(t.Context(), nameTest, "rival", []string{store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), rival, slugOps, "tasks/first", "")
	require.NoError(t, err)
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/cancel", admin, `{"path":"tasks/first"}`)
	assert.Equal(t, http.StatusForbidden, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by another token")
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/cancel", rivalKey, `{"path":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, statusCancelled, r.obj()["status"])
	assert.InDelta(t, float64(8), r.obj()["version"], 0)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"tasks/first"}`).status, "a cancelled task is not claimed")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/cancel", admin, `{"path":"tasks/ghost"}`).status)

	// A concept that is not a task answers 400; a foreign bundle is not found, on a write as on a read.
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/notes/plain", admin, `{"content":"---\ntype: Note\n---\nPlain.\n"}`).status)
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"notes/plain"}`)
	assert.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "not a task: notes/plain")
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/tasks", restricted, "").status, "a foreign bundle reads as not found")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks", restricted, `{"title":"x"}`).status)
	assert.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, restricted, `{"title":"Third"}`).status, "its own bundle it may work")

	// Every write is audited under the admin actor.
	r = call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	var creates int
	for _, e := range r.obj()["audit"].([]any) {
		if m := e.(map[string]any); m["action"] == "task.create" {
			creates++
			assert.True(t, strings.HasPrefix(m["actor"].(string), "admin:"), "under the admin actor: %v", m["actor"])
		}
	}
	assert.Equal(t, 3, creates)
}

// The journal of a task through the admin API: a note is appended under the
// admin actor (201), the page reads newest first with next_before while more
// follow, a lease of another token refuses a note (409), the token's bundle
// restriction holds as on every route, and the audit row names no text.
func TestAdminTaskNotes(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	for _, title := range []string{titleFirst, "Second"} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, fmt.Sprintf(`{"title":%q}`, title)).status)
	}
	long := strings.Repeat("x", store.MaxTaskNoteText+1)

	// Three notes, the newest with the largest id.
	ids := make([]float64, 0, 3)
	for _, text := range []string{"stopped at the first file", "stopped at the second", "stopped at the third file"} {
		r := call(t, h, methodPOST, urlTasksNotes, admin, fmt.Sprintf(`{"path":"tasks/first","text":%q}`, text))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
		assert.Equal(t, slugOps, r.obj()["bundle"])
		assert.Equal(t, "tasks/first", r.obj()["path"])
		note := r.obj()["note"].(map[string]any)
		assert.Greater(t, note["id"].(float64), float64(0))
		assert.Contains(t, note["at"], "T")
		assert.NotContains(t, note, "lease_expires_at", "nobody holds the task: the note renews no lease")
		ids = append(ids, note["id"].(float64))
	}
	assert.Greater(t, ids[1], ids[0])
	assert.Greater(t, ids[2], ids[1])

	// The whole journal: newest first, no cursor.
	r := call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/first", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	notes := r.obj()["notes"].([]any)
	require.Len(t, notes, 3)
	assert.Equal(t, "stopped at the third file", notes[0].(map[string]any)["text"])
	assert.InDelta(t, ids[2], notes[0].(map[string]any)["id"], 0)
	assert.NotContains(t, r.obj(), "next_before", "the journal is read to its first note")

	// A page of two names the page that follows; that page is the last one.
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/first&limit=2", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	page := r.obj()["notes"].([]any)
	require.Len(t, page, 2)
	assert.InDelta(t, ids[2], page[0].(map[string]any)["id"], 0)
	assert.InDelta(t, ids[1], page[1].(map[string]any)["id"], 0)
	assert.InDelta(t, ids[1], r.obj()["next_before"], 0)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/first&limit=2&before="+strconv.FormatInt(int64(ids[1]), 10), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	require.Len(t, r.obj()["notes"].([]any), 1)
	assert.InDelta(t, ids[0], r.obj()["notes"].([]any)[0].(map[string]any)["id"], 0)
	assert.NotContains(t, r.obj(), "next_before")

	// A bare task's journal is an empty list; a bad request is 400, a
	// missing task or bundle 404.
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/second", admin, "")
	assert.JSONEq(t, `{"notes":[]}`, r.raw)
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/notes/plain", admin, `{"content":"---\ntype: Note\n---\nPlain.\n"}`).status)
	for name, c := range map[string]struct {
		method, path, body, detail string
		status                     int
	}{
		"no path in the query": {methodGET, urlTasksNotes, "", "the task's path", http.StatusBadRequest},
		"before is not an id":  {methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/first&before=oldest", "", "a whole number", http.StatusBadRequest},
		detailUnknownTask:      {methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/ghost", "", detailNotFound, http.StatusNotFound},
		caseNoPath:             {methodPOST, urlTasksNotes, `{"text":"x"}`, "the task's path", http.StatusBadRequest},
		"empty text":           {methodPOST, urlTasksNotes, `{"path":"tasks/second","text":"   "}`, "1 to 2000 characters", http.StatusBadRequest},
		"too long a text":      {methodPOST, urlTasksNotes, `{"path":"tasks/second","text":"` + long + `"}`, "1 to 2000 characters", http.StatusBadRequest},
		"not a task":           {methodPOST, urlTasksNotes, `{"path":"notes/plain","text":"x"}`, "not a task: notes/plain", http.StatusBadRequest},
		"unknown task, write":  {methodPOST, urlTasksNotes, `{"path":"tasks/ghost","text":"x"}`, detailNotFound, http.StatusNotFound},
		detailUnknownBundle:    {methodPOST, "/api/admin/bundles/ghost/tasks/notes", `{"path":"tasks/x","text":"x"}`, detailNotFound, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, c.method, c.path, admin, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
		})
	}

	// A worker holds tasks/second: the admin's note is refused, the holder
	// and the end named; the journal is still read.
	workerPlain, worker, err := svc.Tokens().CreateToken(t.Context(), nameTest, "worker", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	claimed, err := svc.ClaimTask(t.Context(), worker, slugOps, "tasks/second", "")
	require.NoError(t, err)
	r = call(t, h, methodPOST, urlTasksNotes, admin, `{"path":"tasks/second","text":"the admin notes too"}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by worker until")
	// The holder's own note renews the live lease, and the answer names its new end.
	r = call(t, h, methodPOST, urlTasksNotes, workerPlain, `{"path":"tasks/second","text":"halfway"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	note := r.obj()["note"].(map[string]any)
	assert.Equal(t, true, note["renewed"])
	until, err := time.Parse(time.RFC3339Nano, note["lease_expires_at"].(string))
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(service.DefaultTaskLease), until, time.Minute, "to now + the lease's length")
	assert.False(t, until.Before(claimed.LeaseExpiresAt))
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/second", admin, "").status)
	// A put through the admin API meets the same lease: 409, not 500.
	r = call(t, h, "PUT", "/api/admin/bundles/ops/concepts/tasks/second", admin, `{"content":"---\ntype: Task\ntitle: Second\n---\n1. Do it\n"}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by worker until")

	// The restriction: a foreign bundle is not found, on a read as on a
	// write; its own bundle it may note.
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/tasks/notes?path=tasks/first", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks/notes", restricted, `{"path":"tasks/x","text":"x"}`).status)
	assert.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasksNotes, restricted, `{"path":"tasks/first","text":"  kept for later  "}`).status)
	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks/notes?path=tasks/first", restricted, "")
	notes = r.obj()["notes"].([]any)
	require.Len(t, notes, 4)
	assert.Equal(t, "kept for later", notes[0].(map[string]any)["text"], "trimmed")

	// Every note is audited under the admin actor, with identifiers only:
	// no note's text is in the feed.
	r = call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	var noted int
	for _, e := range r.obj()["audit"].([]any) {
		if m := e.(map[string]any); m["action"] == store.ActionTaskNote {
			noted++
			assert.True(t, strings.HasPrefix(m["actor"].(string), "admin:"), "under the admin actor: %v", m["actor"])
		}
	}
	assert.Equal(t, 5, noted, "the refused note wrote no row; the holder's own wrote one")
	// The holder's note renewed the lease: its row says so, with the end.
	var renewed bool
	for _, e := range r.obj()["audit"].([]any) {
		if m := e.(map[string]any); m["action"] == store.ActionTaskNote && m["path"] == "tasks/second" {
			detail, _ := m["detail"].(map[string]any)
			renewed = detail["renewed"] == true
			assert.Contains(t, detail, "lease_until")
		}
	}
	assert.True(t, renewed, "the row of the holder's note says renewed")
	assert.NotContains(t, r.raw, "halfway")
	assert.NotContains(t, r.raw, "third file")
	assert.NotContains(t, r.raw, "kept for later")
	assert.NotContains(t, r.raw, "the admin notes too")
}

// The reorder route: the board alone arranges the queue. A rank given
// is taken as it is — no version moves, and the audit row names the task and
// the rank, identifiers only.
func TestAdminReorderTaskByRank(t *testing.T) {
	svc, h, admin := adminAPI(t)
	adminTok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{`{"title":"First"}`, bodyTaskSecond} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, body).status, body)
	}
	before, _, err := svc.ListTasks(t.Context(), adminTok, slugOps, service.TaskFilter{Status: statusAll})
	require.NoError(t, err)
	require.Len(t, before, 2)

	r := call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/second","rank":1}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["rank"], 0)
	assert.InDelta(t, float64(0), r.obj()["renumbered"], 0)

	// The board's order moved, the task's version did not.
	after, _, err := svc.ListTasks(t.Context(), adminTok, slugOps, service.TaskFilter{Status: statusAll})
	require.NoError(t, err)
	rank, version := map[string]int64{}, map[string]int{}
	for _, v := range after {
		rank[v.Path], version[v.Path] = v.Rank, v.Version
	}
	assert.Equal(t, int64(1), rank["tasks/second"])
	assert.Less(t, rank["tasks/second"], rank["tasks/first"], "the second now sorts above the first")
	for _, v := range before {
		assert.Equal(t, v.Version, version[v.Path], "%s kept its version", v.Path)
	}

	// The feed carries the row: the action, the path, the admin actor —
	// identifiers only, no title anywhere in it.
	r = call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	reorders := 0
	for _, e := range r.obj()["audit"].([]any) {
		m := e.(map[string]any)
		if m["action"] == store.ActionTaskReorder {
			reorders++
			assert.Equal(t, "tasks/second", m["path"])
			assert.True(t, strings.HasPrefix(m["actor"].(string), "admin:"), "under the admin actor: %v", m["actor"])
		}
	}
	assert.Equal(t, 1, reorders)
	assert.NotContains(t, r.raw, "Second", "identifiers only: the title is not in the feed")
}

// A `before` reorder takes the place between the named task and its
// predecessor. When the neighbours leave no integer between them, the whole
// column is renumbered by the step first, and the answer counts the moves.
func TestAdminReorderTaskBefore(t *testing.T) {
	svc, h, admin := adminAPI(t)
	adminTok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	for _, body := range []string{
		`{"title":"First","path":"tasks/first"}`,
		bodyTaskSecond,
		`{"title":"Third","path":"tasks/third"}`,
	} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, body).status, body)
	}

	// The third before the first — the top of the column, a rank under the
	// first's, and no column had to move for it.
	r := call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/third","before":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(0), r.obj()["renumbered"], 0, "there was room above")
	ranks := taskRanks(t, svc, adminTok, slugOps)
	assert.Less(t, ranks["tasks/third"], ranks["tasks/first"])

	// Two neighbours with no integer between them: a fourth task moves before
	// the rank-11 one and the column spreads by the step to make room.
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, `{"title":"Fourth","path":"tasks/fourth"}`).status)
	require.Equal(t, http.StatusOK, call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/first","rank":10}`).status)
	require.Equal(t, http.StatusOK, call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/second","rank":11}`).status)
	r = call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/fourth","before":"tasks/second"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Greater(t, r.obj()["renumbered"], float64(0), "the column was renumbered")
	ranks = taskRanks(t, svc, adminTok, slugOps)
	assert.Less(t, ranks["tasks/first"], ranks["tasks/fourth"], "the fourth went between first and second")
	assert.Less(t, ranks["tasks/fourth"], ranks["tasks/second"])
}

// taskRanks reads one bundle's board through the service's listing: the path
// to the rank it carries.
func taskRanks(t *testing.T, svc *service.Service, tok *store.Token, slug string) map[string]int64 {
	t.Helper()
	views, _, err := svc.ListTasks(t.Context(), tok, slug, service.TaskFilter{Status: statusAll})
	require.NoError(t, err)
	out := make(map[string]int64, len(views))
	for i := range views {
		out[views[i].Path] = views[i].Rank
	}
	return out
}

// The refusals: the body needs the task's path and exactly one of rank and
// before; an unknown task or bundle is not found.
func TestAdminReorderTaskRefusals(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, `{"title":"First","path":"tasks/first"}`).status)
	for name, c := range map[string]struct {
		path, body, detail string
		status             int
	}{
		caseNoPath:             {urlTasksReorder, `{"rank":1}`, detailPathRequired, http.StatusBadRequest},
		"both rank and before": {urlTasksReorder, `{"path":"tasks/first","rank":1,"before":"tasks/first"}`, "exactly one of the two", http.StatusBadRequest},
		"neither":              {urlTasksReorder, `{"path":"tasks/first"}`, "exactly one of the two", http.StatusBadRequest},
		detailUnknownTask:      {urlTasksReorder, `{"path":"tasks/ghost","rank":1}`, detailNotFound, http.StatusNotFound},
		detailUnknownBundle:    {"/api/admin/bundles/ghost/tasks/reorder", `{"path":"tasks/first","rank":1}`, detailNotFound, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodPOST, c.path, admin, c.body)
			assert.Equal(t, c.status, r.status, r.raw)
			assert.Contains(t, r.obj()["detail"], c.detail)
		})
	}
}

// A reorder under a lease: another token's live lease refuses it (409) with
// the holder named; the holder reorders freely.
func TestAdminReorderTaskUnderALease(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, `{"title":"First"}`).status)
	holderKey, holder, err := svc.Tokens().CreateToken(t.Context(), nameTest, "worker", []string{store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	_, err = svc.ClaimTask(t.Context(), holder, slugOps, "tasks/first", "")
	require.NoError(t, err)

	r := call(t, h, methodPOST, urlTasksReorder, admin, `{"path":"tasks/first","rank":1}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Contains(t, r.obj()["detail"], "held by worker until")

	r = call(t, h, methodPOST, urlTasksReorder, holderKey, `{"path":"tasks/first","rank":1}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["rank"], 0)
}

// The bundle restriction holds as on every task route: a foreign bundle is
// not found, like an unknown one; its own bundle it may arrange.
func TestAdminReorderTaskBundleRestriction(t *testing.T) {
	svc, h, admin := adminAPI(t)
	for _, slug := range []string{slugOps, slugBeta} {
		require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, slug)).status)
	}
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, `{"title":"First"}`).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)

	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/tasks/reorder", restricted, `{"path":"tasks/x","rank":1}`).status)
	r := call(t, h, methodPOST, urlTasksReorder, restricted, `{"path":"tasks/first","rank":1}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.InDelta(t, float64(1), r.obj()["rank"], 0)
}

// The lint routes: the report of a stored bundle, and its fixes — a dry run
// unless apply is asked for.
func TestAdminLint(t *testing.T) {
	svc, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, "PUT", "/api/admin/bundles/ops/concepts/howto/deploy", admin, `{"content":"---\ntype: How-to\n---\nDeploy it.\n"}`).status)

	r := call(t, h, methodGET, "/api/admin/bundles/ops/lint", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "stored", r.obj()["source"])
	assert.InDelta(t, float64(1), r.obj()["files"], 0)
	assert.NotEmpty(t, r.obj()["findings"])

	r = call(t, h, methodPOST, "/api/admin/bundles/ops/lint/fix", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	fixes := r.obj()["fixes"].([]any)
	require.Len(t, fixes, 1)
	assert.Equal(t, pathDeploy, fixes[0].(map[string]any)["path"])
	assert.InDelta(t, float64(0), fixes[0].(map[string]any)["version"], 0, "a dry run writes no version")
	assert.InDelta(t, float64(1), call(t, h, methodGET, "/api/admin/bundles/ops/concepts/howto/deploy", admin, "").obj()["version"], 0)

	r = call(t, h, methodPOST, "/api/admin/bundles/ops/lint/fix", admin, `{"apply":true}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	fixes = r.obj()["fixes"].([]any)
	require.Len(t, fixes, 1)
	assert.InDelta(t, float64(2), fixes[0].(map[string]any)["version"], 0)
	assert.Equal(t, "bundle.lint_fix", call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "").obj()["audit"].([]any)[0].(map[string]any)["action"])
	assert.Equal(t, "admin:admin", call(t, h, methodGET, "/api/admin/audit?limit=100", admin, "").obj()["audit"].([]any)[0].(map[string]any)["actor"])
	r = call(t, h, methodGET, "/api/admin/bundles/ops/lint", admin, "")
	assert.InDelta(t, float64(0), r.obj()["warnings"], 0, "the report is the one after the run")

	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ghost/lint", admin, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/ghost/lint/fix", admin, `{"apply":true}`).status)
	assert.Equal(t, http.StatusUnprocessableEntity, call(t, h, methodPOST, "/api/admin/bundles/ops/lint/fix", admin, `{"apply":"yes"}`).status)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/lint", restricted, "").status, "its own bundle")
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"beta"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/beta/lint", restricted, "").status, "a foreign bundle reads as not found")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/bundles/beta/lint/fix", restricted, `{"apply":true}`).status, "a write into one is not found")
}

// A claim through the admin API names its entry: the lease's harness
// is admin-api, a session and a machine unknown, and the answer carries when
// the lease was taken; the listing's lease says the same.
func TestAdminTaskClaimNamesTheEntry(t *testing.T) {
	_, h, admin := adminAPI(t)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops"}`).status)
	require.Equal(t, http.StatusCreated, call(t, h, methodPOST, urlTasks, admin, `{"title":"First"}`).status)

	r := call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim-next", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	task := r.obj()["task"].(map[string]any)
	assert.Equal(t, "admin-api", task["harness"])
	assert.Equal(t, "unknown", task[credentialSession])
	assert.Equal(t, "unknown", task["machine"])
	assert.Contains(t, task, "claimed_at")
	assert.Contains(t, task, "lease_expires_at")

	// A claim on the held task meets the conflict, as TestAdminTasks pins;
	// the renewal is its own route and keeps the three.
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/claim", admin, `{"path":"tasks/first"}`)
	assert.Equal(t, http.StatusConflict, r.status, r.raw)
	r = call(t, h, methodPOST, "/api/admin/bundles/ops/tasks/renew", admin, `{"path":"tasks/first"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "admin-api", r.obj()["harness"], "the renewal keeps the identity")

	r = call(t, h, methodGET, "/api/admin/bundles/ops/tasks?status=in_progress", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	lease := r.obj()["tasks"].([]any)[0].(map[string]any)["lease"].(map[string]any)
	assert.Equal(t, "admin-api", lease["harness"])
	assert.Equal(t, "unknown", lease[credentialSession])
	assert.Contains(t, lease, "claimed_at")
	assert.Contains(t, lease, "expires_at")
}

// A token's own tool groups go through the admin route: given in the request,
// answered with the token and carried by the listing; a token made without
// them has the installation's groups and the field is not in its JSON. A name
// that is no group's is refused with 400, and no token is minted for it.
func TestAdminTokenToolGroups(t *testing.T) {
	_, h, jwt := adminAPI(t)

	r := call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","scopes":["read"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"lean","scopes":["read"],"tools":["tasks"," core ","core"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, []any{"core", "tasks"}, r.obj()["tools"], "trimmed, sorted, a duplicate dropped")

	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	groups := map[string]any{}
	for _, item := range r.obj()["tokens"].([]any) {
		m := item.(map[string]any)
		groups[m["name"].(string)] = m["tool_groups"]
	}
	assert.Equal(t, []any{"core", "tasks"}, groups["lean"], "the listing carries them")
	assert.Nil(t, groups["agent"], "a token made without the field has the installation's groups")

	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"never","tools":["nope"]}`)
	assert.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.raw, "invalid tool group")
	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
	assert.NotContains(t, r.raw, `"never"`, "a refused list mints no token")
}

// A token minted under a name another token has is answered 409 with its
// reason — the name is taken — where the unique index's refusal was 500 with
// the engine's message. Nothing is minted, and no second token is listed;
// the refusals before the write keep their statuses.
func TestAdminTokenNameTakenIs409(t *testing.T) {
	_, h, jwt := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","scopes":["read"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)

	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","scopes":["read"]}`)
	require.Equal(t, http.StatusConflict, r.status, r.raw)
	assert.Equal(t, map[string]any{"detail": `capsa: already exists: token name "agent" is taken by a live token: revoke it or choose another name`}, r.body)
	assert.NotContains(t, r.raw, "Unique constraint", "the engine's message is not the answer")

	assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","scopes":["root"]}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"agent","bundles":["ghost"]}`).status)

	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Len(t, r.obj()["tokens"], 2, "the admin's and the agent's: no third")
}

// An inspected read over the HTTP doors: the GET of one concept with inspect=true answers the concept
// with its reads as they stand — no opening counted, no row in the journal — on /api/admin and on /api/v1
// alike; inspect=false and an absent parameter are to-day's, and another value is a 400. The search with
// inspect=true is not logged and counts no show, and leaves no row in the journal either.
func TestAdminInspectedReadCountsNothing(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"Operations"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, slugOps, "notes/a", "---\ntype: Note\n---\nA note with the word quuxbow in it.\n")
	require.NoError(t, err)
	// One token for both doors: /api/v1 asks the read scope of its own, and the admin door admits it.
	door, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "doors", []string{store.ScopeRead, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	reads := func(r resp) map[string]any {
		m, ok := r.obj()["reads"].(map[string]any)
		require.True(t, ok, "the GET answers reads: %s", r.raw)
		return m
	}
	searchRows := func() int {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		n := 0
		for _, row := range page.Journal {
			if row.Name == "GET /api/admin/search" || row.Name == "GET /api/v1/search" {
				n++
			}
		}
		return n
	}
	logged := func() int {
		r := call(t, h, methodGET, "/api/admin/queries?limit=50", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		q, _ := r.obj()["queries"].([]any)
		return len(q)
	}
	const adminPath, v1Path = "/api/admin/bundles/ops/concepts/notes/a", "/api/v1/bundles/ops/concepts/notes/a"

	// The concept: an inspected GET counts nothing on either door.
	before := reads(call(t, h, methodGET, adminPath, door, ""))
	require.Contains(t, before, "last_opened_at")
	require.Equal(t, float64(1), before["opened"])
	page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
	require.NoError(t, err)
	had := len(page.Journal)
	for _, path := range []string{adminPath + "?inspect=true", v1Path + "?inspect=true"} {
		r := call(t, h, methodGET, path, door, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, before, reads(r), "the reads as they stand: %s", path)
	}
	page, err = svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
	require.NoError(t, err)
	assert.Len(t, page.Journal, had, "an inspected call leaves no row in the journal")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ops/concepts/notes/gone?inspect=true", door, "").status, "a concept that is not stored is 404, as on any read")
	page, err = svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
	require.NoError(t, err)
	assert.Len(t, page.Journal, had, "and inspected it leaves no row either")

	// inspect=false and an absent parameter are to-day's; another value is a 400.
	for _, suffix := range []string{"?inspect=false", ""} {
		r := call(t, h, methodGET, v1Path+suffix, door, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
	}
	assert.Equal(t, float64(4), reads(call(t, h, methodGET, adminPath, door, ""))["opened"], "each counts an opening")
	page, err = svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
	require.NoError(t, err)
	assert.Len(t, page.Journal, had+3, "and leaves a row")
	for _, path := range []string{adminPath + "?inspect=maybe", "/api/v1/search?q=quuxbow&inspect=maybe"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, path, door, "").status, path)
	}

	// The search: not logged, no show counted, no row in the journal.
	hadLog, hadSearch := logged(), searchRows()
	for _, path := range []string{"/api/admin/search?q=quuxbow&inspect=true", "/api/v1/search?q=quuxbow&inspect=true"} {
		r := call(t, h, methodGET, path, door, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		hits, ok := r.obj()["hits"].([]any)
		require.True(t, ok, r.raw)
		assert.Len(t, hits, 1, "answered as any search: %s", path)
	}
	assert.Equal(t, hadLog, logged(), "an inspected search is not logged")
	assert.Equal(t, hadSearch, searchRows(), "and leaves no row in the journal")
	stand := reads(call(t, h, methodGET, adminPath+"?inspect=true", door, ""))
	assert.Equal(t, float64(0), stand["shown_word"], "no show is counted")
	assert.NotContains(t, stand, "last_shown_at")
	r = call(t, h, methodGET, "/api/admin/search?q=quuxbow", door, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, hadLog+1, logged(), "a search of to-day's is logged")
	assert.Equal(t, hadSearch+1, searchRows(), "and is a row")
	shown := reads(call(t, h, methodGET, adminPath+"?inspect=true", door, ""))
	assert.Equal(t, float64(1), shown["shown_word"], "and counts a show")
}

// A neighbour on the HTTP doors: the GET of one concept answers each neighbour with its title and its
// type beside its path, its kind and its way — in that order — on /api/admin and on /api/v1 alike.
func TestAdminConceptAnswersTitledNeighbors(t *testing.T) {
	svc, h, admin := adminAPI(t)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"Operations"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, f := range []struct{ path, file string }{
		{"notes/b", "---\ntype: Note\ntitle: B\n---\nB.\n"},
		{"notes/a", "---\ntype: Note\ntitle: A\n---\nA, see [B](/notes/b.md).\n"},
	} {
		_, _, err = svc.PutConcept(t.Context(), tok, slugOps, f.path, f.file)
		require.NoError(t, err)
	}
	// One token for both doors: /api/v1 asks the read scope of its own, and the admin door admits it.
	door, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "doors", []string{store.ScopeRead, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	want := `{"path":"notes/b","title":"B","type":"Note","kind":"link","out":true}`
	for _, path := range []string{"/api/admin/bundles/ops/concepts/notes/a", "/api/v1/bundles/ops/concepts/notes/a"} {
		r := call(t, h, methodGET, path, door, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, []any{map[string]any{"path": "notes/b", "title": "B", "type": "Note", "kind": "link", "out": true}}, r.obj()["neighbors"], path)
		assert.Contains(t, r.raw, want, "%s: path, title, type, kind, out", path)
	}
}

// A unique index's refusal is 409 by the store's type — store.UniqueViolationError, as mapErr makes it for any
// index — alone and under a wrap that keeps the chain (%w: the store's own, the service's wrap). The arm once
// matched the words "unique constraint" of a message, and no error of the store carries them: the driver's message
// is dropped at the boundary, so the refusal answered 500. An error of another class stays 500, and the words
// alone — an error that says them without the type — match nothing.
func TestErrorStatusAUniqueViolationIs409ByItsType(t *testing.T) {
	violation := &store.UniqueViolationError{Index: "token.hash", Err: &postgres.Error{SQLState: "23505", Constraint: "token.hash"}}
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"the store's error alone", violation, http.StatusConflict},
		{"under a wrap that keeps the chain", fmt.Errorf("create token: %w", violation), http.StatusConflict},
		{"under two wraps", fmt.Errorf("mint: %w", fmt.Errorf("create token: %w", violation)), http.StatusConflict},
		{"another class of the server's refusal", &postgres.Error{SQLState: "23503", Constraint: "tokens_user_id_fkey"}, http.StatusInternalServerError},
		{"the words without the type", errors.New("ERROR: duplicate key value violates unique constraint (SQLSTATE 23505)"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, errorStatus(tc.err))
		})
	}
}
