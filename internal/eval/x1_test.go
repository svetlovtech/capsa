package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	categoryMulti      = "multi"
	metricR1           = "R@1"
	metricR3           = "R@3"
	metricR5           = "R@5"
	metricR10          = "R@10"
	metricMRR10        = "MRR@10"
	categoryCurrent    = "current"
	categoryParaphrase = "paraphrase"
	figure80           = "80.0"
	figure100          = "100.0"
)

// x1Arms are the three arms of a run kept through the product: the figures of
// each as that run printed them — R@k to one decimal, MRR@10 to three — and R@5
// by category. Aggregates only: the questions and the answers are private.
var x1Arms = []struct {
	file                 string
	r1, r3, r5, r10, mrr string
	byCategory           map[string]string
}{
	{"hx-vectors.json", "51.4", "74.3", figure80, "85.7", "0.641",
		map[string]string{categoryExact: "66.7", categoryMorph: "73.3", categoryParaphrase: "86.7", categoryXling: figure80, categoryMulti: figure100, categoryCurrent: figure80}},
	{"hx-rr3.json", "64.3", "88.6", "90.0", "90.0", "0.761",
		map[string]string{categoryExact: "73.3", categoryMorph: "93.3", categoryParaphrase: "93.3", categoryXling: figure100, categoryMulti: figure100, categoryCurrent: figure80}},
	{"hx-fts.json", "30.0", "50.0", "58.6", "67.1", "0.419",
		map[string]string{categoryExact: "46.7", categoryMorph: "60.0", categoryParaphrase: figure80, categoryXling: "20.0", categoryMulti: figure80, categoryCurrent: "60.0"}},
}

// TestX1KeptAnswers is a check of the scorer, not a figure any document quotes:
// on the three kept answers of the private corpus the figures are the scorer's
// own, to the digit — the three rows above, R@k and MRR — and each rank stands
// rank for rank with the runner's. They are aggregates alone: the questions and
// the answers are private, and not in the tree. X1_KEPT_DIR names the directory
// of the kept answers and X1_QUESTIONS the question set; without them this is a
// skip — not a pass.
func TestX1KeptAnswers(t *testing.T) {
	dir, set := os.Getenv("X1_KEPT_DIR"), os.Getenv("X1_QUESTIONS")
	if dir == "" || set == "" {
		t.Skip("X1_KEPT_DIR and X1_QUESTIONS name the kept answers and the question set: without them this is a skip, not a pass")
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
				metricR1: strconv.FormatFloat(s.R1, 'f', 1, 64), metricR3: strconv.FormatFloat(s.R3, 'f', 1, 64),
				metricR5: strconv.FormatFloat(s.R5, 'f', 1, 64), metricR10: strconv.FormatFloat(s.R10, 'f', 1, 64),
				metricMRR10: strconv.FormatFloat(s.MRR10, 'f', 3, 64),
			}
			require.Equal(t, map[string]string{metricR1: arm.r1, metricR3: arm.r3, metricR5: arm.r5, metricR10: arm.r10, metricMRR10: arm.mrr}, got)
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
