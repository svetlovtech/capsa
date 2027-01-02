package bearer

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// call sends one GET through h with the Authorization header given (none when empty) and returns what was written.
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

func TestWrapRejects(t *testing.T) {
	svc := newService(t)
	reader := mint(t, svc, "reader", store.ScopeRead)
	revoked := mint(t, svc, "revoked", store.ScopeRead, store.ScopeWrite)
	require.NoError(t, svc.Tokens().RevokeToken(t.Context(), "admin", revoked.token.ID))

	tests := []struct {
		name       string
		scope      string // the scope Wrap asks for; none when empty
		header     string
		wantStatus int
		wantDetail string
	}{
		{"no header", store.ScopeWrite, "", http.StatusUnauthorized, detailMissingAuth},
		{"another scheme", store.ScopeWrite, "Basic dXNlcjpwYXNzd29yZA==", http.StatusUnauthorized, detailMissingAuth},
		{"bearer without the space", store.ScopeWrite, "Bearer" + reader.plaintext, http.StatusUnauthorized, detailMissingAuth},
		{"bearer without a token", store.ScopeWrite, "Bearer ", http.StatusForbidden, detailInvalidToken},
		{"unknown token", store.ScopeWrite, "Bearer mem_never-issued", http.StatusForbidden, detailInvalidToken},
		{"revoked token", store.ScopeWrite, "Bearer " + revoked.plaintext, http.StatusForbidden, detailInvalidToken},
		{"revoked token, no scope asked", "", "Bearer " + revoked.plaintext, http.StatusForbidden, detailInvalidToken},
		{"unknown token, no scope asked", "", "Bearer mem_never-issued", http.StatusForbidden, detailInvalidToken},
		{"token without the scope", store.ScopeWrite, "Bearer " + reader.plaintext, http.StatusForbidden, `this token (reader) has no "write" scope`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reached bool
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
			rec := call(t, Wrap(svc.Tokens(), tt.scope, next, nil), tt.header)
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
			rec := call(t, Wrap(svc.Tokens(), tt.scope, next, nil), tt.header)
			require.NotNil(t, got, "the wrapped handler ran, with the token in the context")
			assert.Equal(t, tt.want.token.ID, got.ID)
			assert.Equal(t, tt.want.token.Name, got.Name)
			assert.Equal(t, tt.want.token.Scopes, got.Scopes)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "through", rec.Body.String())
		})
	}
}

// A token is never locked out by a removed scope: the token of a past build whose stored scopes carry `skills`
// still authenticates, and its other scopes hold. A scope the token never had is refused as before.
func TestWrapIgnoresAScopeThatNoLongerExists(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	const plaintext = "mem_legacy0000000000000000000000"
	sum := sha256.Sum256([]byte(plaintext))
	tok, err := repo.CreateToken(t.Context(), "legacy", hex.EncodeToString(sum[:]), plaintext[:12],
		[]string{store.ScopeRead, store.ScopeWrite, "skills"}, nil, nil)
	require.NoError(t, err)
	got, err := svc.Tokens().Authenticate(t.Context(), plaintext)
	require.NoError(t, err, "a stored scope that no longer exists refuses nothing")
	assert.Equal(t, tok.ID, got.ID)
	assert.Equal(t, []string{store.ScopeRead, store.ScopeWrite, "skills"}, got.Scopes, "the scopes as they were stored")

	var through *store.Token
	h := Wrap(svc.Tokens(), store.ScopeWrite, http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		through = From(req.Context())
	}), nil)
	rec := call(t, h, "Bearer "+plaintext)
	require.NotNil(t, through, "its other scopes hold")
	assert.Equal(t, http.StatusOK, rec.Code)
	none := Wrap(svc.Tokens(), store.ScopeAdmin, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a scope the token never had is refused")
	}), nil)
	assertRefusal(t, call(t, none, "Bearer "+plaintext), http.StatusForbidden, `this token (legacy) has no "admin" scope`)
}

// A token authenticates by the hash of its whole value, never by its prefix: a row made with the
// older `mem_` shape is admitted beside a mint of today (`sk-capsa-`), and a value under either
// prefix that no row holds is looked up and answered as unknown — nothing refuses a prefix before
// the lookup.
func TestWrapAdmitsAStoredTokenWhateverItsPrefix(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	stored := []struct{ plaintext, prefix string }{
		{"mem_legacy00legacy00legacy00legacy00", "mem_legacy00"},
		{"sk-capsa-minted0000000000000000000000000000", "sk-capsa-"},
	}
	for _, s := range stored {
		sum := sha256.Sum256([]byte(s.plaintext))
		_, err := repo.CreateToken(t.Context(), "agent-"+s.prefix, hex.EncodeToString(sum[:]), s.prefix,
			[]string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
	}
	var through *store.Token
	h := Wrap(svc.Tokens(), store.ScopeRead, http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		through = From(req.Context())
	}), nil)
	for _, s := range stored {
		rec := call(t, h, "Bearer "+s.plaintext)
		require.Equal(t, http.StatusOK, rec.Code, "%s: a stored value is admitted whatever its prefix", s.prefix)
		require.NotNil(t, through)
		through = nil
	}
	for _, plaintext := range []string{"mem_never-minted000000000000000000", "sk-capsa-never-minted000000000000000"} {
		rec := call(t, h, "Bearer "+plaintext)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s: looked up and answered as unknown", plaintext[:8])
	}
}

// A token store that fails answers 503, not 403: "invalid token" made agents re-issue tokens that were perfectly
// good. The store is the one whose pool is closed: every question of it fails at once.
func TestWrapStoreUnavailable(t *testing.T) {
	svc := newService(t)
	writer := mint(t, svc, "writer", store.ScopeWrite)
	st, db, _ := teststore.StoreOnDB(t)
	require.NoError(t, db.Close())
	dead := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})

	var reached bool
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	rec := call(t, Wrap(dead.Tokens(), store.ScopeWrite, next, nil), "Bearer "+writer.plaintext)
	assert.False(t, reached)
	assertRefusal(t, rec, http.StatusServiceUnavailable, "Token storage is unavailable, try again later")
}
