package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	flagPrior  = "--prior"
	priorRRF60 = "rrf-60"
)

// A wrong `--prior` is a usage error, before anything is read or imported.
func TestEvalRunRefusesAPriorItCannotTake(t *testing.T) {
	clearSettings(t)
	scratch(t)
	for _, tc := range [][]string{
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "vector-05"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "use-5"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "use-15"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "use-05"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "links-00,age-20"},
		{cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "links-05", flagArm, priorRRF60},
		{cmdEval, cmdEvalRun, flagBaseline, baselineNoMemory, flagQuestions, fileQuestions, flagPrior, "links-05"},
	} {
		code, out := runArgs(t, tc...)
		require.Equal(t, 2, code, out.stderr)
		assert.Contains(t, out.stderr, "usage", out.stderr)
	}
	// links is fed by nothing: without a split it reaches the endpoint's check, a failure, not a usage error.
	code, out := runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, flagPrior, "links-05")
	require.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "embeddings endpoint", out.stderr)
	code, out = runArgs(t, cmdEval, cmdEvalRun, flagCorpus, "x", flagQuestions, fileQuestions, "--split", "s.json", flagPrior, "use-00")
	require.Equal(t, 1, code, out.stderr)
	assert.Contains(t, out.stderr, "embeddings endpoint", out.stderr)
}
