package mcp

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// memory_whoami says when this token runs out, and says nothing of a life for a token that lives until it is
// revoked. Never the value.
func TestWhoamiTellsTheLife(t *testing.T) {
	f := newFixture(t)
	srv := New(f.svc, &Options{Version: baseVersion, Instructions: "a", Groups: []string{GroupMemory}})
	assert.NotContains(t, f.served(t, srv, f.plain[tokenReader]).must(toolMemoryWhoami, `{}`), "expires_at",
		"no life: the property is absent")

	at := time.Now().Add(time.Hour).Truncate(time.Second)
	plain, _, err := f.svc.Tokens().CreateTokenWithExpiry(t.Context(), testCompany, "brief", []string{store.ScopeRead}, nil, nil, &at)
	require.NoError(t, err)
	who := f.served(t, srv, plain).must(toolMemoryWhoami, `{}`)
	assert.Equal(t, at.Format(time.RFC3339), who["expires_at"], "the moment, RFC 3339")
	assert.Equal(t, "brief", who["name"])
	raw, err := json.Marshal(who)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), plain, "never the value")
}
