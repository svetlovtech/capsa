package helixdb

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/require"
)

// probeVecDim is the width of the probe label's vector index: the shipped one.
const probeVecDim = 1024

// probeVec is a vector index on the probe label: cosine over `embedding`.
var probeVec = Index{Name: "probe.vec", Spec: helix.NodeVectorIndex(probeLabel, "embedding", probeVecDim, helix.VectorDistanceCosine)}

// probeVecHit is one row of a vector search's answer: the node's key and its
// distance.
type probeVecHit struct {
	Key      string  `json:"key"`
	Distance float64 `json:"$distance"`
}

// probeVecRow is one of the three probe nodes: a unit vector along the given
// axes.
type probeVecRow struct {
	key string
	vec []float32
}

// probeVecRows is three nodes — along the first axis, along the second, and
// between them — in a fixed order.
func probeVecRows() []probeVecRow {
	axis := func(dims ...int) []float32 {
		v := make([]float32, probeVecDim)
		for _, d := range dims {
			v[d] = 1 / float32(math.Sqrt(float64(len(dims))))
		}
		return v
	}
	return []probeVecRow{{"a", axis(0)}, {"b", axis(1)}, {"c", axis(0, 1)}}
}

// A vector search is keyed by a parameter alone: a stored vector cannot key a
// request from inside it, wherever the source is bound — the expression is
// Null. A search by a stored vector is two requests, the vector read and then
// sent back, and several of them share one request, each under its own
// parameter.
func TestLiveVectorSearchIsKeyedByAParameter(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c, probeVec)
	_, err := c.ensureIndex(ctx, probeVec)
	require.NoError(t, err)
	t.Cleanup(func() { wipeProbe(ctx, t, c, probeVec) })

	rows := probeVecRows()
	for _, row := range rows {
		w := helix.WriteQuery("probe_vec")
		w.VarAs("n", helix.G().AddN(probeLabel, helix.Props{
			helix.Prop(keyProp, helix.ExprVal(row.key)), helix.Prop("embedding", helix.F32Array(row.vec...)),
		}))
		require.NoError(t, c.Exec(ctx, w.Returning(), &map[string]json.RawMessage{}), row.key)
	}

	source := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, helix.ExprVal("a")))
	}
	keyed := helix.ExprInput(helix.ExprProp("embedding"))
	project := func(hits *helix.Traversal) *helix.Traversal { return hits.ValueMap(keyProp, "$distance") }
	within := func(k helix.ParamRef) *helix.Traversal {
		return project(helix.G().NWithLabel(probeLabel).VectorSearchNodesWithin(probeLabel, "embedding", keyed, k))
	}
	for _, shape := range []struct {
		name   string
		before func(q *helix.ReadQueryBuilder)
		hits   func(q *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal
	}{
		{"the source in the traversal that searches", nil, func(_ *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal {
			return project(source().VectorSearchNodes(probeLabel, "embedding", keyed, k))
		}},
		{"the source bound in another answer", func(q *helix.ReadQueryBuilder) {
			q.VarAs("src", source().ValueMap(keyProp))
		}, func(_ *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal { return within(k) }},
		{"a variable named as the property", func(q *helix.ReadQueryBuilder) {
			q.VarAs("embedding", source().Values("embedding"))
		}, func(_ *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal { return within(k) }},
		{"the source by As and Select", nil, func(_ *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal {
			return project(source().As("src").Select("src").VectorSearchNodes(probeLabel, "embedding", keyed, k))
		}},
	} {
		t.Run(shape.name, func(t *testing.T) {
			q := helix.ReadQuery("probe_keyed")
			k := q.ParamI64("k", int64(3))
			if shape.before != nil {
				shape.before(q)
			}
			q.VarAs("hits", shape.hits(q, k))
			err := c.Exec(ctx, q.Returning("hits"), &map[string]json.RawMessage{})
			require.ErrorContains(t, err, "vector search query expression must evaluate to a numeric array, got Null")
		})
	}

	// A parameter keys the search, and the three share one request.
	q := helix.ReadQuery("probe_by_parameter")
	k := q.ParamI64("k", int64(3))
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = fmt.Sprintf("hits%d", i)
		q.VarAs(names[i], project(helix.G().NWithLabel(probeLabel).VectorSearchNodesWithin(probeLabel, "embedding",
			q.ParamArray(fmt.Sprintf("vec%d", i), row.vec, helix.ParamTypeF32()), k)))
	}
	var out map[string]json.RawMessage
	require.NoError(t, c.Exec(ctx, q.Returning(names...), &out))
	hitsOf := func(t *testing.T, name string) []probeVecHit {
		t.Helper()
		var hits []probeVecHit
		require.NoError(t, json.Unmarshal(out[name], &hits), name)
		return hits
	}
	keysOf := func(hits []probeVecHit) []string {
		keys := make([]string, len(hits))
		for i := range hits {
			keys[i] = hits[i].Key
		}
		return keys
	}
	// cosine `$distance` is (1 − cos) / 2: 0 on the node itself, 0.1464 at
	// 45 degrees, 0.5 at a right angle.
	t.Run("the order is by distance", func(t *testing.T) {
		a := hitsOf(t, names[0])
		require.Equal(t, []string{"a", "c", "b"}, keysOf(a))
		require.InDelta(t, 0, a[0].Distance, 1e-6)
		require.InDelta(t, 0.1464, a[1].Distance, 1e-4)
		require.InDelta(t, 0.5, a[2].Distance, 1e-6)
		b := hitsOf(t, names[1])
		require.Equal(t, []string{"b", "c", "a"}, keysOf(b))
	})
	t.Run("an equal distance on both sides", func(t *testing.T) {
		mid := hitsOf(t, names[2])
		require.Len(t, mid, 3)
		require.Equal(t, "c", mid[0].Key)
		require.InDelta(t, 0, mid[0].Distance, 1e-6)
		require.ElementsMatch(t, []string{"a", "b"}, []string{mid[1].Key, mid[2].Key})
		require.InDelta(t, 0.1464, mid[1].Distance, 1e-4)
		require.InDelta(t, 0.1464, mid[2].Distance, 1e-4)
	})
}
