package capsa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/adminui"
	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// logging builds a server logger over a buffer, with the handler the binary uses.
func logging() (*slog.Logger, *bytes.Buffer) {
	var logs bytes.Buffer
	return slog.New(slog.NewTextHandler(&logs, nil)), &logs
}

func TestServerWiresEverything(t *testing.T) {
	st := teststore.Store(t)
	fake := embedtest.NewFake(store.VectorDim)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 50 * time.Millisecond, EmbeddingsModel: providerFake}, fake)
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
	assert.True(t, srv.svc.HasEmbeddings())

	// Routes: health open, the admin API behind the admin scope, MCP at /mcp. Every
	// request is made from loopback under a loopback host: httptest's own peer is
	// not, and the console answers a loopback peer under a loopback name alone.
	get := func(method, path, token string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, http.NoBody)
		req.RemoteAddr, req.Host = "127.0.0.1:4000", "127.0.0.1:8116"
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
	// The console is a React application: "/" and a route answer its page, which names the bundle it loads.
	adminPage := get(http.MethodGet, "/admin/", "")
	assert.Equal(t, http.StatusOK, adminPage.Code, "the admin page is served")
	assert.Contains(t, adminPage.Body.String(), `id="root"`)
	assert.Equal(t, adminui.CSP, adminPage.Header().Get("Content-Security-Policy"))
	script := regexp.MustCompile(`src="/admin/(assets/[^"]+\.js)"`).FindStringSubmatch(adminPage.Body.String())
	require.Len(t, script, 2, "the page names its script")
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/admin/"+script[1], "").Code)
	route := get(http.MethodGet, "/admin/search", "")
	assert.Equal(t, http.StatusOK, route.Code, "a route of the console answers the page")
	assert.Equal(t, adminPage.Body.String(), route.Body.String())
	// A dotted route — an export's link to a concept — answers the page too.
	dotted := get(http.MethodGet, "/admin/browse/guide/print-run.md", "")
	assert.Equal(t, http.StatusOK, dotted.Code, "a link with the file's extension answers the page")
	assert.Equal(t, adminPage.Body.String(), dotted.Body.String())
	assert.Equal(t, http.StatusNotFound, get(http.MethodGet, "/admin/assets/missing.js", "").Code)
	assert.Equal(t, http.StatusNotFound, get(http.MethodGet, "/admin/.build-hash", "").Code)
	assert.Equal(t, http.StatusMovedPermanently, get(http.MethodGet, "/admin", "").Code)
	// A bookmark of a removed page answers the application's page, never a file.
	for _, path := range []string{"/admin/legacy", "/admin/legacy/"} {
		legacy := get(http.MethodGet, path, "")
		assert.Equal(t, http.StatusOK, legacy.Code, "a bookmark of the old page answers the application: %s", path)
		assert.Equal(t, adminPage.Body.String(), legacy.Body.String(), path)
	}
	legacyScript := get(http.MethodGet, "/admin/legacy/static/app.js", "")
	assert.Equal(t, http.StatusOK, legacyScript.Code)
	assert.Equal(t, adminPage.Body.String(), legacyScript.Body.String())
	// None of these is a call of a tool or of the API: the probes, the console's files and a call refused before
	// a token is known write no row of the journal.
	rows, _, _, err := st.JournalPage(t.Context(), 0, 100, "", "", "")
	require.NoError(t, err)
	assert.Empty(t, rows, "a probe, a file of the console and a refused call are no row of the journal")
	// The console and its login answer a loopback peer under a loopback name alone, with a session, a bearer or nothing; the bearer routes answer as they did.
	outside := func(method, path, token string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, http.NoBody) // the peer: 192.0.2.1
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for _, path := range []string{"/admin", "/admin/", "/admin/static/app.js"} {
		for _, token := range []string{"", "mem_whatever"} {
			assert.Equal(t, http.StatusNotFound, outside(http.MethodGet, path, token), "%s %q", path, token)
		}
	}
	for _, path := range []string{"/api/admin/login", "/api/admin/logout"} {
		assert.Equal(t, http.StatusNotFound, outside(http.MethodPost, path, ""))
	}
	assert.Equal(t, http.StatusNotFound, outside(http.MethodGet, "/api/admin/me", ""))
	// Its page answers any path under /admin/ that is no file.
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/admin/", "").Code, "the console's page, from loopback")
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/admin/favicon.svg", "").Code, "the console's files, from loopback")
	reader, _, err := srv.svc.Tokens().CreateToken(context.Background(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, get(http.MethodGet, "/api/admin/bundles", reader).Code, "a read token does not open the admin API")
	assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, get(http.MethodPost, "/mcp", reader).Code, "a read token reaches the MCP endpoint")

	// The worker embeds what a write left pending: an import while the provider is down, then a pass.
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
		n, err := st.CountPendingChunks(context.Background(), "", "")
		require.NoError(t, err)
		if n == 0 || time.Now().After(deadline) {
			assert.Equal(t, 0, n, "the worker embedded the pending chunk")
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done

	// A bad configuration is reported at startup with an injected provider too: Validate always runs.
	bad := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 63}, embedtest.NewFake(store.VectorDim))
	err = bad.Start(context.Background(), st, quietLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), msgDimRange)
	mismatch := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsDim: 512}, embedtest.NewFake(768))
	err = mismatch.Start(context.Background(), st, quietLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "768 dimensions")
	assert.Contains(t, err.Error(), "512")
}

