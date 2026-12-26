package service

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// Staleness is checked after retrieval. A small page must still see matches
// that would be visible on the largest page of the same search.
type staleCandidates struct {
	store.Store
	hits           []store.Hit
	words, vectors []int
}

func (r *staleCandidates) SearchFTS(_ context.Context, _ string, _ *store.Filter, limit int) ([]store.Hit, error) {
	r.words = append(r.words, limit)
	return slices.Clone(r.hits[:min(limit, len(r.hits))]), nil
}

// BestScores: a test's base has no history of its words, so no search through it names a doubt.
func (r *staleCandidates) BestScores(context.Context, time.Time, string) (map[string][]float32, error) {
	return nil, nil
}

// ConceptMeta and LinkCounts answer the listing's reads with nothing: the test reads a hit's path and its stale flag alone.
func (r *staleCandidates) ConceptMeta(context.Context, []string) ([]store.ConceptMeta, error) {
	return nil, nil
}

func (r *staleCandidates) LinkCounts(context.Context, []string) ([]store.LinkCount, error) {
	return nil, nil
}

func (r *staleCandidates) SearchVector(_ context.Context, _ []float32, _ *store.Filter, limit int) ([]store.Hit, error) {
	r.vectors = append(r.vectors, limit)
	return slices.Clone(r.hits[:min(limit, len(r.hits))]), nil
}

func TestStaleSearchSeesBeyondTheFirstPagePool(t *testing.T) {
	past := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, mode := range []string{ModeWord, ModeVector, ModeHybrid} {
		for _, keep := range []store.StaleFilter{store.StaleOnly, store.StaleExclude} {
			t.Run(mode+"/"+string(keep), func(t *testing.T) {
				r := &staleCandidates{hits: make([]store.Hit, 40)}
				for i := range r.hits {
					h := &r.hits[i]
					h.BundleID = "kb"
					h.ConceptID = int64(i + 1)
					h.Path = fmt.Sprintf("doc-%02d", i)
					h.Score = 1 - float32(i)/100
					if (i < 32) == (keep == store.StaleExclude) {
						if i%2 == 0 {
							h.StaleAfter = &past
						} else {
							h.StaleMalformed = true
						}
					}
				}
				svc := New(r, embedtest.NewFake(store.VectorDim), nil, Config{})
				q := &Query{Text: "harbor", Mode: mode, Stale: keep, Limit: 8, Unlogged: true}
				res, err := svc.Search(t.Context(), &store.Token{BundleIDs: []string{"kb"}}, q)
				require.NoError(t, err)
				assert.Equal(t, 32, res.Filtered)
				require.Len(t, res.Hits, 8)
				for i := range res.Hits {
					assert.Equal(t, fmt.Sprintf("doc-%02d", 32+i), res.Hits[i].Path)
					assert.Equal(t, keep == store.StaleOnly, res.Hits[i].Stale)
				}
				if mode != ModeVector {
					assert.Equal(t, []int{200}, r.words)
				}
				if mode != ModeWord {
					assert.Equal(t, []int{200}, r.vectors)
				}
			})
		}
	}
}

func TestStalePoolIsBoundedByTheConfiguredPage(t *testing.T) {
	svc := New(nil, nil, nil, Config{MaxLimit: 12})
	for _, keep := range []store.StaleFilter{sdk.StaleAny, sdk.StaleNamedAny} {
		assert.Equal(t, 32, svc.search.candidateWidth(modeFTS, &Query{Stale: keep}, 8))
	}
	for _, keep := range []store.StaleFilter{store.StaleExclude, store.StaleOnly} {
		assert.Equal(t, 48, svc.search.candidateWidth(modeFTS, &Query{Stale: keep}, 8))
	}
}
