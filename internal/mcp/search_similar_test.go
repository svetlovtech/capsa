package mcp

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/teststore"

	"github.com/svetlovtech/capsa/internal/service"
)

// The nearest words answer when the words find none, and the tool's answer says so: its fallback is "similar"
// then, and absent when a search answered.
func TestSearchAnswerNamesTheNearestWords(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	f := newFixtureWith(t, repo, svc)
	repo.SetNormalisedWords(true)
	f.put(t, "kb", "a", "---\ntype: Note\n---\nnightly backup of the vault\n")
	e := f.endpoint(t, f.plain[tokenWriter])

	out := e.must(toolMemorySearch, `{"bundle":"kb","query":"vauult","mode":"word"}`)
	assert.Equal(t, "similar", out["fallback"], "the answer says the fallback answered")
	assert.NotContains(t, out, "fallback_reason", "nothing failed: no reason is named")
	hits, ok := out["hits"].([]any)
	require.True(t, ok)
	assert.Len(t, hits, 1)

	out = e.must(toolMemorySearch, `{"bundle":"kb","query":"vault","mode":"word"}`)
	assert.NotContains(t, out, "fallback", "a search's answer names no fallback")
	hits, ok = out["hits"].([]any)
	require.True(t, ok)
	assert.Len(t, hits, 1)
}
