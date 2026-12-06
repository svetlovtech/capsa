package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A wrong `--prior` is a usage error, before anything is read or imported:
// a name or a λ that is not the grid's; use and age without the split that
// names their dev half; a prior beside a fusion or a baseline.
func TestEvalRunRefusesAPriorItCannotTake(t *testing.T) {
	clearSettings(t)
	scratch(t)
	for _, tc := range [][]string{
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "vector-05"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "use-5"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "use-15"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "use-05"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "links-00,age-20"},
		{"eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "links-05", "--arm", "rrf-60"},
		{"eval", "run", "--baseline", "no-memory", "--questions", "q.json", "--prior", "links-05"},
	} {
		code, out := runArgs(t, tc...)
		require.Equal(t, 2, code, out.stderr)
		assert.Contains(t, out.stderr, "usage", out.stderr)
	}
	// links reads the answer's concepts and is fed by nothing: without a
	// split it goes on to the door's own check — the endpoint — and that
	// is a failure, not a usage error.
	code, out := runArgs(t, "eval", "run", "--corpus", "x", "--questions", "q.json", "--prior", "links-05")
	require.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "embeddings endpoint", out.stderr)
	code, out = runArgs(t, "eval", "run", "--corpus", "x", "--questions", "q.json", "--split", "s.json", "--prior", "use-00")
	require.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "embeddings endpoint", out.stderr)
}
