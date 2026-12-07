package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bundles row carries the queue and the date (step U1j): /bundles
// answers, with the indexing's counts, how many of a bundle's episodes wait
// and when the bundle was made — every bundle in one answer.
func TestAdminBundlesCarryTheQueueAndTheDate(t *testing.T) {
	svc, h, admin, _ := inboxAPI(t, nil)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	for _, slug := range []string{slugOps, "empty"} {
		r := call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q,"title":%q}`, slug, slug))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	for i := range 2 {
		_, err = svc.Remember(t.Context(), tok, slugOps, fmt.Sprintf("note %d", i))
		require.NoError(t, err)
	}

	r := call(t, h, methodGET, "/api/admin/bundles", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.body.([]any)
	require.Len(t, list, 2)
	bySlug := map[string]map[string]any{}
	for _, item := range list {
		row := item.(map[string]any)
		bySlug[row["slug"].(string)] = row
	}
	assert.InDelta(t, float64(2), bySlug[slugOps]["episodes_waiting"], 0)
	assert.InDelta(t, float64(0), bySlug["empty"]["episodes_waiting"], 0, "a bundle nothing waits under has no object: zero")
	for slug, row := range bySlug {
		assert.Regexp(t, `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}`, row["created_at"], "%s: the server's time of the making", slug)
		for _, key := range []string{"concepts", "chunks", "indexed", "pending_chunks"} {
			assert.Contains(t, row, key, "the indexing's counts stay on the row")
		}
	}
}

// A token's secret and its hash reach no log line — not at the mint, not at
// a search made with it, not at the revoke — and no answer but the mint's
// carries the plaintext; the listing shows a prefix and when the token was
// used last (a search moves it), never the hash.
func TestAdminTokenRoutesLogNoSecret(t *testing.T) {
	svc, h, admin, logs := inboxAPI(t, nil)
	r := call(t, h, methodPOST, "/api/admin/tokens", admin, `{"name":"agent","scopes":["read","admin"],"bundles":[]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	body := r.obj()
	plaintext, _ := body["token"].(string)
	require.True(t, strings.HasPrefix(plaintext, "mem_"), "minted once")
	sum := sha256.Sum256([]byte(plaintext))
	hash := hex.EncodeToString(sum[:])
	id, _ := body["id"].(string)
	require.NotEmpty(t, id)

	// A search made with it: a search moves last_used_at — the time the
	// listing answers, with its age for the screen.
	s := call(t, h, methodGET, "/api/admin/search?q=anything&mode=word", plaintext, "")
	require.Equal(t, http.StatusOK, s.status, s.raw)
	assert.NotContains(t, s.raw, plaintext)
	r = call(t, h, methodGET, "/api/admin/tokens", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	tokens, _ := r.obj()["tokens"].([]any)
	var row map[string]any
	for _, item := range tokens {
		if m := item.(map[string]any); m["name"] == "agent" {
			row = m
		}
	}
	require.NotNil(t, row, "the minted token is listed")
	assert.Contains(t, row, "last_used_at", "a search made with it: the time is in the answer")
	assert.NotContains(t, row, "token_hash", "the hash is never serialized")
	for _, secret := range []string{plaintext, hash, plaintext[12:]} {
		assert.NotContains(t, r.raw, secret, "the listing carries a secret")
	}
	assert.NotContains(t, r.raw, "token_hash")

	r = call(t, h, "DELETE", "/api/admin/tokens/"+id, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, map[string]any{"revoked": id}, r.body)
	_, err := svc.Authenticate(t.Context(), plaintext)
	require.Error(t, err, "revoked: the bearer is refused")

	// The mint's answer carried the plaintext; no line of the log does.
	for _, secret := range []string{plaintext, hash, plaintext[12:]} {
		assert.NotContains(t, logs.String(), secret, "the mint and the revoke logged a secret")
	}
}