// The JSON doors send nosniff and no-store on every answer, a gate's refusal
// included: a browser keeps no answer of the API, and a token's one-time
// plaintext rides one.
func TestJSONDoorsSendNosniffAndNoStore(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake}, embedtest.NewFake(store.VectorDim))
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
	get := func(method, path, body string, headers ...string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr, req.Host = "127.0.0.1:4000", "127.0.0.1:8116"
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, door := range []struct {
		method, path string
		body         string
		headers      []string
	}{
		{http.MethodPost, "/mcp", "", nil},
		{http.MethodGet, "/api/admin/bundles", "", nil},
		{http.MethodGet, "/api/v1/bundles", "", nil},
		// The login's three routes sit outside the bearer: a refusal of
		// their own carries the two headers too.
		{http.MethodPost, "/api/admin/login", `{"login":"alice","password":"wrong password"}`, []string{"Sec-Fetch-Site", "same-origin"}},
		{http.MethodGet, "/api/admin/me", "", nil},
	} {
		rec := get(door.method, door.path, door.body, door.headers...)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, door.path)
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"), door.path)
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), door.path)
	}
}

// From outside, every method on every loopback-only route reads as an unknown
// path; from loopback a wrong method keeps the mux's 405, the Allow included.
func TestLoopbackRoutesAnswerAsAnUnknownPathFromOutside(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake}, embedtest.NewFake(store.VectorDim))
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
	type answer struct {
		code   int
		header http.Header
		body   string
	}
	ask := func(h http.Handler, method, path, peer string) answer {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, http.NoBody)
		req.RemoteAddr, req.Host = peer, "127.0.0.1:8116"
		h.ServeHTTP(rec, req)
		return answer{rec.Code, rec.Header().Clone(), rec.Body.String()}
	}
	const outside, inside = "192.0.2.1:1234", "127.0.0.1:4000"
	for _, route := range bearer.LoopbackRoutes() {
		// A prefix covers a file of its own: the console's.
		paths := []string{route.Pattern}
		if route.Pattern != "/" && strings.HasSuffix(route.Pattern, "/") {
			paths = append(paths, route.Pattern+"favicon.svg") // the root has no path of its own
		}
		// A mux holding the route alone: its 405 is the one to keep.
		alone := http.NewServeMux()
		alone.Handle(route.Method+" "+route.Pattern, http.NotFoundHandler())
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
			for _, path := range paths {
				unknown := ask(srv.Handler(), method, "/no-such-path", outside)
				require.Equal(t, http.StatusNotFound, unknown.code, method)
				assert.Equal(t, unknown, ask(srv.Handler(), method, path, outside), "%s %s", method, path)
				got := ask(srv.Handler(), method, path, inside)
				if method == route.Method || (route.Method == http.MethodGet && method == http.MethodHead) {
					assert.NotEqual(t, http.StatusMethodNotAllowed, got.code, "%s %s from loopback reaches its handler", method, path)
					continue
				}
				want := ask(alone, method, path, inside)
				assert.Equal(t, http.StatusMethodNotAllowed, got.code, "%s %s", method, path)
				assert.Equal(t, want.header.Get("Allow"), got.header.Get("Allow"), "%s %s", method, path)
				assert.Equal(t, want.body, got.body, "%s %s", method, path)
			}
		}
	}
}

