package main

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// `capsa token create --webhook URL` names a webhook for the token: the secret is shown once beside the value,
// the listing shows the host alone, and an address the rule refuses is refused naming the rule — never the
// value — and mints nothing. The address is a public literal: the rule asks no resolver for it.

var webhookSecretForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestTokenCreateWebhook(t *testing.T) {
	clearSettings(t)
	scratch(t)
	const address = "https://93.184.216.34/incoming"

	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "hooked", "--webhook", address)
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	secret, ok := got["webhook_secret"].(string)
	require.True(t, ok, out.stdout)
	require.True(t, webhookSecretForm.MatchString(secret), "the shown form: 64 characters of hex")
	assert.Equal(t, "93.184.216.34", got["webhook"].(map[string]any)["host"], "the answer names the host alone")
	assert.Contains(t, got["note"], "shown once")

	// The listing: the host and whether a secret stands — never the secret.
	code, out = runArgs(t, cmdToken, cmdTokenList)
	require.Equal(t, exitOK, code, out.stderr)
	var lines []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &lines), out.stdout)
	require.Len(t, lines, 1, out.stdout)
	assert.Equal(t, map[string]any{"host": "93.184.216.34", "secret": true, "pending": float64(0), "given_up": float64(0)}, lines[0]["webhook"])
	assert.NotContains(t, out.stdout, secret)

	// A refused address: the rule is named, the value is not, and no token was made.
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "never", "--webhook", "https://127.0.0.1/incoming")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "invalid webhook address")
	assert.NotContains(t, out.stderr, "127.0.0.1")
	assert.NotContains(t, out.stdout, "sk-capsa-", "nothing was minted")
	code, _ = runArgs(t, cmdToken, "revoke", flagName, "never")
	assert.Equal(t, exitFail, code, "a refused address mints no token")

	// A token without the read scope is refused the feed at every door, and a webhook is its feed posted: named
	// with one, the rule is named and nothing is minted.
	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "writer", "--scopes", "write", "--webhook", address)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "invalid webhook address: a webhook is the address a change the token may read is posted to")
	assert.NotContains(t, out.stdout, "sk-capsa-", "nothing was minted")
	code, _ = runArgs(t, cmdToken, "revoke", flagName, "writer")
	assert.Equal(t, exitFail, code, "a token without read is given no webhook and mints none")
}
