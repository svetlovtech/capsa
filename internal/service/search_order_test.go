package service

import (
	"encoding/json"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// tieBody is the text of the concepts that tie by construction: the same title and the same words, so the fake's
// vector is one and the word search's rank is one.
const tieBody = "---\ntype: Note\ntitle: Harbor\n---\n# Harbor\n\nThe harbor keeps every ship. A ship leaves the harbor at dawn.\n"

// seedTies stores three concepts of one text in paths whose order is not the order they are written in, the same
// text once more in a bundle whose slug sorts after the first's, and one concept apart from them by its text.
func seedTies(t *testing.T, svc *Service) {
	t.Helper()
	writer := token(t, svc, store.ScopeWrite)
	for _, c := range []struct{ slug, path, body string }{
		{"kb", "notes/zeta", tieBody},
		{"kb", "notes/alpha", tieBody},
		{"kb", "notes/mid", tieBody},
		{"kb", "notes/apart", "---\ntype: Note\ntitle: Dock\n---\n# Dock\n\nA dock is a harbor's cousin, far from the harbor.\n"},
		{"zz", "notes/aaaa", tieBody},
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, c.slug, c.path, c.body)
		require.NoError(t, err)
	}
}

// tieService is the service over a store with the normalised words on: the nearest words answer only with it.
func tieService(t *testing.T) *Service {
	t.Helper()
	repo := teststore.Store(t)
	repo.SetNormalisedWords(true)
	return New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), Config{})
}

// hitPathsOf is the answer's order as a client reads it: the bundle and the path of every hit.
func hitPathsOf(res *Result) []string {
	out := make([]string, 0, len(res.Hits))
	for i := range res.Hits {
		h := &res.Hits[i]
		out = append(out, h.Bundle+"/"+h.Path)
	}
	return out
}

// Twenty answers of one fixture and one question are one answer, byte for byte, in every mode — the hybrid, each
// leg, and the nearest words that stand in when the words find nothing.
func TestSearchAnswersOneOrderForOneQuestion(t *testing.T) {
	svc := tieService(t)
	seedTies(t, svc)
	reader := token(t, svc, store.ScopeRead)
	for _, tc := range []struct{ name, mode, text string }{
		{"vector", ModeVector, "harbor"},
		{"word", ModeWord, "harbor"},
		{"hybrid", ModeHybrid, "harbor"},
		{"similar", ModeWord, "harbour"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var first []byte
			for range 20 {
				res, err := svc.Search(t.Context(), reader, &Query{Text: tc.text, Limit: 8, Mode: tc.mode})
				require.NoError(t, err)
				got, err := json.Marshal(res.Hits)
				require.NoError(t, err)
				if first == nil {
					first = got
					continue
				}
				assert.JSONEq(t, string(first), string(got))
			}
			require.NotNil(t, first)
		})
	}
}

// A tie is broken by the path, in every mode and at the page's edge: the concepts of one text — one distance, one
// rank, one fused share, one similarity — answer in the order of their paths, the bundle's slug first, and a page
// narrower than the tie is its first rows by that order. Written as they are here, in another order than their
// paths', they stood by their concept's id before: the row a narrow page took from the tie was the plan's.
func TestSearchBreaksATieByThePath(t *testing.T) {
	svc := tieService(t)
	seedTies(t, svc)
	reader := token(t, svc, store.ScopeRead)
	ties := []string{"kb/notes/alpha", "kb/notes/mid", "kb/notes/zeta", "zz/notes/aaaa"}
	for _, tc := range []struct {
		name, mode, text string
		want             []string
	}{
		{"vector", ModeVector, "harbor", append(slices.Clone(ties), "kb/notes/apart")},
		{"word", ModeWord, "harbor", append(slices.Clone(ties), "kb/notes/apart")},
		{"hybrid", ModeHybrid, "harbor", append(slices.Clone(ties), "kb/notes/apart")},
		// The nearest words: five at one similarity, the path's order — and an answer of them alone names the
		// first three of it (nearestOnly).
		{"similar", ModeWord, "harbour", []string{"kb/notes/alpha", "kb/notes/apart", "kb/notes/mid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := svc.Search(t.Context(), reader, &Query{Text: tc.text, Limit: 8, Mode: tc.mode})
			require.NoError(t, err)
			assert.Equal(t, tc.want, hitPathsOf(res))
			// A page of the tie's first rows: one, two and three wide.
			for _, n := range []int{1, 2, 3} {
				res, err := svc.Search(t.Context(), reader, &Query{Text: tc.text, Limit: n, Mode: tc.mode})
				require.NoError(t, err)
				assert.Equal(t, tc.want[:n], hitPathsOf(res), "limit %d", n)
			}
		})
	}
}
