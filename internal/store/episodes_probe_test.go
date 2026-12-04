package store

// The measurements the episode family's design rests on (E1, 2026-12-04):
// what the engine answers to the shapes episodes.go sends. Each test pins a
// shape — the answer's form, a refusal, a value — and logs its cost; a cost
// is never asserted (rule 12: no timing).

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// unit returns a unit vector along axis i.
func unit(i int) []float32 {
	v := make([]float32, VectorDim)
	v[i] = 1
	return v
}

// episodeSource is the label's nodes of the bundle that wait: the three
// equality filters every episode page and count stands on.
func episodeSource(b *Bundle, preds ...helix.SourcePredicate) helix.SourcePredicate {
	all := append([]helix.SourcePredicate{
		helix.SourceEq("bundle_id", literal(b.ID)), helix.SourceEq("pending", true),
	}, preds...)
	return helix.SourceAnd(all...)
}

// literal is a string as a source predicate's inline value takes it.
func literal(s string) any { return s }

// probeEpisodes writes n waiting episodes of the bundle by raw creates, seq
// from 1 — the graph a deep page is measured on. The first embedded of them
// carry a vector along axis 0, made by "m".
func probeEpisodes(t *testing.T, r *Repo, b *Bundle, n, embedded int) {
	t.Helper()
	const per = 300
	for from := 0; from < n; from += per {
		w := newWrite("seed_episodes")
		for i := from; i < min(from+per, n); i++ {
			name := fmt.Sprintf("e%d", i)
			props := helix.Props{
				helix.Prop("bundle", w.Str("_b"+name, b.Slug)), helix.Prop("bundle_id", w.Str("_i"+name, b.ID)),
				helix.Prop("content", w.Str("_c"+name, "note")), helix.Prop("actor", helix.ExprVal("agent")),
				helix.Prop("happened_at", helix.ExprTimestamp()), helix.Prop("seq", helix.F64(float64(i+1))),
				helix.Prop("pending", helix.ExprVal(true)), helix.Prop("embedded", helix.ExprVal(i < embedded)),
			}
			if i < embedded {
				props = append(props, helix.Prop("embedding", unit(0)), helix.Prop("embedding_model", helix.ExprVal("m")))
			}
			w.Bind(name, helix.G().AddN(helixdb.LabelEpisode, props))
		}
		mustSend(t, r, w)
	}
}

// probeCount is the engine's count() over a source: what CountEpisodeQueue
// and CountWaitingEpisodes send. It answers the number and the raw answer.
func probeCount(ctx context.Context, r *Repo, source helix.SourcePredicate) (int64, json.RawMessage, error) {
	q := helix.ReadQuery("probe_count")
	q.VarAs("n", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).Count())
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("n"), &out); err != nil {
		return 0, nil, err
	}
	raw := out["n"]
	var one int64
	if err := json.Unmarshal(raw, &one); err == nil {
		return one, raw, nil
	}
	var many []int64
	if err := json.Unmarshal(raw, &many); err != nil || len(many) != 1 {
		return 0, raw, fmt.Errorf("count() answered %s", raw)
	}
	return many[0], raw, nil
}

func TestProbeEpisodeCountAndPages(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	probeEpisodes(t, r, b, 1200, 300)

	start := time.Now()
	n, raw, err := probeCount(ctx, r, episodeSource(b, helix.SourceEq("embedded", true)))
	require.NoError(t, err)
	assert.Equal(t, int64(300), n, "count() over bundle_id, pending and embedded")
	t.Logf("count() of 300 among 1200: %v, answered %s", time.Since(start), raw)
	start = time.Now()
	n, raw, err = probeCount(ctx, r, helix.SourceEq("pending", true))
	require.NoError(t, err)
	assert.Equal(t, int64(1200), n)
	t.Logf("count() of 1200 by pending: %v, answered %s", time.Since(start), raw)

	start = time.Now()
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", b.ID).After("seq", 0).Desc("seq").Limit(50).
		Props("seq", "content", "actor", "happened_at"))
	require.NoError(t, err)
	require.Len(t, rows, 50)
	assert.Equal(t, int64(1200), rows[0].Int64("seq"), "the newest first")
	t.Logf("newest 50 of 1200: %v", time.Since(start))

	for _, after := range []int64{0, 600, 1150} {
		start = time.Now()
		rows, err = r.Rows(ctx, NewPage(helixdb.LabelEpisode).After("seq", after).
			Where(helix.SourceEq("bundle_id", literal(b.ID))).Where(helix.SourceEq("pending", true)).Asc("seq").Limit(51).
			Props("seq", "content", "actor", "happened_at", "embedding", "embedding_model"))
		require.NoError(t, err)
		require.Len(t, rows, min(51, int(1200-after)))
		assert.Equal(t, after+1, rows[0].Int64("seq"))
		require.NoError(t, rows[0].Err())
		t.Logf("queue page after %d: %v (first: embedding %v, model %q)", after, time.Since(start), rows[0].Has("embedding"), rows[0].Str("embedding_model"))
	}

	ids := make([]int64, 0, 200)
	for i := 1000; i < 1200; i++ {
		ids = append(ids, int64(i))
	}
	start = time.Now()
	rows, err = r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", b.ID).InInts("seq", ids).Props("seq"))
	require.NoError(t, err)
	assert.Len(t, rows, 200, "200 ids of the bundle")
	t.Logf("is_in of 200 ids: %v", time.Since(start))
	start = time.Now()
	row, found, err := r.One(ctx, helixdb.LabelEpisode, "seq", 3, "seq", "content")
	require.NoError(t, err)
	require.True(t, found, "an i64 parameter finds an f64 seq")
	assert.Equal(t, int64(3), row.Int64("seq"))
	t.Logf("one eq on seq (i64 param, f64 key): %v", time.Since(start))
	rows, err = r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", b.ID).InInts("seq", nil).Props("seq"))
	require.NoError(t, err)
	assert.Empty(t, rows, "an empty parameter list answers no rows")
}

