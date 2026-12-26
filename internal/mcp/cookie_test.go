package mcp

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
)

// The pin: /mcp never reads a cookie. A live session — the
// cookie that opens the admin API — carried to the endpoint with no bearer,
// from the console's own origin: the 401 of a missing Authorization header,
// and nothing of the catalog in the answer.
func TestMCPIgnoresTheSessionCookie(t *testing.T) {
	f := newFixture(t)
	const password = "a password long enough"
	_, err := f.svc.Console().AddUser(t.Context(), "admin", "alice", password)
	require.NoError(t, err)
	token, _, err := f.svc.Console().Login(t.Context(), "alice", password, "127.0.0.1")
	require.NoError(t, err)

	e := f.endpoint(t, "") // no bearer
	status, raw := e.post("tools/list", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), map[string]string{
		"Cookie":         bearer.SessionCookie + "=" + token,
		"Sec-Fetch-Site": "same-origin",
	})
	assert.Equal(t, http.StatusUnauthorized, status, raw)
	assert.NotContains(t, raw, "tools", "no catalog is named")
	assert.Contains(t, raw, "Missing or invalid Authorization header")
}
