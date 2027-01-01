package api

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token's webhook on the admin API: the mint answers the secret the once beside the value, the listing shows
// the host alone, PUT /tokens/{id}/webhook sets, changes and clears — an administrator's alone — and an
// address the rule refuses is 400 naming the rule, never the value. The address is a public literal: the
// rule asks no resolver for it.

var webhookSecretForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestATokensWebhookOnTheAdminAPI(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	const address = "https://93.184.216.34/incoming"

	r := call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"hooked","scopes":["read"],"webhook":"`+address+`"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	secret, ok := r.obj()["webhook_secret"].(string)
	require.True(t, ok, r.raw)
	require.True(t, webhookSecretForm.MatchString(secret), "the shown form: 64 characters of hex")
	assert.Equal(t, "93.184.216.34", r.obj()["webhook"].(map[string]any)["host"])
	id, ok := r.obj()["id"].(string)
	require.True(t, ok, r.raw)

	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"plain","scopes":["read"]}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.NotContains(t, r.obj(), "webhook", "no webhook asked for: the property is absent")
	assert.NotContains(t, r.obj(), "webhook_secret")

	// The listing: the host alone and whether a secret stands.
	r = call(t, h, methodGET, "/api/admin/tokens", jwt, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	byName := tokensByName(t, r)
	assert.Equal(t, map[string]any{"host": "93.184.216.34", "secret": true, "pending": float64(0), "given_up": float64(0)}, byName["hooked"]["webhook"])
	assert.NotContains(t, byName["plain"], "webhook")
	assert.NotContains(t, r.raw, secret, "the secret is in no listing")

	// An address the rule refuses mints nothing, and the refusal names the rule and not the value.
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"never","scopes":["read"],"webhook":"https://127.0.0.1/incoming"}`)
	require.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.raw, "invalid webhook address")
	assert.NotContains(t, r.raw, "127.0.0.1")
	assert.NotContains(t, tokensByName(t, call(t, h, methodGET, "/api/admin/tokens", jwt, "")), "never")

	// A token without the read scope is refused the feed at every door, and a webhook is that feed posted: the
	// mint answers 400 naming the rule, and nothing is made.
	r = call(t, h, methodPOST, "/api/admin/tokens", jwt, `{"name":"writer","scopes":["write"],"webhook":"`+address+`"}`)
	require.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.Contains(t, r.raw, "invalid webhook address: a webhook is the address a change the token may read is posted to")
	assert.NotContains(t, tokensByName(t, call(t, h, methodGET, "/api/admin/tokens", jwt, "")), "writer")

	// PUT sets and changes: a new secret each time, answered the once.
	r = call(t, h, "PUT", "/api/admin/tokens/"+id+"/webhook", jwt, `{"url":"`+address+`"}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	changed, ok := r.obj()["webhook_secret"].(string)
	require.True(t, ok, r.raw)
	assert.NotEqual(t, secret, changed, "a secret of its own at every change")
	assert.Equal(t, "93.184.216.34", r.obj()["webhook"].(map[string]any)["host"])
	assert.Equal(t, id, r.obj()["id"])

	// Without the admin scope the door is closed; an unknown token is 404.
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, h, "PUT", "/api/admin/tokens/"+id+"/webhook", reader, `{"url":"`+address+`"}`).status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "PUT", "/api/admin/tokens/no-such-id/webhook", jwt, `{"url":"`+address+`"}`).status)

	// A refused address on PUT changes nothing.
	r = call(t, h, "PUT", "/api/admin/tokens/"+id+"/webhook", jwt, `{"url":"https://10.0.0.5/incoming"}`)
	require.Equal(t, http.StatusBadRequest, r.status, r.raw)
	assert.NotContains(t, r.raw, "10.0.0.5")

	// An empty url clears: the view is gone, and no second answer carries the secret.
	r = call(t, h, "PUT", "/api/admin/tokens/"+id+"/webhook", jwt, `{}`)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, true, r.obj()["cleared"])
	assert.NotContains(t, tokensByName(t, call(t, h, methodGET, "/api/admin/tokens", jwt, ""))["hooked"], "webhook")
}

// tokensByName reads a listing's rows by name.
func tokensByName(t *testing.T, r resp) map[string]map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows, ok := r.obj()["tokens"].([]any)
	require.True(t, ok, r.raw)
	byName := map[string]map[string]any{}
	for _, row := range rows {
		m, _ := row.(map[string]any)
		byName[m["name"].(string)] = m
	}
	return byName
}
