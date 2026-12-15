package eval

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// The source corpus can be imported under a different slug. Other bundles compete for
// places, even when they hold the same relative path.
func TestScoreAcrossBundles(t *testing.T) {
	const id = "q"
	qs := []Question{{ID: id, Gold: []string{"source/plan.md"}}}
	for _, tc := range []struct {
		name    string
		bundles []string
		rank    int
	}{
		{"target", []string{"north"}, 1},
		{"wrong bundle", []string{"south"}, 0},
		{"two chunks of the other file", []string{"south", "south", "north"}, 2},
		{"two other files", []string{"south", "west", "north"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := newReport(&Options{Mode: ModeHybrid})
			rep.Corpus.Slug = "north"
			a := asked{arm: make(map[string]Hits)}
			res := &service.Result{Mode: ModeHybrid}
			for _, b := range tc.bundles {
				res.Hits = append(res.Hits, service.Hit{Bundle: b, Path: "plan"})
			}
			a.keep(res, &Question{ID: id}, rep)
			rep.raw = a.arm
			path := filepath.Join(t.TempDir(), "hits.json")
			require.NoError(t, WriteRaw(path, rep))
			again, err := LoadArm(path)
			require.NoError(t, err)
			for _, arm := range []map[string]Hits{a.arm, again} {
				got, err := Score(qs, arm)
				require.NoError(t, err)
				assert.Equal(t, tc.rank, got.Ranks[id])
				want := 0.0
				if tc.rank > 0 {
					want = 100 / math.Log2(float64(tc.rank+1))
				}
				assert.InDelta(t, want, ndcg10(qs, arm, nil).All, 0.051)
			}
		})
	}
}
