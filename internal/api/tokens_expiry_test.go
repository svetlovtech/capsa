package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// POST /api/admin/tokens takes expires_at, RFC 3339; the answer and the listing carry it, absent when a token has
// none. A moment that has passed, or one in another form, is 400 and mints nothing.
func TestTokensRouteCarriesALife(t *testing.T) {
	_, h, jwt := adminAPI(t)
	at := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	r := call(t, h, methodPOST, "/api/admin/tokens", jwt, fmt.Sprintf(`{"name":"brief","scopes":["read"],"expires_at":%q}`, at.Format(time.RFC3339)))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Equal(t, at.Format(time.RFC3339), r.obj()["expires_at"], "the answer says when the token runs out")

	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"plain","scopes":["read"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.NotContains(t, r.obj(), "expires_at", "no life asked for: the property is absent")

	for name, body := range map[string]string{
		"a moment that has passed": `{"name":"late","scopes":["read"],"expires_at":"2020-01-01T00:00:00Z"}`,
		"a date alone":             `{"name":"late","scopes":["read"],"expires_at":"2030-01-01"}`,
		"another form":             `{"name":"late","scopes":["read"],"expires_at":"in a month"}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := call(t, h, methodPOST, "/api/admin/tokens", jwt, body)
			require.Equal(t, http.StatusBadRequest, r.status, r.raw)
			assert.NotContains(t, r.raw, "in a month", "what was sent is not repeated in the answer")
		})
	}

	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows, ok := r.obj()["tokens"].([]any)
	require.True(t, ok, r.raw)
	byName := map[string]map[string]any{}
	for _, row := range rows {
		m, _ := row.(map[string]any)
		byName[m["name"].(string)] = m
	}
	require.Len(t, byName, 3, "the admin, the brief and the plain one: nothing was minted under a refused moment")
	assert.Equal(t, at.Format(time.RFC3339), byName["brief"]["expires_at"], "the listing shows when the token runs out")
	assert.NotContains(t, byName["plain"], "expires_at")
}