// episodeCounter grows the episode counter under the lane: the five entries
// of CounterIf, with names of this family's own. It answers the variable of
// the counter (the node, once bumped) and of the fresh counter (the first
// write makes it at 1): a node created from either reads the counter's value.
func episodeCounter(w *writeBatch, lane string) (counter, fresh string) {
	name := w.Str("_ec", helixdb.EpisodeCounter)
	w.Bind("ec", helix.G().NWithLabelWhere(helixdb.LabelCounter, helix.SourceEq("name", name)))
	w.When("ecl", lane, helix.G().N(helix.NodeVar("ec")).Limit(1))
	w.When("ecb", "ecl", helix.G().N(helix.NodeVar("ec")).SetProperty("value", helix.ExprProp("value").Add(helix.ExprVal(int64(1)))))
	w.Unless("ecn", "ec", helix.G().N(helix.NodeVar(lane)).Limit(1))
	w.When("ecf", "ecn", helix.G().AddN(helixdb.LabelCounter, helix.Props{helix.Prop("name", name), helix.Prop("value", helix.F64(1))}))
	return "ec", "ecf"
}

// probeSeq is the seq of the created episode, from the entry that ran.
func probeSeq(ans *Answer) (seq int64, ok bool) {
	for _, name := range []string{"s1", "s2"} {
		rows, err := ans.Rows(name)
		if err == nil && len(rows) > 0 {
			return rows[0].Int64("seq"), true
		}
	}
	return 0, false
}

// TestProbeEpisodeInsert is the shape of InsertEpisode: the bundle's lookup
// as the lane, the episode counter grown inside the request, the node
// created from the counter's — the one bumped or the one just made — and
// its seq read back; the edge from the bundle; an unknown bundle writes
// nothing, not even the counter.
func TestProbeEpisodeInsert(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	for want := int64(1); want <= 3; want++ {
		w := newWrite("insert_episode")
		w.Lookup("b", helixdb.LabelBundle, "id", w.Str("_id", b.ID))
		counter, fresh := episodeCounter(w, "b")
		props := helix.Props{
			helix.Prop("bundle", w.Str("_slug", b.Slug)), helix.Prop("bundle_id", w.Str("_bid", b.ID)),
			helix.Prop("content", w.Str("_content", "note")), helix.Prop("actor", w.Str("_actor", "agent")),
			helix.Prop("happened_at", helix.ExprTimestamp()), helix.Prop("seq", helix.ExprInput(helix.ExprProp("value"))),
			helix.Prop("pending", helix.ExprVal(true)), helix.Prop("embedded", helix.ExprVal(false)),
		}
		w.When("e1", "ecb", helix.G().N(helix.NodeVar(counter)).AddN(helixdb.LabelEpisode, props))
		w.When("e2", "ecf", helix.G().N(helix.NodeVar(fresh)).AddN(helixdb.LabelEpisode, props))
		w.Edge("x1", "e1", "b", helixdb.EdgeHasEpisode, "e1", nil)
		w.Edge("x2", "e2", "b", helixdb.EdgeHasEpisode, "e2", nil)
		w.Project("s1", "e1", "seq")
		w.Project("s2", "e2", "seq")
		ans, err := r.Send(ctx, w)
		require.NoError(t, err)
		seq, ok := probeSeq(ans)
		require.True(t, ok, "the episode was created (bumped: %v, fresh: %v)", ans.Has("ecb"), ans.Has("ecf"))
		assert.Equal(t, want, seq)
		assert.Equal(t, 1, ans.Len("x1")+ans.Len("x2"), "one edge from the bundle")
		t.Logf("insert #%d: bumped %v fresh %v", want, ans.Has("ecb"), ans.Has("ecf"))
	}

	w := newWrite("insert_episode")
	w.Lookup("b", helixdb.LabelBundle, "id", w.Str("_id", "00000000-0000-0000-0000-000000000000"))
	counter, fresh := episodeCounter(w, "b")
	only := helix.Props{helix.Prop("seq", helix.ExprInput(helix.ExprProp("value")))}
	w.When("e1", "ecb", helix.G().N(helix.NodeVar(counter)).AddN(helixdb.LabelEpisode, only))
	w.When("e2", "ecf", helix.G().N(helix.NodeVar(fresh)).AddN(helixdb.LabelEpisode, only))
	w.Project("s1", "e1", "seq")
	w.Project("s2", "e2", "seq")
	ans, err := r.Send(ctx, w)
	require.NoError(t, err)
	assert.False(t, ans.Has("b"))
	_, ok := probeSeq(ans)
	assert.False(t, ok, "no episode")
	row, found, err := r.One(ctx, helixdb.LabelCounter, "name", helixdb.EpisodeCounter, "value")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(3), row.Int64("value"), "the counter did not move")
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelEpisode))
}

