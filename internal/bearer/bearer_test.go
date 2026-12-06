package bearer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// credential is a token and its plaintext, as CreateToken hands them out: the
// plaintext exists only there.
type credential struct {
	plaintext string
	token     *store.Token
}

// newService is the service over an empty graph on the test binary's server.
func newService(t *testing.T) *service.Service {
	t.Helper()
	client := testdb.New(t)
	return service.New(store.New(client), embed.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
}

// mint issues a token of the scopes on the service.
func mint(t *testing.T, svc *service.Service, name string, scopes ...string) credential {
	t.Helper()
	plaintext, token, err := svc.CreateToken(t.Context(), "admin", name, scopes, nil)
	require.NoError(t, err)
	return credential{plaintext: plaintext, token: token}
}

// call sends one request through h with the Authorization header given (none
// when empty) and returns what was written.
func call(t *testing.T, h http.Handler, header string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// detail decodes the {"detail": ...} body of an error answer.
func detail(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Detail string `json:"detail"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body.Detail
}

// assertRefusal checks the answer of the gate: the status, JSON, and its detail.
func assertRefusal(t *testing.T, rec *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	assert.Equal(t, status, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, want, detail(t, rec))
}

func TestWrapRejects(t *testing.T) {
	svc := newService(t)
	reader := mint(t, svc, "reader", store.ScopeRead)
	revoked := mint(t, svc, "revoked", store.ScopeRead, store.ScopeWrite)
	require.NoError(t, svc.RevokeToken(t.Context(), "admin", revoked.token.ID))

	tests := []struct {
		name       string
		scope      string // the scope Wrap asks for; none when empty
		header     string
		wantStatus int
		wantDetail string
	}{
		{"no header", store.ScopeWrite, "", http.StatusUnauthorized, "Missing or invalid Authorization header"},
		{"another scheme", store.ScopeWrite, "Basic dXNlcjpwYXNzd29yZA==", http.StatusUnauthorized, "Missing or invalid Authorization header"},
		{"bearer without the space", store.ScopeWrite, "Bearer" + reader.plaintext, http.StatusUnauthorized, "Missing or invalid Authorization header"},
		{"bearer without a token", store.ScopeWrite, "Bearer ", http.StatusForbidden, "Invalid or inactive bearer token"},
		{"unknown token", store.ScopeWrite, "Bearer mem_never-issued", http.StatusForbidden, "Invalid or inactive bearer token"},
		{"revoked token", store.ScopeWrite, "Bearer " + revoked.plaintext, http.StatusForbidden, "Invalid or inactive bearer token"},
		{"revoked token, no scope asked", "", "Bearer " + revoked.plaintext, http.StatusForbidden, "Invalid or inactive bearer token"},
		{"unknown token, no scope asked", "", "Bearer mem_never-issued", http.StatusForbidden, "Invalid or inactive bearer token"},
		{"token without the scope", store.ScopeWrite, "Bearer " + reader.plaintext, http.StatusForbidden, `this token (reader) has no "write" scope`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reached bool
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
			rec := call(t, Wrap(svc, tt.scope, next), tt.header)
			assert.False(t, reached, "the wrapped handler must not run")
			assertRefusal(t, rec, tt.wantStatus, tt.wantDetail)
		})
	}
}

func TestWrapAccepts(t *testing.T) {
	svc := newService(t)
	writer := mint(t, svc, "writer", store.ScopeRead, store.ScopeWrite)
	auditor := mint(t, svc, "auditor", store.ScopeAdmin)

	tests := []struct {
		name   string
		scope  string // the scope Wrap asks for; none when empty
		header string
		want   credential
	}{
		{"token with the scope", store.ScopeWrite, "Bearer " + writer.plaintext, writer},
		{"the scheme, in any case", store.ScopeWrite, "bearer " + writer.plaintext, writer},
		{"the token, with space after", store.ScopeWrite, "Bearer " + writer.plaintext + "  ", writer},
		{"no scope asked: any active token", "", "Bearer " + auditor.plaintext, auditor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *store.Token
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = From(r.Context())
				_, _ = io.WriteString(w, "through")
			})
			rec := call(t, Wrap(svc, tt.scope, next), tt.header)
			require.NotNil(t, got, "the wrapped handler ran, with the token in the context")
			assert.Equal(t, tt.want.token.ID, got.ID)
			assert.Equal(t, tt.want.token.Name, got.Name)
			assert.Equal(t, tt.want.token.Scopes, got.Scopes)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "through", rec.Body.String())
		})
	}
}

// A token is never locked out by a removed scope (Skills left capsa,
// CHANGELOG, «Removed»): the token of a past build whose stored scopes carry
// `skills` still authenticates, and its other scopes hold — the gate asks of
// a token a scope that exists, and a name that matches none is never asked
// for. A scope the token never had is refused as before.
func TestWrapIgnoresAScopeThatNoLongerExists(t *testing.T) {
	client := testdb.New(t)
	r := store.New(client)
	svc := service.New(r, embed.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	const plaintext = "mem_legacy0000000000000000000000"
	sum := sha256.Sum256([]byte(plaintext))
	tok, err := r.CreateToken(t.Context(), "legacy", hex.EncodeToString(sum[:]), plaintext[:12],
		[]string{store.ScopeRead, store.ScopeWrite, "skills"}, nil, nil)
	require.NoError(t, err)
	got, err := svc.Authenticate(t.Context(), plaintext)
	require.NoError(t, err, "a stored scope that no longer exists refuses nothing")
	assert.Equal(t, tok.ID, got.ID)
	assert.Equal(t, []string{store.ScopeRead, store.ScopeWrite, "skills"}, got.Scopes, "the scopes as they were stored")

	var through *store.Token
	h := Wrap(svc, store.ScopeWrite, http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		through = From(req.Context())
	}))
	rec := call(t, h, "Bearer "+plaintext)
	require.NotNil(t, through, "its other scopes hold")
	assert.Equal(t, http.StatusOK, rec.Code)
	none := Wrap(svc, store.ScopeAdmin, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a scope the token never had is refused")
	}))
	assertRefusal(t, call(t, none, "Bearer "+plaintext), http.StatusForbidden, `this token (legacy) has no "admin" scope`)
}

// A token store that fails answers 503, not 403: "invalid token" made agents
// re-issue tokens that were perfectly good. The store fails behind a client
// of a server nothing runs: a closed client would still answer.
func TestWrapStoreUnavailable(t *testing.T) {
	svc := newService(t)
	writer := mint(t, svc, "writer", store.ScopeWrite)
	dead := service.New(store.New(closedClient(t)), embed.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})

	var reached bool
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	rec := call(t, Wrap(dead, store.ScopeWrite, next), "Bearer "+writer.plaintext)
	assert.False(t, reached)
	assertRefusal(t, rec, http.StatusServiceUnavailable, "Token storage is unavailable, try again later")
}

// closedClient is a client of a server nothing listens on: every request to
// it is refused at once.
func closedClient(t *testing.T) *helixdb.Client {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	c, err := helixdb.New("http://" + l.Addr().String())
	require.NoError(t, err)
	require.NoError(t, l.Close())
	t.Cleanup(func() { _ = c.Close() })
	return c
}
