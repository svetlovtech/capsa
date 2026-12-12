package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --expires gives a token its life, a number and one of the clock's units. A wrong form is a usage error before
// anything is minted; the answer and the listing say when a token runs out, and nothing is said of one without a life.
func TestTokenCreateExpires(t *testing.T) {
	clearSettings(t)
	scratch(t)

	code, out := runArgs(t, cmdToken, cmdTokenCreate, flagName, "brief", "--expires", "30d")
	require.Equal(t, exitOK, code, out.stderr)
	expires, err := time.Parse(time.RFC3339, mustJSON(t, out)["expires_at"].(string))
	require.NoError(t, err)
	assert.Equal(t, time.UTC, expires.Location())
	assert.WithinDuration(t, time.Now().Add(30*24*time.Hour), expires, time.Minute)

	code, out = runArgs(t, cmdToken, cmdTokenCreate, flagName, "plain")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, mustJSON(t, out), "expires_at", "no life asked for: the property is absent")

	for _, form := range []string{"soon", "30", "0d", "-1h", "12hm", "1y", "d", "NaNh"} {
		code, _ := runArgs(t, cmdToken, cmdTokenCreate, flagName, "never", "--expires", form)
		require.Equal(t, exitUsage, code, "%q is not a life", form)
	}

	code, out = runArgs(t, cmdToken, cmdTokenList)
	require.Equal(t, exitOK, code, out.stderr)
	rows := mustJSONArray(t, out)
	require.Len(t, rows, 2, "nothing was minted under a wrong form")
	byName := map[string]map[string]any{}
	for _, row := range rows {
		byName[row["name"].(string)] = row
	}
	assert.Contains(t, byName, "brief")
	assert.NotContains(t, byName["plain"], "expires_at", "the listing says nothing of a token without a life")
}

// TestTokenLife reads the units the flag takes, and refuses the rest with errExpiryForm.
func TestTokenLife(t *testing.T) {
	padded := " " + "7d" + " " // a value a shell padded
	for in, want := range map[string]time.Duration{
		"":     0,
		"30d":  30 * 24 * time.Hour,
		"12h":  12 * time.Hour,
		"90m":  90 * time.Minute,
		"45s":  45 * time.Second,
		"1.5d": 36 * time.Hour,
		padded: 7 * 24 * time.Hour,
	} {
		got, err := tokenLife(in)
		require.NoError(t, err, "%q", in)
		assert.Equal(t, want, got, "%q", in)
	}
	for _, form := range []string{"0", "0h", "-5m", "1e", "Infh", "1hh"} {
		_, err := tokenLife(form)
		require.ErrorIs(t, err, errExpiryForm, "%q", form)
	}
}
