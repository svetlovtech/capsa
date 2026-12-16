package postgres

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// A key is asked whether it is the zero vector by the sum of its squares, and the squares are made in double
// precision. In float4 the square of a tiny component underflows and that of a large one overflows, and the server
// refused the statement — SQLSTATE 22003 — so the pass stopped for every concept of the page. The server's
// messages, read on the image's PostgreSQL 17 with pgvector (2026-12-16): the sum of the squares over
// [1, 1e-25, 0] is "value out of range: underflow", over [1, 1e30, 0] "value out of range: overflow". Here the
// vectors are 384 wide: not the first width.

// nearNarrow is the unit vector of axis i, dim wide.
func nearNarrow(dim, i int) []float32 {
	v := make([]float32, dim)
	v[i] = 1
	return v
}

func TestAPassMakesEdgesForAKeyOfAComponentFloat4CannotSquare(t *testing.T) {
	const dim = 384
	for _, tc := range []struct {
		name string
		// component is the key's second component: the first axis's, with this beside it.
		component float32
		// nearest is the path of the first edge and its score 1: what a key that keeps its direction gets. The
		// large component has none — measured (2026-12-16), its first edge was the other axis at score 0: the
		// pass is made, and a key of that size is no direction.
		nearest string
	}{
		{name: "a tiny component, whose square underflows", component: 1e-25, nearest: "a"},
		{name: "a large component, whose square overflows", component: 1e30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.NewPG(t).DB(t)
			for _, extension := range []string{"vector", "pg_textsearch"} {
				_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension)
				require.NoError(t, err)
			}
			s, err := NewDim(t.Context(), db, dim)
			require.NoError(t, err)
			ctx := t.Context()
			b, err := s.UpsertBundle(ctx, "near", "near", "", "0.3", json.RawMessage(`{}`))
			require.NoError(t, err)
			nearSeed(t, s, b, "a", nearNarrow(dim, 0))
			nearSeed(t, s, b, "d", nearNarrow(dim, 1))
			key := nearNarrow(dim, 0)
			key[1] = tc.component
			k := nearSeed(t, s, b, "k", key)

			made, _, err := s.NearPass(ctx, nearModel, "", 0)
			require.NoError(t, err)
			assert.Equal(t, 3, made)

			edges, pending, err := s.NearOf(ctx, k, nearModel, 0)
			require.NoError(t, err)
			assert.False(t, pending)
			require.Len(t, edges, 2)
			if tc.nearest != "" {
				// The key keeps its direction: the component is nothing beside the first axis.
				assert.Equal(t, tc.nearest, edges[0].Path)
				assert.InDelta(t, 1, edges[0].Score, 1e-6)
			}
		})
	}
}