// TestProbeEpisodeVector is the backlog's vector search: the candidates are
// a filtered source, the search ranks within them, $distance is (1 − cos)/2,
// and a removed vector leaves the index.
func TestProbeEpisodeVector(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	w := newWrite("vectors")
	for i, axis := range []int{0, 0, 1} {
		name := fmt.Sprintf("e%d", i)
		w.Bind(name, helix.G().AddN(helixdb.LabelEpisode, helix.Props{
			helix.Prop("bundle", w.Str("_s"+name, b.Slug)), helix.Prop("bundle_id", w.Str("_i"+name, b.ID)),
			helix.Prop("content", w.Str("_c"+name, "note")), helix.Prop("actor", helix.ExprVal("agent")),
			helix.Prop("happened_at", helix.ExprTimestamp()), helix.Prop("seq", helix.F64(float64(i+1))),
			helix.Prop("pending", helix.ExprVal(true)), helix.Prop("embedded", helix.ExprVal(true)),
			helix.Prop("embedding", unit(axis)), helix.Prop("embedding_model", helix.ExprVal("m")),
		}))
	}
	w.Bind("e3", helix.G().AddN(helixdb.LabelEpisode, helix.Props{ // another model's vector, along axis 0 too
		helix.Prop("bundle", w.Str("_s3", b.Slug)), helix.Prop("bundle_id", w.Str("_i3", b.ID)),
		helix.Prop("content", w.Str("_c3", "note")), helix.Prop("actor", helix.ExprVal("agent")),
		helix.Prop("happened_at", helix.ExprTimestamp()), helix.Prop("seq", helix.F64(4)),
		helix.Prop("pending", helix.ExprVal(true)), helix.Prop("embedded", helix.ExprVal(true)),
		helix.Prop("embedding", unit(0)), helix.Prop("embedding_model", helix.ExprVal("other")),
	}))
	mustSend(t, r, w)

	search := func(vector []float32, k int) []Row {
		q := helix.ReadQuery("neighbors")
		model := q.ParamString("model", "m")
		kk := q.ParamI64("k", int64(k))
		q.VarAs("hits", helix.G().
			NWithLabelWhere(helixdb.LabelEpisode, episodeSource(b, helix.SourceEq("embedded", true))).
			Where(helix.PredEq("embedding_model", model)).
			VectorSearchNodesWithin(helixdb.LabelEpisode, "embedding", vector, kk).
			ValueMap("$id", "seq", "$distance"))
		var out map[string]json.RawMessage
		require.NoError(t, r.read(ctx, q.Returning("hits"), &out))
		rows, err := Rows(out["hits"])
		require.NoError(t, err)
		for i := range rows {
			require.NoError(t, rows[i].Err())
		}
		return rows
	}
	start := time.Now()
	hits := search(unit(0), 4)
	t.Logf("a search over 3 candidates: %v", time.Since(start))
	require.Len(t, hits, 3, "the other model's vector is not a candidate")
	assert.Equal(t, int64(1), hits[0].Int64("seq"), "closest first: itself, the lowest seq first among equals")
	assert.InDelta(t, 0, hits[0].Float64("$distance"), 1e-6, "identical vectors: distance 0")
	assert.InDelta(t, 0.5, hits[2].Float64("$distance"), 1e-6, "orthogonal: distance 0.5")
	t.Logf("hits (seq, distance): %d/%v %d/%v %d/%v", hits[0].Int64("seq"), hits[0].Float64("$distance"),
		hits[1].Int64("seq"), hits[1].Float64("$distance"), hits[2].Int64("seq"), hits[2].Float64("$distance"))
	hits = search(unit(1), 2)
	require.Len(t, hits, 2)
	assert.Equal(t, int64(3), hits[0].Int64("seq"))

	w = newWrite("mark")
	w.Bind("q", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceEq("seq", w.F64("_seq", 1))))
	w.If("m", helix.VarMinSize("q", 1), helix.G().N(helix.NodeVar("q")).
		SetProperty("pending", helix.ExprVal(false)).SetProperty("outcome", helix.ExprVal("noop")).
		RemoveProperty("embedding").RemoveProperty("embedding_model").SetProperty("embedded", helix.ExprVal(false)))
	ans, err := r.Send(ctx, w)
	require.NoError(t, err)
	assert.True(t, ans.Has("m"), "the lane ran")
	row, found, err := r.One(ctx, helixdb.LabelEpisode, "seq", 1, "pending", "embedded", "outcome")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, row.Bool("pending"))
	assert.False(t, row.Has("embedding"), "the vector is gone")
	assert.Len(t, search(unit(0), 4), 2, "the marked episode is no candidate")

	// A lane that refuses: fewer rows than the minimum — no set, no row.
	before := countNodes(ctx, t, r, helixdb.LabelAudit)
	w = newWrite("mark")
	w.Bind("q", helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(
		helix.SourceEq("seq", w.F64("_seq", 1)), helix.SourceEq("pending", true))))
	w.If("m", helix.VarMinSize("q", 1), helix.G().N(helix.NodeVar("q")).SetProperty("outcome", helix.ExprVal("review")))
	w.CounterIf("m", helixdb.AuditCounter)
	w.AuditIf("m", AuditRow{Actor: "agent", Action: "episode.consolidate"}, nil, "", nil)
	ans, err = r.Send(ctx, w)
	require.NoError(t, err)
	assert.False(t, ans.Has("m"), "VarMinSize refused the lane")
	assert.Equal(t, before, countNodes(ctx, t, r, helixdb.LabelAudit), "no row under a refused lane")
	row, found, err = r.One(ctx, helixdb.LabelEpisode, "seq", 1, "outcome")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "noop", row.Str("outcome"), "nothing was written")
}