// At start the server says, once, when it binds an address whose host is not
// loopback's; a loopback bind prints nothing. No listener: a unit test.
func TestStartNamesTheConsoleLoopbackRule(t *testing.T) {
	for _, tt := range []struct {
		addr string
		line bool
	}{
		{":8116", true},
		{"0.0.0.0:8116", true},
		{"[::]:8116", true},
		{"capsa.internal:8116", true},
		{"127.0.0.1:8116", false},
		{"localhost:8116", false},
		{"[::1]:8116", false},
	} {
		var out bytes.Buffer
		noteConsoleLoopback(slog.New(slog.NewTextHandler(&out, nil)), tt.addr)
		if !tt.line {
			assert.Empty(t, out.String(), tt.addr)
			continue
		}
		assert.Contains(t, out.String(), "level=INFO", tt.addr)
		assert.Contains(t, out.String(), "addr="+tt.addr, tt.addr)
		assert.Contains(t, out.String(), "capsa: the console and the login answer a loopback peer under a loopback name alone", tt.addr)
		assert.Contains(t, out.String(), "docker-compose.host.yml", tt.addr)
	}
}

// The root leads to the console from loopback (302 to /admin/) and from outside
// it is the mux's bare 404, with one line in the log: the peer and the route's
// name, and nothing of the request. A wrong method keeps the mux's 405.
func TestRootLeadsToTheConsoleFromLoopback(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake}, embedtest.NewFake(store.VectorDim))
	logger, logs := logging()
	require.NoError(t, srv.Start(context.Background(), st, logger))
	h := srv.Handler()
	const outside, inside = "192.0.2.1:1234", "127.0.0.1:4000"
	const needle = "NEEDLE-7f3a"
	refused := func() int { return strings.Count(logs.String(), "was refused: the peer is not loopback") }
	get := func(method, target, peer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, http.NoBody)
		req.RemoteAddr = peer
		req.Header.Set("X-Needle", needle)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := get(method, "http://127.0.0.1:8116/", inside)
		assert.Equal(t, http.StatusFound, rec.Code, method)
		assert.Equal(t, "/admin/", rec.Header().Get("Location"), method)
	}
	assert.Zero(t, refused(), "a request from loopback writes nothing")

	// From outside: what an unknown path gets, and the line.
	unknown, root := get(http.MethodGet, "/no-such-path", outside), get(http.MethodGet, "/?q="+needle, outside)
	assert.Equal(t, http.StatusNotFound, root.Code)
	assert.Equal(t, unknown.Header(), root.Header())
	assert.Equal(t, unknown.Body.String(), root.Body.String())
	assert.Equal(t, 1, refused())
	assert.Contains(t, logs.String(), "level=WARN")
	assert.Contains(t, logs.String(), "peer=192.0.2.1") // the address, never the port
	assert.Contains(t, logs.String(), `route="the root"`)
	assert.Contains(t, logs.String(), "the console and the login answer a loopback peer under a loopback name alone")
	assert.NotContains(t, logs.String(), needle, "no path and no header reaches the line")

	for _, target := range []string{"/no-such-path", "/healthz", "/api/admin/bundles", "/mcp"} {
		get(http.MethodGet, target, outside)
	}
	assert.Equal(t, 1, refused(), "an unknown path and an open route are nobody's refusal")
	post := get(http.MethodPost, "http://127.0.0.1:8116/", inside)
	assert.Equal(t, http.StatusMethodNotAllowed, post.Code)
	assert.Equal(t, "GET, HEAD", post.Header().Get("Allow"))
	assert.Equal(t, 1, refused())
}

// From loopback under another host the console, the root and the login answer the mux's bare 404, as a peer that is
// not loopback does: a site on a name that resolves to loopback is served nothing. The line of the log is the one of
// a refusal by Host, with the peer's address and the route's name.
func TestLoopbackRoutesAnswerAsAnUnknownPathToAnotherHost(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake}, embedtest.NewFake(store.VectorDim))
	logger, logs := logging()
	require.NoError(t, srv.Start(context.Background(), st, logger))
	h := srv.Handler()
	const inside = "127.0.0.1:4000"
	get := func(method, target, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, http.NoBody)
		req.RemoteAddr, req.Host = inside, host
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, host := range []string{"console.example.test:8116", "192.0.2.1:8116"} {
		unknown := get(http.MethodGet, "/no-such-path", host)
		require.Equal(t, http.StatusNotFound, unknown.Code, host)
		for _, tt := range []struct{ method, target string }{
			{http.MethodGet, "/admin/"}, {http.MethodGet, "/"}, {http.MethodPost, "/api/admin/login"},
		} {
			got := get(tt.method, tt.target, host)
			require.Equal(t, http.StatusNotFound, got.Code, "%s %s Host=%s", tt.method, tt.target, host)
			assert.Equal(t, unknown.Body.String(), got.Body.String(), "%s %s Host=%s", tt.method, tt.target, host)
		}
	}
	// Under a loopback name each is answered as before.
	assert.Equal(t, http.StatusOK, get(http.MethodGet, "/admin/", "localhost:8116").Code)
	assert.Equal(t, http.StatusFound, get(http.MethodGet, "/", "LOCALHOST:8116").Code)
	assert.NotEqual(t, http.StatusNotFound, get(http.MethodPost, "/api/admin/login", "[::1]:8116").Code)
	assert.Equal(t, 1, strings.Count(logs.String(), "was refused: the Host is not loopback"), "one line a minute")
	assert.Contains(t, logs.String(), "peer=127.0.0.1")
	assert.NotContains(t, logs.String(), "console.example.test", "no name reaches the log")
}

