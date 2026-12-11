package eval

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

func TestNeedlesCutTheIdentifiersOfAQuestion(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"What does CAPSA_FTS_NORM do?", []string{"CAPSA_FTS_NORM"}},
		{"Where is memoryChanges defined, and what is it for?", []string{"memoryChanges"}},
		{"Which document describes OKF-E-101?", []string{"OKF-E-101"}},
		{"How is store.SearchFTS used?", []string{"SearchFTS"}},
		{"What does the documentation say about bge3?", []string{"bge3"}},
		{"What does the MCP server do on 2026-12-06, AI-powered?", nil},
		{"Which document describes the backend?", nil},
	} {
		require.Equal(t, c.want, Needles(c.text), "%q", c.text)
	}
}

func TestRankSubstringPutsTheLiteralConceptsFirst(t *testing.T) {
	answer := []service.Hit{{Path: "a", Ord: 0}, {Path: "b", Ord: 0}, {Path: "c", Ord: 1}, {Path: "c", Ord: 0}}
	matches := []store.Hit{
		{Path: "c", Ord: 0, Text: "t", Score: 1}, {Path: "c", Ord: 1, Score: 1},
		{Path: "z", Ord: 3, Heading: "h", Score: 1},
	}
	got := RankSubstring(answer, matches)
	paths := make([]string, 0, len(got))
	for _, h := range got {
		paths = append(paths, h.Path)
	}
	require.Equal(t, []string{"z", "c", "c", "a"}, paths, "the fresh concept first, then the answer's literal hits in its order, then the rest; the size is the answer's")
	require.Equal(t, "h", got[0].Heading, "a fresh concept comes as its best-matching chunk")

	require.Equal(t, answer, RankSubstring(answer, nil), "no literal match: the answer as it is")
}

func TestParseArmTakesTheSubstringArmsWithoutTheCut(t *testing.T) {
	for _, name := range SubstrArms {
		a, err := ParseArm(name)
		require.NoError(t, err)
		require.True(t, IsSubstring(a.Fusion))
		require.False(t, a.Cut)
	}
	_, err := ParseArm(ArmSubstring + "+" + Cut05)
	require.ErrorIs(t, err, ErrUnknownArm)
}