// TestProbeEpisodeCites is CitedBy's traversal — from the episodes out
// through CITES, the episode's seq kept by a binding — the shape of the
// newest-first page with its citations in one read, and the edge dropped
// alone from an incoming stream.
func TestProbeEpisodeCites(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	w := newWrite("cites")
	var eps []string
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("e%d", i)
		eps = append(eps, name)
		w.Bind(name, helix.G().AddN(helixdb.LabelEpisode, helix.Props{
			helix.Prop("bundle", w.Str("_s"+name, b.Slug)), helix.Prop("bundle_id", w.Str("_i"+name, b.ID)),
			helix.Prop("content", w.Str("_c"+name, "note")), helix.Prop("actor", helix.ExprVal("agent")),
			helix.Prop("happened_at", helix.ExprTimestamp()), helix.Prop("seq", helix.F64(float64(i))),
			helix.Prop("pending", helix.ExprVal(true)), helix.Prop("embedded", helix.ExprVal(false)),
		}))
	}
	for _, path := range []string{"z", "a"} {
		w.Bind("c"+path, helix.G().AddN(helixdb.LabelConcept, helix.Props{
			helix.Prop("key", w.Str("_k"+path, b.Slug+"/"+path)), helix.Prop("bundle", w.Str("_bs"+path, b.Slug)),
			helix.Prop("bundle_id", w.Str("_bi"+path, b.ID)), helix.Prop("path", helix.ExprVal(path)),
			helix.Prop("type", helix.ExprVal("Note")), helix.Prop("status", helix.ExprVal("stable")),
			helix.Prop("version", helix.ExprVal(int64(1))),
		}))
	}
	made := mustSend(t, r, w)
	ids := map[string]int64{}
	for _, name := range []string{eps[0], eps[2], "cz", "ca"} {
		id, ok := made.ID(name)
		require.True(t, ok, name)
		ids[name] = id
	}
	w = newWrite("link")
	w.Bind("s0", ByID(w.I64s("_i0", []int64{ids[eps[0]]})))
	w.Bind("s2", ByID(w.I64s("_i2", []int64{ids[eps[2]]})))
	w.Bind("cz", ByID(w.I64s("_iz", []int64{ids["cz"]})))
	w.Bind("ca", ByID(w.I64s("_ia", []int64{ids["ca"]})))
	w.Edge("l1", "s0", "s0", helixdb.EdgeCites, "cz", nil)
	w.Edge("l2", "s0", "s0", helixdb.EdgeCites, "ca", nil)
	w.Edge("l3", "s2", "s2", helixdb.EdgeCites, "ca", nil)
	ans, err := r.Send(ctx, w)
	require.NoError(t, err)
	require.Equal(t, 3, ans.Len("l1")+ans.Len("l2")+ans.Len("l3"), "three edges")
	require.Equal(t, int64(3), countEdges(ctx, t, r, helixdb.EdgeCites))

	cites := func(next func(q *helix.ReadQueryBuilder, source helix.SourcePredicate) *helix.Traversal) []Row {
		q := helix.ReadQuery("cited")
		source := episodeSourceLiteral(q, b)
		q.VarAs("cites", next(q, source).
			Bind("e").Out(helixdb.EdgeCites).Where(helix.PredEq("bundle_id", q.ParamString("_bb", b.ID))).
			ProjectBindings(helix.ProjectNamedBinding("e", "seq", "episode"), helix.ProjectCurrentBinding("path", "path")))
		var out map[string]json.RawMessage
		require.NoError(t, r.read(ctx, q.Returning("cites"), &out))
		rows, err := Rows(out["cites"])
		require.NoError(t, err)
		return rows
	}
	start := time.Now()
	rows := cites(func(q *helix.ReadQueryBuilder, source helix.SourcePredicate) *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelEpisode, helix.SourceAnd(source,
			helix.SourceIsIn("seq", q.ParamArray("_ids", []int64{1, 2, 3}, helix.ParamTypeI64()))))
	})
	t.Logf("cited by, 3 ids: %v, %d rows", time.Since(start), len(rows))
	require.Len(t, rows, 3)
	for i := range rows {
		require.NoError(t, rows[i].Err())
		t.Logf("  keys %v: episode %d cites %q", rows[i].Keys(), rows[i].Int64("episode"), rows[i].Str("path"))
	}

	// A page and its citations in one read, on one source: the newest two.
	q := helix.ReadQuery("states")
	lim := q.ParamI64("limit", int64(2))
	source := helix.SourceAnd(helix.SourceGt("seq", q.ParamI64("_zero", 0)), helix.SourceEq("bundle_id", q.ParamString("_b", b.ID)))
	q.VarAs("rows", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).OrderBy("seq", helix.OrderDesc).Limit(lim).
		ValueMap("seq", "content", "actor", "happened_at"))
	q.VarAs("cites", helix.G().NWithLabelWhere(helixdb.LabelEpisode, source).OrderBy("seq", helix.OrderDesc).Limit(lim).
		Bind("e").Out(helixdb.EdgeCites).Where(helix.PredEq("bundle_id", q.ParamString("_bb", b.ID))).
		ProjectBindings(helix.ProjectNamedBinding("e", "seq", "episode"), helix.ProjectCurrentBinding("path", "path")))
	var out map[string]json.RawMessage
	require.NoError(t, r.read(ctx, q.Returning("rows", "cites"), &out))
	page, err := Rows(out["rows"])
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, int64(3), page[0].Int64("seq"))
	cited, err := Rows(out["cites"])
	require.NoError(t, err)
	assert.Len(t, cited, 1, "only the page's citations: %s", out["cites"])

	// The edge alone goes, from the citing episodes' side: the nodes stay.
	w = newWrite("unlink")
	w.Bind("ca", ByID(w.I64s("_ia", []int64{ids["ca"]})))
	w.Bind("d", helix.G().N(helix.NodeVar("ca")).In(helixdb.EdgeCites).DropEdgeLabeled(helix.NodeVar("ca"), helixdb.EdgeCites))
	ans, err = r.Send(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelEpisode))
	assert.Equal(t, int64(1), countEdges(ctx, t, r, helixdb.EdgeCites))
}

// episodeSourceLiteral is episodeSource with the bundle's id as a parameter.
func episodeSourceLiteral(q *helix.ReadQueryBuilder, b *Bundle) helix.SourcePredicate {
	return helix.SourceAnd(helix.SourceEq("bundle_id", q.ParamString("_b", b.ID)), helix.SourceEq("pending", true))
}
