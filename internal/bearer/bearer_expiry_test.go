package bearer

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A token whose life has passed is answered as a revoked one is: 403, the gate's one text, the handler never
// reached — on the clock of this process, which a mint with a past moment could not have written.
func TestWrapRefusesATokenThatRanOutAsARevokedOne(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	const plaintext = "mem_brief0000000000000000000000"
	sum := sha256.Sum256([]byte(plaintext))
	ranOut := time.Now().Add(-time.Second)
	_, err := repo.CreateTokenWithExpiry(t.Context(), "brief", hex.EncodeToString(sum[:]), plaintext[:12],
		[]string{store.ScopeRead}, nil, nil, &ranOut, nil)
	require.NoError(t, err)
	revoked := mint(t, svc, "revoked", store.ScopeRead)
	require.NoError(t, svc.Tokens().RevokeToken(t.Context(), "admin", revoked.token.ID))

	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the wrapped handler must not run")
	})
	gate := Wrap(svc.Tokens(), store.ScopeRead, next, nil)
	expired, gone := call(t, gate, "Bearer "+plaintext), call(t, gate, "Bearer "+revoked.plaintext)
	require.Equal(t, http.StatusForbidden, expired.Code)
	assert.Equal(t, gone.Code, expired.Code, "the same status as a revoked token")
	assert.Equal(t, gone.Body.String(), expired.Body.String(), "and the same text")

	read, err := repo.GetTokenByName(t.Context(), "brief")
	require.NoError(t, err)
	assert.Nil(t, read.LastUsedAt, "a refused call does not move last_used_at")
	assert.Nil(t, read.RevokedAt, "and the gate revokes nothing: the row is as it was written")
}
