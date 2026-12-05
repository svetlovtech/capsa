package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// x1Arms are X1's three arms through the product on the graph (2026-12-05;
// docs/eval/helixdb.md, run/reports/X1.md): the figures of each, as its
// report prints them — R@k to one decimal, MRR@10 to three — and R@5 by
// category. Aggregates only: the questions and the answers are private.
var x1Arms = []struct {
	file                 string
	r1, r3, r5, r10, mrr string
	byCategory           map[string]string
}{
	{"hx-vectors.json", "51.4", "74.3", "80.0", "85.7", "0.641",
		map[string]string{"exact": "66.7", "morph": "73.3", "paraphrase": "86.7", "xling": "80.0", "multi": "100.0", "current": "80.0"}},
	{"hx-rr3.json", "64.3", "88.6", "90.0", "90.0", "0.761",
		map[string]string{"exact": "73.3", "morph": "93.3", "paraphrase": "93.3", "xling": "100.0", "multi": "100.0", "current": "80.0"}},
	{"hx-fts.json", "30.0", "50.0", "58.6", "67.1", "0.419",
		map[string]string{"exact": "46.7", "morph": "60.0", "paraphrase": "80.0", "xling": "20.0", "multi": "80.0", "current": "60.0"}},
}

// TestX1KeptAnswers is the check `capsa eval run` shipped on: the scorer on
// X1's three kept answers gives X1's three rows, R@k and MRR to the digit the
// report printed, rank for rank with the runner's own. The files are private
// and not in the tree: X1_KEPT_DIR names the directory of the kept answers
// and X1_QUESTIONS the question set. Without them this is a skip — not a pass.
func TestX1KeptAnswers(t *testing.T) {
	dir, set := os.Getenv("X1_KEPT_DIR"), os.Getenv("X1_QUESTIONS")
	if dir == "" || set == "" {
		t.Skip("X1_KEPT_DIR and X1_QUESTIONS name X1's kept answers and the question set: without them this is a skip, not a pass")
	}
	qs, err := LoadQuestions(set)
	require.NoError(t, err)
	for _, arm := range x1Arms {
		t.Run(arm.file, func(t *testing.T) {
			hits, err := LoadArm(filepath.Join(dir, arm.file))
			require.NoError(t, err)
			s, err := Score(qs, hits)
			require.NoError(t, err)
			require.Equal(t, 75, s.Questions)
			require.Equal(t, 70, s.Answerable)
			require.Equal(t, 5, s.Negative)
			require.Equal(t, 5, s.NegativesReturned)
			got := map[string]string{
				"R@1": strconv.FormatFloat(s.R1, 'f', 1, 64), "R@3": strconv.FormatFloat(s.R3, 'f', 1, 64),
				"R@5": strconv.FormatFloat(s.R5, 'f', 1, 64), "R@10": strconv.FormatFloat(s.R10, 'f', 1, 64),
				"MRR@10": strconv.FormatFloat(s.MRR10, 'f', 3, 64),
			}
			require.Equal(t, map[string]string{"R@1": arm.r1, "R@3": arm.r3, "R@5": arm.r5, "R@10": arm.r10, "MRR@10": arm.mrr}, got)
			byCat := map[string]string{}
			for _, c := range s.ByCategory {
				byCat[c.Category] = strconv.FormatFloat(c.R5, 'f', 1, 64)
			}
			require.Equal(t, arm.byCategory, byCat)
			// Rank for rank with the runner's own (evalrun.py wrote both).
			raw, err := os.ReadFile(filepath.Join(dir, arm.file))
			require.NoError(t, err)
			var kept struct {
				Rank map[string]int `json:"rank"`
			}
			require.NoError(t, json.Unmarshal(raw, &kept))
			require.Len(t, kept.Rank, len(s.Ranks))
			differ := 0
			for id, r := range s.Ranks {
				if kept.Rank[id] != r {
					differ++
				}
			}
			require.Zero(t, differ, "questions whose rank differs from the runner's own")
		})
	}
}