func TestServerWithoutProvider(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase}, nil)
	logger, logs := logging()
	require.NoError(t, srv.Start(context.Background(), st, logger))
	assert.False(t, srv.svc.HasEmbeddings())
	assert.Contains(t, logs.String(), "CAPSA_EMBEDDINGS_BASE_URL is empty", "said once, at startup")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/bundles", http.NoBody))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, srv.RunWorker(ctx), "nothing to index for: the worker returns at once")
}

// The server builds the release checker and hands it to the admin API's two
// update routes. A Config built by hand is off, so no test asks GitHub; on,
// the route says `unchecked` until the schedule's first check, a minute after
// the start, which nothing here waits for: the worker ends before it.
func TestServerAnswersTheReleaseCheck(t *testing.T) {
	st := teststore.Store(t)
	tests := []struct {
		name  string
		on    bool
		state string
	}{
		{"a Config built by hand: off", false, "off"},
		{"CAPSA_UPDATE_CHECK on", true, "unchecked"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, UpdateCheck: tc.on}, nil)
			require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			require.NoError(t, srv.RunWorker(ctx), "the worker and the check's own goroutine end with ctx")
			// One name a sub-test: the database is emptied between tests, not between them.
			admin, _, err := srv.svc.Tokens().CreateToken(context.Background(), "test", "admin-"+tc.state, []string{store.ScopeAdmin}, nil)
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/admin/update", http.NoBody)
			req.Header.Set("Authorization", "Bearer "+admin)
			srv.Handler().ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var got map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, map[string]any{"current": BuildVersion(), "state": tc.state, "newer": false}, got)
		})
	}
}

// The start's assertion of the first administrator: with CAPSA_ADMIN_PASSWORD set, the account of
// CAPSA_ADMIN_LOGIN stands as the settings say before the server listens; with it unset, nothing is
// read and nothing is written.
func TestStartAssertsTheAdministratorTheEnvironmentNames(t *testing.T) {
	st := teststore.Store(t)
	svc := service.New(st, nil, quietLogger(), service.Config{})

	// The password unset: the start asserts nothing.
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase}, nil)
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
	users, err := svc.Console().ListUsers(context.Background())
	require.NoError(t, err)
	assert.Empty(t, users, "the password unset asserts nothing")

	// The password set: the account is made — an enabled admin of the default login.
	const password = "correct horse battery staple"
	srv = NewServer(&Config{DatabaseURL: urlLocalDatabase, AdminPassword: password}, nil)
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
	users, err = svc.Console().ListUsers(context.Background())
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "admin", users[0].Login)
	assert.Equal(t, service.RoleAdmin, users[0].Role)
	assert.Nil(t, users[0].DisabledAt)

	// Started again with a changed password, the stored one is replaced.
	srv = NewServer(&Config{DatabaseURL: urlLocalDatabase, AdminPassword: "another long password"}, nil)
	require.NoError(t, srv.Start(context.Background(), st, quietLogger()))
	_, _, err = svc.Console().Login(context.Background(), "admin", password, "127.0.0.1")
	require.ErrorIs(t, err, service.ErrBadLogin, "the old password is refused")
	_, _, err = svc.Console().Login(context.Background(), "admin", "another long password", "127.0.0.1")
	require.NoError(t, err)
}

