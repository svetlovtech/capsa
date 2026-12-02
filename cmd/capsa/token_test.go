package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenCommands(t *testing.T) {
	clearSettings(t)
	scratch(t)

	code, out := runArgs(t, "token", "create", "--name", "agent", "--scopes", "read, write")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	token, _ := got["token"].(string)
	assert.Contains(t, token, "mem_", "the secret is shown once, with its prefix")
	assert.Equal(t, "agent", got["name"])
	assert.Equal(t, []any{"read", "write"}, got["scopes"], "the comma-separated list is split")
	assert.Nil(t, got["bundles"], "no restriction")
	assert.Contains(t, got["note"], "shown once")

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"a name is unique", []string{"token", "create", "--name", "agent"}, "token create:"},
		{"an unknown scope", []string{"token", "create", "--name", "x", "--scopes", "root"}, "unknown scope"},
		{"a bundle that does not exist", []string{"token", "create", "--name", "x", "--bundles", "ghost"}, "bundle not found"},
		{"no name", []string{"token", "create", "--name", " "}, "token name must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, exitFail, code)
			assert.Empty(t, out.stdout, "nothing is printed as a result")
			assert.Contains(t, out.stderr, tt.want)
		})
	}

	code, out = runArgs(t, "token", "revoke", "--name", "agent")
	assert.Equal(t, exitOK, code, "revoking twice is not an error, as for the API")
	assert.Equal(t, map[string]any{"revoked": "agent"}, mustJSON(t, out))

	code, out = runArgs(t, "token", "revoke", "--name", "nobody")
	assert.Equal(t, exitFail, code, "a name that was never issued is not found")
	assert.Contains(t, out.stderr, "token revoke:")
	assert.Contains(t, out.stderr, "not found")

	code, out = runArgs(t, "token", "revoke")
	assert.Equal(t, exitFail, code, "no name: nothing to revoke")
	assert.Contains(t, out.stderr, "token revoke:")
}
