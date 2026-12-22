package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/updatecheck"
)

// stubReply is what the stand-in for GitHub answers.
type stubReply struct {
	status int
	body   string
}

// githubStub stands in for GitHub's releases API: a test server that counts
// its requests and answers what the test set last.
type githubStub struct {
	server *httptest.Server
	hits   atomic.Int32
	answer atomic.Pointer[stubReply]
}

func newGitHubStub(t *testing.T, status int, body string) *githubStub {
	t.Helper()
	g := &githubStub{}
	g.reply(status, body)
	g.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		g.hits.Add(1)
		a := g.answer.Load()
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(g.server.Close)
	return g
}

func (g *githubStub) reply(status int, body string) {
	g.answer.Store(&stubReply{status: status, body: body})
}

// checker is a release checker of the running version 1.1.0 that asks the
// stand-in and reads the clock the test moves by hand.
func (g *githubStub) checker(on bool, clock func() time.Time) *updatecheck.Checker {
	return updatecheck.New("1.1.0", on, updatecheck.At(g.server.URL), updatecheck.WithClock(clock))
}

const stubRelease = `{"tag_name":"v1.2.0","html_url":"https://github.com/svetlovtech/capsa/releases/tag/v1.2.0",
	"published_at":"2026-12-01T10:00:00Z","draft":false,"prerelease":false}`

// updateMux mounts the admin routes over a service of their own, with the
// checker the two update routes answer.
func updateMux(t *testing.T, svc *service.Service, checker *updatecheck.Checker) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(svc).ChecksFrom(checker).Register(mux)
	return mux
}

// recorded makes one request with the token and answers the recorder whole:
// the 429's Retry-After is read from its headers.
func recorded(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, http.NoBody)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	h.ServeHTTP(rec, req)
	return rec
}

// The two update routes answer what the checker read, in the shapes of its
// four states; a check asked again inside a minute is 429 with the time left
// and asks nothing; both are the admin's alone.
func TestAdminUpdateRoutes(t *testing.T) {
	github := newGitHubStub(t, http.StatusOK, stubRelease)
	svc, over, admin := adminAPI(t)
	created := call(t, over, http.MethodPost, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":"ops"}`, slugOps))
	require.Equal(t, http.StatusCreated, created.status, created.raw)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "ops-admin", []string{store.ScopeAdmin}, []string{slugOps})
	require.NoError(t, err)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	mux := updateMux(t, svc, github.checker(true, func() time.Time { return now }))
	const pathUpdate, pathCheck = "/api/admin/update", "/api/admin/update/check"

	// Fail closed, like every route of the installation.
	assert.Equal(t, http.StatusUnauthorized, call(t, mux, methodGET, pathUpdate, "", "").status)
	assert.Equal(t, http.StatusForbidden, call(t, mux, methodGET, pathUpdate, reader, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, mux, http.MethodPost, pathCheck, reader, "").status)
	assert.Equal(t, http.StatusForbidden, call(t, mux, methodGET, pathUpdate, restricted, "").status, "a bundle-restricted admin token")
	assert.Equal(t, http.StatusForbidden, call(t, mux, http.MethodPost, pathCheck, restricted, "").status)

	// Nothing was asked yet: the three fields are said that are always said.
	r := call(t, mux, methodGET, pathUpdate, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"current": "1.1.0", "state": "unchecked", "newer": false}, r.obj())

	// A check asked now reads the release; GET then answers the same.
	r = call(t, mux, http.MethodPost, pathCheck, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	read := map[string]any{
		"current": "1.1.0", "state": "ok", "latest": "v1.2.0", "newer": true,
		"url":          "https://github.com/svetlovtech/capsa/releases/tag/v1.2.0",
		"published_at": "2026-12-01T10:00:00Z",
		"checked_at":   "2026-12-09T10:00:00Z",
	}
	assert.Equal(t, read, r.obj())
	r = call(t, mux, methodGET, pathUpdate, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, read, r.obj(), "GET asks nothing and answers what was read")

	// Inside a minute of that check: 429 with the time left, and nothing asked.
	now = now.Add(10 * time.Second)
	rec := recorded(mux, http.MethodPost, pathCheck, admin)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	assert.Equal(t, "50", rec.Header().Get("Retry-After"))
	assert.Contains(t, rec.Body.String(), `{"detail":`)
	assert.Equal(t, int32(1), github.hits.Load(), "the refused check asked nothing")

	// A minute later a check that fails keeps the release read and names the class.
	now = now.Add(time.Minute)
	github.reply(http.StatusForbidden, `{"message":"API rate limit exceeded"}`)
	r = call(t, mux, http.MethodPost, pathCheck, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{
		"current": "1.1.0", "state": "failed", "latest": "v1.2.0", "newer": true,
		"url":          "https://github.com/svetlovtech/capsa/releases/tag/v1.2.0",
		"published_at": "2026-12-01T10:00:00Z",
		"checked_at":   "2026-12-09T10:01:10Z",
		"failure":      "status",
	}, r.obj())
	assert.Equal(t, int32(2), github.hits.Load())
}

// With the check off both routes answer `off`, a check asked now included, and
// nothing is asked; a handler no checker was given answers the same.
func TestAdminUpdateOff(t *testing.T) {
	github := newGitHubStub(t, http.StatusOK, stubRelease)
	svc, _, admin := adminAPI(t)
	off := map[string]any{"current": "1.1.0", "state": "off", "newer": false}
	mux := updateMux(t, svc, github.checker(false, time.Now))

	r := call(t, mux, methodGET, "/api/admin/update", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, off, r.obj())
	r = call(t, mux, http.MethodPost, "/api/admin/update/check", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, off, r.obj(), "a check asked now is no error: the check is off")

	// No checker at all: the state of a nil one.
	mux = updateMux(t, svc, nil)
	r = call(t, mux, methodGET, "/api/admin/update", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"current": "", "state": "off", "newer": false}, r.obj())
	assert.Equal(t, int32(0), github.hits.Load(), "nothing was asked with the check off")
}