// What Start refuses, before the first request: a provider or a reranker that cannot be built, a server that does not answer.
func TestServerStartRefusals(t *testing.T) {
	st := teststore.Store(t)
	tests := []struct {
		name string
		srv  *server
		want string
	}{
		{"a provider that cannot be built", NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsBaseURL: urlXV1}, nil), "embeddings provider:"},
		{"a reranker that cannot be built", NewServer(&Config{DatabaseURL: urlLocalDatabase, RerankBaseURL: "https://x/v1", RerankAPI: tokenNope}, embedtest.NewFake(store.VectorDim)), "unknown rerank API"},
		{"a password outside the rule", NewServer(&Config{DatabaseURL: urlLocalDatabase, AdminPassword: "short"}, nil), "CAPSA_ADMIN_PASSWORD must be 8 to 1024 bytes"},
		{"a login that is not a login", NewServer(&Config{DatabaseURL: urlLocalDatabase, AdminLogin: "bad login!", AdminPassword: "correct horse battery staple"}, nil), "CAPSA_ADMIN_LOGIN must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.srv.Start(t.Context(), st, quietLogger())
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Nil(t, tt.srv.Handler(), "nothing is served by a server that did not start")
		})
	}

	fresh := NewServer(&Config{}, nil)
	assert.Nil(t, fresh.Handler(), "no routes before Start")
}

// A configured reranker is said at startup with its name, how many candidates it sees, and the switch of each mode.
func TestServerWithReranker(t *testing.T) {
	st := teststore.Store(t)
	cfg := &Config{DatabaseURL: urlLocalDatabase, RerankBaseURL: "http://127.0.0.1:8080", RerankCandidates: 7}
	srv := NewServer(cfg, embedtest.NewFake(store.VectorDim))
	logger, logs := logging()
	require.NoError(t, srv.Start(t.Context(), st, logger))
	assert.Contains(t, logs.String(), "capsa: reranker on")
	assert.Contains(t, logs.String(), "reranker=rerank:127.0.0.1")
	assert.Contains(t, logs.String(), "candidates=7")
	// A configuration built by hand has both switches off.
	assert.Contains(t, logs.String(), "CAPSA_RERANK_WORDS=false")
	assert.Contains(t, logs.String(), "CAPSA_RERANK_VECTOR=false")
}

// One pass of the worker: nothing pending, a provider down, and the chunks embedded once it answers.
func TestIndexOnce(t *testing.T) {
	st := teststore.Store(t)
	fake := embedtest.NewFake(store.VectorDim)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase}, fake)
	logger, logs := logging()
	require.NoError(t, srv.Start(t.Context(), st, logger))
	logs.Reset() // the pass's own words alone: a hand-built Config binds no loopback, and Start says so
	pending := func() int {
		n, err := st.CountPendingChunks(t.Context(), "", "")
		require.NoError(t, err)
		return n
	}

	srv.indexOnce(t.Context())
	assert.Empty(t, logs.String(), "nothing pending: nothing said")

	// Two chunks: the batch refused whole and one by one, nothing stored — the batch's error ends the pass. A
	// single chunk refused alone would be counted, and the pass would go on (the picky provider, below).
	root := t.TempDir()
	for _, name := range []string{"a", "c"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name+".md"), []byte("---\ntype: x\n---\nalpha beta gamma\n"), 0o644))
	}
	fake.Err = errors.New("provider down")
	_, err := srv.svc.ImportBundle(t.Context(), "test", root, "kb", false, false)
	require.NoError(t, err)
	require.Positive(t, pending())

	srv.indexOnce(t.Context())
	assert.Contains(t, logs.String(), "capsa: indexing pending chunks")
	assert.Contains(t, logs.String(), "provider down")
	assert.Contains(t, logs.String(), "failed=2")
	assert.Positive(t, pending(), "nothing was embedded")

	logs.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv.indexOnce(ctx)
	assert.NotContains(t, logs.String(), "indexing pending chunks", "a cancelled pass is not a failure to warn about")

	fake.Err = nil
	srv.indexOnce(t.Context())
	assert.Zero(t, pending())
	assert.Contains(t, logs.String(), "capsa: embedded pending chunks", "count=2")

	// A chunk the provider cannot take does not hold the others back: it stays pending, and is named.
	logs.Reset()
	picky := &picky{Fake: embedtest.NewFake(store.VectorDim)}
	srv = NewServer(&Config{DatabaseURL: urlLocalDatabase}, picky)
	require.NoError(t, srv.Start(t.Context(), st, logger))
	root = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntype: x\n---\nalpha beta\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.md"), []byte("---\ntype: y\n---\n"+pickyChunk+" is a chunk the model cannot take.\n"), 0o644))
	_, err = srv.svc.ImportBundle(t.Context(), "test", root, "picky", false, false)
	require.NoError(t, err)
	srv.indexOnce(t.Context())
	assert.Equal(t, 1, pending(), "the chunk the provider refuses alone still waits")
	assert.Contains(t, logs.String(), "capsa: embedded pending chunks", "count=1")
	assert.Contains(t, logs.String(), "capsa: chunks the provider did not embed stay pending")
	assert.Contains(t, logs.String(), "failed=1")
	assert.Contains(t, logs.String(), "paths=[b]")
	assert.NotContains(t, logs.String(), pickyChunk, "not a byte of the chunk in the log")

	// The steady state: tried alone once and refused once more, the chunk is counted and stays pending — a
	// chunk refused alone ends no pass — and the pass names it, with no error of its own.
	logs.Reset()
	srv.indexOnce(t.Context())
	assert.Equal(t, 1, pending())
	assert.Contains(t, logs.String(), "capsa: chunks the provider did not embed stay pending")
	assert.Contains(t, logs.String(), "failed=1")
	assert.Contains(t, logs.String(), "paths=[b]")
	assert.Contains(t, logs.String(), "provider refused the text")
	assert.NotContains(t, logs.String(), "capsa: indexing pending chunks", "a chunk refused alone is no error of the pass")
	assert.NotContains(t, logs.String(), pickyChunk)
}

// One pass of the worker makes the near edges in the tick that gave the
// concepts their vectors; a concept whose chunk is still pending waits on.
func TestIndexOnceMakesNearEdges(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase}, embedtest.NewFake(store.VectorDim))
	logger, logs := logging()
	require.NoError(t, srv.Start(t.Context(), st, logger))
	logs.Reset()
	_, tok, err := srv.svc.Tokens().CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	root := t.TempDir()
	for i, p := range []string{"a", "b", "c"} {
		body := "---\ntype: Note\n---\n# " + p + "\n\n" + p + " the note number " + string(rune('a'+i)) + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(root, p+".md"), []byte(body), 0o644))
	}
	_, err = srv.svc.ImportBundle(t.Context(), "test", root, "kb", false, false)
	require.NoError(t, err)

	srv.indexOnce(t.Context())
	waiting, err := srv.svc.NearWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, waiting, "the edges are made in the tick that embedded the chunks")
	assert.Contains(t, logs.String(), "capsa: near edges made", "concepts=3")
	assert.Empty(t, srv.near[""], "a short page: the next pass starts from the beginning")
	v, err := srv.svc.GetConcept(t.Context(), tok, "kb", "a")
	require.NoError(t, err)
	edges, pending, err := srv.svc.NearEdges(t.Context(), v)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2, "the two other concepts of the bundle")
	// a's neighbours are symmetric to the embedder, so which of b and c is
	// first is the store's rounding, not a promise: the set is, and the
	// nearest first with it.
	assert.ElementsMatch(t, []string{"b", "c"}, []string{edges[0].Path, edges[1].Path})
	assert.GreaterOrEqual(t, edges[0].Score, edges[1].Score, "nearest first")

	// A concept whose chunk the provider refuses keeps waiting: the pass leaves it alone.
	logs.Reset()
	srv = NewServer(&Config{DatabaseURL: urlLocalDatabase}, &picky{Fake: embedtest.NewFake(store.VectorDim)})
	require.NoError(t, srv.Start(t.Context(), st, logger))
	root = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "d.md"), []byte("---\ntype: Note\n---\n# d\n\n"+pickyChunk+" is a chunk the model cannot take.\n"), 0o644))
	_, err = srv.svc.ImportBundle(t.Context(), "test", root, "kb", false, false)
	require.NoError(t, err)
	srv.indexOnce(t.Context())
	waiting, err = srv.svc.NearWaiting(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 1, waiting)
	assert.NotContains(t, logs.String(), "capsa: near edges made", "nothing was made, and nothing is said")
}

// pickyChunk marks a chunk the picky provider cannot take.
const pickyChunk = "PICKY-CHUNK-5e1"

// picky refuses every text carrying the marker and answers the others; its error carries no word of the text.
type picky struct {
	*embedtest.Fake
}

func (p *picky) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	for _, text := range texts {
		if strings.Contains(text, pickyChunk) {
			return nil, errors.New("provider refused the text")
		}
	}
	return p.Fake.Embed(ctx, texts, kind)
}
