package helixdb

// Tests against a live server: HELIX_URL names it, and without it they skip
// — a skip is not a pass. They create nodes of the label HelixProbe and an
// index over it, and remove both; one empties the whole graph and drops
// every index. A test holds the server's lock (internal/testlock) while it
// runs, so the test binaries that share a HELIX_URL server wait for one
// another, test by test.

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testlock"
)

const probeLabel = "HelixProbe"

// keyProp is the probe node's identifying property; probeFEdge and
// probeEEdge are the edges the drop tests build and look for; toolProp is
// the query log's property of the tool a row came from.
const (
	keyProp    = "key"
	toolProp   = "tool"
	probeFEdge = "a-PROBE_F->b"
	probeEEdge = "c-PROBE_E->b"
)

// probeKey is the index of the probe label: unique on key.
var probeKey = Index{Name: "probe.key", Spec: helix.NodeUniqueEqualityIndex(probeLabel, keyProp)}

// probeUntil is a range index over a property most nodes of the label lack.
var probeUntil = Index{Name: "probe.until", Spec: helix.NodeRangeIndex(probeLabel, "until")}

// live is a client of the server at HELIX_URL.
func live(t *testing.T) (*Client, context.Context) {
	t.Helper()
	raw := os.Getenv("HELIX_URL")
	if raw == "" {
		t.Skip("HELIX_URL is not set: the test needs a HelixDB server")
	}
	c, err := New(raw)
	require.NoError(t, err)
	testlock.Hold(t, c.URL())
	// Two minutes: a build on an empty label takes far less, and a wait
	// that does not end is a failure, not a hang.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return c, ctx
}

// wipeProbe removes every node of the probe label and the indexes its tests
// built. It runs before and after a test, so a leftover of a killed run
// never fails the next one.
func wipeProbe(ctx context.Context, t *testing.T, c *Client, indexes ...Index) {
	t.Helper()
	if _, err := c.Cypher(ctx, "probe_wipe", "MATCH (n:"+probeLabel+") DETACH DELETE n", nil); err != nil {
		t.Logf("wipe %s: %v", probeLabel, err)
	}
	for _, ix := range indexes {
		if err := c.Drop(ctx, ix); err != nil {
			t.Logf("drop %s: %v", ix.Name, err)
		}
	}
}

func TestLiveReach(t *testing.T) {
	c, ctx := live(t)
	h, err := c.Reach(ctx)
	require.NoError(t, err)
	require.True(t, h.Ready, "health: %+v", h)
	require.Equal(t, "writer", h.Mode)
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, checks)
}

// names lists the indexes' names, in the schema's order.
func names(indexes []Index) []string {
	out := make([]string, len(indexes))
	for i, ix := range indexes {
		out[i] = ix.Name
	}
	return out
}

// dropEveryIndex removes the graph's indexes, whatever width the vector ones
// have: a cleanup, where a failure is worth a log line and nothing more.
func dropEveryIndex(ctx context.Context, t *testing.T, c *Client) {
	t.Helper()
	for _, dim := range []uint{1024, 3, 4} {
		for _, ix := range Indexes(dim) {
			if err := c.Drop(ctx, ix); err != nil {
				t.Logf("drop %s: %v", ix.Name, err)
			}
		}
	}
}

// On a graph with no index at all, Ensure builds every index of the schema
// but the two vector ones when no width is given, and exactly those two once
// one is — and nothing more afterwards, whatever width it is asked for.
func TestLiveEnsureBuildsTheWholeSchema(t *testing.T) {
	c, ctx := live(t)
	dropEveryIndex(ctx, t, c)
	t.Cleanup(func() { dropEveryIndex(ctx, t, c) })
	_, err := c.Cypher(ctx, "probe_wipe_all", "MATCH (n) DETACH DELETE n", nil)
	require.NoError(t, err)

	built, err := c.Ensure(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, names(Indexes(0)), built, "an empty graph, no width: every index but the two vector ones")

	built, err = c.Ensure(ctx, 1024)
	require.NoError(t, err)
	require.Equal(t, []string{IdxChunkVector, IdxEpisodeVec}, built, "the two vector ones at the width")

	built, err = c.Ensure(ctx, 1024)
	require.NoError(t, err)
	require.Empty(t, built, "a store that holds every index builds none")
	built, err = c.Ensure(ctx, 0)
	require.NoError(t, err)
	require.Empty(t, built, "and no width asks for nothing new")
}

func TestLiveEnsureIsIdempotent(t *testing.T) {
	c, ctx := live(t)

	built, err := c.Ensure(ctx, 0)
	require.NoError(t, err)
	for _, name := range built {
		require.True(t, contains(Indexes(0), name), "%s is not in the schema", name)
	}

	again, err := c.Ensure(ctx, 0)
	require.NoError(t, err)
	require.Empty(t, again, "a store that holds every index builds none")
}

func TestLiveEnsureReportsAnotherDefinition(t *testing.T) {
	c, ctx := live(t)

	// The vector indexes as another test left them (testdb builds them at
	// 1024): gone, so that this test starts from none.
	for _, dim := range []uint{1024, 3, 4} {
		for _, ix := range VectorIndexes(dim) {
			require.NoError(t, c.Drop(ctx, ix))
		}
	}

	// The vector indexes of a width no model of ours may have: 3.
	narrow := VectorIndexes(3)
	for _, ix := range narrow {
		t.Cleanup(func() { require.NoError(t, c.Drop(ctx, ix)) })
	}

	_, err := c.Ensure(ctx, 3)
	require.NoError(t, err)

	// The same indexes asked for at another width: the server refuses, and
	// the error names the index.
	_, err = c.Ensure(ctx, 4)
	var conflict *DefinitionConflictError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, IdxChunkVector, conflict.Index)

	// Dropped, they build again at the new width.
	for _, ix := range narrow {
		require.NoError(t, c.Drop(ctx, ix))
	}
	_, err = c.Ensure(ctx, 4)
	require.NoError(t, err)
	for _, ix := range VectorIndexes(4) {
		require.NoError(t, c.Drop(ctx, ix))
	}
}

func TestLiveCypherRoundTrip(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c)
	t.Cleanup(func() { wipeProbe(ctx, t, c) })

	res, err := c.Cypher(ctx, "probe_create",
		"CREATE (n:"+probeLabel+" {key: $key, at: datetime($at), tags: $tags}) RETURN id(n) AS id, n.at AS at, n.tags AS tags",
		map[string]any{keyProp: "round-trip", "at": "2026-12-04T10:20:30.123Z", "tags": []string{"a", "b"}})
	require.NoError(t, err)
	require.Equal(t, []string{"id", "at", "tags"}, res.Columns)
	require.Len(t, res.Rows, 1)
	id, ok := res.Rows[0][0].(json.Number)
	require.True(t, ok, "an id comes back as a number, %T", res.Rows[0][0])
	require.NotEmpty(t, id)
	require.Equal(t, "2026-12-04T10:20:30.123Z", res.Rows[0][1])
	require.Equal(t, []any{"a", "b"}, res.Rows[0][2])

	// A datetime compares with a datetime, never with text.
	for _, tc := range []struct {
		where string
		param any
		n     int
	}{
		{"n.at > datetime($since)", "2026-12-04T00:00:00Z", 1},
		{"n.at < $since", "2026-12-05", 0},
	} {
		res, err := c.Cypher(ctx, "probe_count",
			"MATCH (n:"+probeLabel+" {key: $key}) WHERE "+tc.where+" RETURN count(n) AS n",
			map[string]any{keyProp: "round-trip", "since": tc.param})
		require.NoError(t, err)
		require.Equal(t, int64(tc.n), mustInt(t, res.Rows[0][0]))
	}

	// An unknown parameter is the server's refusal, and it has a code.
	_, err = c.Cypher(ctx, "probe_missing", "MATCH (n:"+probeLabel+" {key: $missing}) RETURN n.key AS key", nil)
	require.Equal(t, "parameter_missing", CodeOf(err))
}

// TestLiveUniqueIndexHoldsUnderConcurrentCreates is what the tokens' names
// lean on: six clients create one key at once, and the store holds one node.
func TestLiveUniqueIndexHoldsUnderConcurrentCreates(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c, probeKey)
	t.Cleanup(func() { wipeProbe(ctx, t, c, probeKey) })
	did, err := c.ensureIndex(ctx, probeKey)
	require.NoError(t, err)

	const clients = 6
	var mu sync.Mutex
	outcomes := map[string]int{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range clients {
		wg.Add(1)
		go func(who int) {
			defer wg.Done()
			cli, err := New(c.URL())
			if err != nil {
				mu.Lock()
				outcomes["client: "+err.Error()]++
				mu.Unlock()
				return
			}
			<-start
			_, err = cli.Cypher(ctx, "probe_race",
				"CREATE (n:"+probeLabel+" {key: $key, who: $who}) RETURN id(n) AS id",
				map[string]any{keyProp: "one-key", "who": who})
			mu.Lock()
			defer mu.Unlock()
			switch err {
			case nil:
				outcomes["created"]++
			default:
				outcomes[CodeOf(err)]++
			}
		}(i)
	}
	close(start)
	wg.Wait()

	require.Equal(t, 1, outcomes["created"], "outcomes: %v", outcomes)
	for code, n := range outcomes {
		if code == "created" {
			continue
		}
		require.Contains(t, []string{codeUniqueViolation, codeConflict}, code)
		require.Positive(t, n)
	}
	res, err := c.Cypher(ctx, "probe_rows", "MATCH (n:"+probeLabel+" {key: $key}) RETURN count(n) AS n", map[string]any{keyProp: "one-key"})
	require.NoError(t, err)
	require.Equal(t, int64(1), mustInt(t, res.Rows[0][0]))
	require.True(t, did)
}

// TestLiveRetryKeepsAHotNodeWritable: four writers update one node
// twenty-five times each, through the store's retry, and every write ends
// well. How many sends conflict is not asserted: it depends on timing.
func TestLiveRetryKeepsAHotNodeWritable(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c)
	t.Cleanup(func() { wipeProbe(ctx, t, c) })
	_, err := c.Cypher(ctx, "probe_hot", "CREATE (n:"+probeLabel+" {key: 'hot', v: 0})", nil)
	require.NoError(t, err)

	var mu sync.Mutex
	var failures []error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := range 4 {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			cli, err := New(c.URL())
			if err != nil {
				mu.Lock()
				failures = append(failures, err)
				mu.Unlock()
				return
			}
			<-start
			for i := range 25 {
				err := cli.Retry(ctx, DefaultRetry, func() error {
					_, err := cli.Cypher(ctx, "probe_set", "MATCH (n:"+probeLabel+" {key: $key}) SET n.v = $v",
						map[string]any{keyProp: "hot", "v": w*1000 + i})
					return err
				})
				if err != nil {
					mu.Lock()
					failures = append(failures, err)
					mu.Unlock()
					return
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()
	require.Empty(t, failures)

	res, err := c.Cypher(ctx, "probe_read", "MATCH (n:"+probeLabel+" {key: 'hot'}) RETURN n.v AS v", nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	// The last value written is one of the writers': 0 to 3,999.
	v := mustInt(t, res.Rows[0][0])
	require.GreaterOrEqual(t, v, int64(0))
	require.Less(t, v, int64(4000))
}

// readRow reads the properties of one node of the probe label, by key, as
// the server sent them: numbers bare (`20` or `20.0`), absent ones missing.
func readRow(ctx context.Context, t *testing.T, c *Client, key string, props ...string) map[string]json.RawMessage {
	t.Helper()
	q := helix.ReadQuery("probe_read")
	k := q.ParamString(keyProp, key)
	q.VarAs("rows", helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, k)).Limit(1).ValueMap(props...))
	var out map[string]json.RawMessage
	require.NoError(t, c.Exec(ctx, q.Returning("rows"), &out))
	var rows []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(out["rows"], &rows), string(out["rows"]))
	require.Len(t, rows, 1, "the node %s", key)
	return rows[0]
}

// integer reads a number the server sent as an i64: one that is written as
// `20` and never as `20.0`.
func integer(t *testing.T, raw json.RawMessage) int64 {
	t.Helper()
	var n json.Number
	require.NoError(t, json.Unmarshal(raw, &n), "a number: %s", raw)
	i, err := n.Int64()
	require.NoError(t, err, "written as an integer, got %s", n.String())
	return i
}

// decimal reads a number the server computed — sent as `20.0` — and checks
// it is whole.
func decimal(t *testing.T, raw json.RawMessage) float64 {
	t.Helper()
	var f float64
	require.NoError(t, json.Unmarshal(raw, &f), "a number: %s", raw)
	require.InDelta(t, float64(int64(f)), f, 0, "whole: %s", raw)
	return f
}

// TestLiveNodeOwnID: how a node is given its own id as a property — what
// the query log's `nid` stands on. ExprID() in an add_n property is not it:
// a bare create has no current element and the request is refused, and a
// create from a node gives the new node the SOURCE's id. What works is a
// following entry of the same request that sets the property on the created
// nodes' stream, one node at a time, inside a for_each body too.
func TestLiveNodeOwnID(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c)
	t.Cleanup(func() { wipeProbe(ctx, t, c) })
	count := func() int64 {
		res, err := c.Cypher(ctx, "probe_count", "MATCH (n:"+probeLabel+") RETURN count(n) AS n", nil)
		require.NoError(t, err)
		return mustInt(t, res.Rows[0][0])
	}

	// A bare add_n: no current element, nothing written.
	w := helix.WriteQuery("probe_bare").
		VarAs("n", helix.G().AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprVal("bare")), helix.Prop("nid", helix.ExprID())}))
	err := c.Exec(ctx, w.Returning("n"), &map[string]json.RawMessage{})
	require.Equal(t, "invalid_query", CodeOf(err), "%v", err)
	require.Zero(t, count(), "a refused request writes nothing")

	// A parent, then a child made from it: the child gets the parent's id.
	w = helix.WriteQuery("probe_parent").
		VarAs("p", helix.G().AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprVal("parent"))}))
	require.NoError(t, c.Exec(ctx, w.Returning("p"), &map[string]json.RawMessage{}))
	parent := integer(t, readRow(ctx, t, c, "parent", "$id")["$id"])
	w = helix.WriteQuery("probe_child").
		VarAs("p", helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, helix.ExprVal("parent"))).Limit(1)).
		VarAs("k", helix.G().N(helix.NodeVar("p")).AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprVal("child")), helix.Prop("nid", helix.ExprID())}))
	require.NoError(t, c.Exec(ctx, w.Returning("k"), &map[string]json.RawMessage{}))
	child := readRow(ctx, t, c, "child", "$id", "nid")
	require.Equal(t, parent, integer(t, child["nid"]), "add_n's ExprID() is the node the edge comes from")
	require.NotEqual(t, string(child["$id"]), string(child["nid"]))

	// The form that works: the created nodes' stream, set in the same request.
	w = helix.WriteQuery("probe_own").
		VarAs("n", helix.G().AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprVal("one"))})).
		VarAsIf("s", helix.VarNotEmpty("n"), helix.G().N(helix.NodeVar("n")).SetProperty("nid", helix.ExprID()))
	require.NoError(t, c.Exec(ctx, w.Returning("n", "s"), &map[string]json.RawMessage{}))
	one := readRow(ctx, t, c, "one", "$id", "nid")
	require.Equal(t, string(one["$id"]), string(one["nid"]))

	// And per row, inside a for_each body.
	w = helix.WriteQuery("probe_rows")
	w.ParamArray("rows", []map[string]any{{keyProp: "r1"}, {keyProp: "r2"}}, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{keyProp: helix.ParamTypeString()}))
	body := (&helix.WriteBatch{}).VarAs("k", helix.G().AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprParam(keyProp))}))
	body.VarAsIf("s", helix.VarNotEmpty("k"), helix.G().N(helix.NodeVar("k")).SetProperty("nid", helix.ExprID()))
	w.ForEachParam("rows", body)
	require.NoError(t, c.Exec(ctx, w.Returning(), &map[string]json.RawMessage{}))
	ids := map[string]bool{}
	for _, key := range []string{"r1", "r2"} {
		row := readRow(ctx, t, c, key, "$id", "nid")
		require.Equal(t, string(row["$id"]), string(row["nid"]), key)
		require.False(t, ids[string(row["nid"])], "each node its own")
		ids[string(row["nid"])] = true
	}
}

// TestLiveDropEdgeRemovesTheEdgeAlone is what replaces a concept's links or
// tags without touching the nodes at the other end: OutE(label).Drop()
// removes the edges of that type — a parallel one too — and nothing else.
// Drop() over Out(label) is the trap: it deletes the nodes the edges lead
// to, with everything that hung under them.
func TestLiveDropEdgeRemovesTheEdgeAlone(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c)
	t.Cleanup(func() { wipeProbe(ctx, t, c) })

	// a -E-> b, a -F-> b, a -E-> b (a parallel edge), c -E-> b.
	fixture := func() {
		t.Helper()
		_, err := c.Cypher(ctx, "probe_wipe", "MATCH (n:"+probeLabel+") DETACH DELETE n", nil)
		require.NoError(t, err)
		_, err = c.Cypher(ctx, "probe_fixture", `CREATE (a:`+probeLabel+` {key:'a'}), (b:`+probeLabel+` {key:'b'}), (c:`+probeLabel+` {key:'c'})
			CREATE (a)-[:PROBE_E]->(b), (a)-[:PROBE_F]->(b), (a)-[:PROBE_E]->(b), (c)-[:PROBE_E]->(b)`, nil)
		require.NoError(t, err)
	}
	// state is the label's nodes and its edges, each "from-type->to".
	state := func() (int64, []string) {
		t.Helper()
		res, err := c.Cypher(ctx, "probe_nodes", "MATCH (n:"+probeLabel+") RETURN count(n) AS n", nil)
		require.NoError(t, err)
		nodes := mustInt(t, res.Rows[0][0])
		res, err = c.Cypher(ctx, "probe_edges",
			"MATCH (x:"+probeLabel+")-[r]->(y:"+probeLabel+") RETURN x.key + '-' + type(r) + '->' + y.key AS e ORDER BY e", nil)
		require.NoError(t, err)
		edges := make([]string, 0, len(res.Rows))
		for _, row := range res.Rows {
			edges = append(edges, row[0].(string))
		}
		return nodes, edges
	}
	lookup := func(w *helix.WriteQueryBuilder, name, key string) {
		k := w.ParamString("key_"+name, key)
		w.VarAs(name, helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, k)))
	}
	t.Run("OutE(label).Drop() in a lane: the edges of that type alone", func(t *testing.T) {
		fixture()
		w := helix.WriteQuery("probe_drop_edges")
		lookup(w, "a", "a")
		w.VarAsIf("d", helix.VarNotEmpty("a"), helix.G().N(helix.NodeVar("a")).OutE("PROBE_E").Drop())
		var out map[string]json.RawMessage
		require.NoError(t, c.Exec(ctx, w.Returning("a", "d"), &out))
		require.Equal(t, "[]", string(out["d"]), "a drop entry answers nothing, whatever it dropped")
		nodes, edges := state()
		require.Equal(t, int64(3), nodes, "no node went")
		require.Equal(t, []string{probeFEdge, probeEEdge}, edges, "a's E edges, the parallel one too, and neither F nor c's")
	})

	t.Run("a skipped lane drops nothing", func(t *testing.T) {
		fixture()
		w := helix.WriteQuery("probe_skip")
		lookup(w, "a", "nobody")
		w.VarAsIf("d", helix.VarNotEmpty("a"), helix.G().N(helix.NodeVar("a")).OutE("PROBE_E").Drop())
		require.NoError(t, c.Exec(ctx, w.Returning("a", "d"), &map[string]json.RawMessage{}))
		nodes, edges := state()
		require.Equal(t, int64(3), nodes)
		require.ElementsMatch(t, []string{"a-PROBE_E->b", "a-PROBE_E->b", probeFEdge, probeEEdge}, edges)
	})

	t.Run("DropEdgeLabeled(to, label): the same, the targets named", func(t *testing.T) {
		fixture()
		w := helix.WriteQuery("probe_drop_edge_labeled")
		lookup(w, "a", "a")
		lookup(w, "b", "b")
		w.VarAs("d", helix.G().N(helix.NodeVar("a")).DropEdgeLabeled(helix.NodeVar("b"), "PROBE_E"))
		require.NoError(t, c.Exec(ctx, w.Returning("d"), &map[string]json.RawMessage{}))
		nodes, edges := state()
		require.Equal(t, int64(3), nodes)
		require.Equal(t, []string{probeFEdge, probeEEdge}, edges)
	})

	t.Run("DropEdge(to): every type between the two", func(t *testing.T) {
		fixture()
		w := helix.WriteQuery("probe_drop_edge")
		lookup(w, "a", "a")
		lookup(w, "b", "b")
		w.VarAs("d", helix.G().N(helix.NodeVar("a")).DropEdge(helix.NodeVar("b")))
		require.NoError(t, c.Exec(ctx, w.Returning("d"), &map[string]json.RawMessage{}))
		nodes, edges := state()
		require.Equal(t, int64(3), nodes)
		require.Equal(t, []string{probeEEdge}, edges, "E and F alike; c's edge to the same node stands")
	})

	t.Run("the trap: Drop() over Out(label) deletes the nodes at the other end", func(t *testing.T) {
		fixture()
		w := helix.WriteQuery("probe_trap")
		lookup(w, "a", "a")
		w.VarAsIf("d", helix.VarNotEmpty("a"), helix.G().N(helix.NodeVar("a")).Out("PROBE_E").Drop())
		require.NoError(t, c.Exec(ctx, w.Returning("a", "d"), &map[string]json.RawMessage{}))
		nodes, edges := state()
		require.Equal(t, int64(2), nodes, "b is gone, with every edge into it")
		require.Empty(t, edges)
	})

	// After the trap: the same fixture, dropped by edges and built again in
	// one request — the relink shape (drop the old edges, add the new).
	fixture()
	w := helix.WriteQuery("probe_relink")
	lookup(w, "a", "a")
	lookup(w, "c", "c")
	w.VarAsIf("d", helix.VarNotEmpty("a"), helix.G().N(helix.NodeVar("a")).OutE("PROBE_E").Drop())
	w.VarAsIf("e", helix.VarNotEmpty("c"), helix.G().N(helix.NodeVar("a")).AddE("PROBE_E", helix.NodeVar("c"), nil))
	require.NoError(t, c.Exec(ctx, w.Returning("d", "e"), &map[string]json.RawMessage{}))
	_, edges := state()
	require.Equal(t, []string{"a-PROBE_E->c", probeFEdge, probeEEdge}, edges)
}

// TestLiveTimestampIsEpochMilliseconds: every instant in the graph is an
// i64 of milliseconds since the epoch. ExprTimestamp() is the server's
// clock, read once per request, and a duration is added to it as a number.
// A datetime is what capsa no longer writes: a date_time parameter is how
// one is compared, it never compares with an integer, and no duration can
// be added to one.
func TestLiveTimestampIsEpochMilliseconds(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c)
	t.Cleanup(func() { wipeProbe(ctx, t, c) })

	sent := time.Now().Add(-5 * time.Millisecond).UnixMilli()
	before := time.Now()
	w := helix.WriteQuery("probe_time")
	w.ParamI64("at", sent)
	w.VarAs("n", helix.G().AddN(probeLabel, helix.Props{
		helix.Prop(keyProp, helix.ExprVal("t")),
		helix.Prop("t1", helix.ExprTimestamp()),
		helix.Prop("t2", helix.ExprTimestamp()),
		helix.Prop("until", helix.ExprTimestamp().Add(helix.ExprVal(int64(90_000)))),
		helix.Prop("at", helix.ExprParam("at")),
	}))
	require.NoError(t, c.Exec(ctx, w.Returning("n"), &map[string]json.RawMessage{}))
	after := time.Now()

	row := readRow(ctx, t, c, "t", "t1", "t2", "until", "at")
	now := integer(t, row["t1"])
	require.WithinDuration(t, before, time.UnixMilli(now), time.Second, "the server's clock is the client's, to the second")
	require.GreaterOrEqual(t, now, before.UnixMilli()-1_000)
	require.LessOrEqual(t, now, after.UnixMilli()+1_000)
	require.Equal(t, string(row["t1"]), string(row["t2"]), "one clock per request")
	until := decimal(t, row["until"])
	require.InDelta(t, float64(now+90_000), until, 0, "now + 90 s, to the millisecond")
	require.Contains(t, string(row["until"]), ".0", "the server's add makes a float")
	require.Equal(t, sent, integer(t, row["at"]), "an i64 parameter is stored as it was sent")

	// set_property reads the same clock twice in one request.
	w = helix.WriteQuery("probe_time2").
		VarAs("n", helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, helix.ExprVal("t"))).Limit(1)).
		VarAsIf("s", helix.VarNotEmpty("n"), helix.G().N(helix.NodeVar("n")).SetProperty("seen", helix.ExprTimestamp()).SetProperty("later", helix.ExprTimestamp().Add(helix.ExprVal(int64(5)))))
	require.NoError(t, c.Exec(ctx, w.Returning("s"), &map[string]json.RawMessage{}))
	row = readRow(ctx, t, c, "t", "seen", "later")
	require.InDelta(t, float64(integer(t, row["seen"])+5), decimal(t, row["later"]), 0)

	// A node fetched in the same request is judged against the clock: the
	// lease's shape, `lease_until > now`.
	w = helix.WriteQuery("probe_live")
	w.ParamI64("until", time.Now().Add(time.Hour).UnixMilli())
	w.VarAs("n", helix.G().AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprVal("live")), helix.Prop("lease_until", helix.ExprParam("until"))}))
	w.VarAs("c", helix.G().N(helix.NodeVar("n")).Where(helix.PredGt("lease_until", helix.ExprTimestamp())))
	w.VarAsIf("s", helix.VarNotEmpty("c"), helix.G().N(helix.NodeVar("c")).SetProperty("seen_live", helix.ExprVal(true)))
	require.NoError(t, c.Exec(ctx, w.Returning("c", "s"), &map[string]json.RawMessage{}))
	require.JSONEq(t, `true`, string(readRow(ctx, t, c, "live", "seen_live")["seen_live"]), "a lease an hour ahead is live, judged in the request")

	// What a datetime still is: a property no request of capsa writes. A
	// date_time parameter compares with one, and with an integer never.
	w = helix.WriteQuery("probe_dt")
	when := w.ParamDateTime("when", before.UTC())
	w.VarAs("n", helix.G().AddN(probeLabel, helix.Props{helix.Prop(keyProp, helix.ExprVal("dt")), helix.Prop("at", when)}))
	require.NoError(t, c.Exec(ctx, w.Returning(), &map[string]json.RawMessage{}))
	for _, tc := range []struct {
		name string
		key  string
		n    int
	}{
		{"against the datetime", "dt", 1},
		{"against the integer", "t", 0},
	} {
		q := helix.ReadQuery("probe_cmp")
		k := q.ParamString(keyProp, tc.key)
		bound := q.ParamDateTime("b", before.Add(time.Second))
		q.VarAs("rows", helix.G().
			NWithLabelWhere(probeLabel, helix.SourceAnd(helix.SourceEq(keyProp, k), helix.SourceLt("at", bound))).
			ValueMap("$id"))
		var out map[string]json.RawMessage
		require.NoError(t, c.Exec(ctx, q.Returning("rows"), &out), tc.name)
		var rows []json.RawMessage
		require.NoError(t, json.Unmarshal(out["rows"], &rows))
		require.Len(t, rows, tc.n, "a date_time parameter, %s", tc.name)
	}

	// And no duration can be added to one.
	w = helix.WriteQuery("probe_dt_add").
		VarAs("n", helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, helix.ExprVal("dt"))).Limit(1)).
		VarAsIf("s", helix.VarNotEmpty("n"), helix.G().N(helix.NodeVar("n")).SetProperty("later", helix.ExprDateTime().Add(helix.ExprVal(int64(5)))))
	err := c.Exec(ctx, w.Returning("s"), &map[string]json.RawMessage{})
	require.Equal(t, "invalid_query", CodeOf(err), "%v", err)
}

// TestLiveRangeIndexAcceptsAnAbsentProperty is what a lease's `lease_until`
// stands on: under a range index a node without the property is written,
// and a null is refused — in an add_n and in a set_property alike — with
// invalid_secondary_index_value; remove_property is accepted. A page over
// the index lists the nodes that have the property and no other.
func TestLiveRangeIndexAcceptsAnAbsentProperty(t *testing.T) {
	c, ctx := live(t)
	wipeProbe(ctx, t, c, probeUntil)
	_, err := c.ensureIndex(ctx, probeUntil)
	require.NoError(t, err)
	t.Cleanup(func() { wipeProbe(ctx, t, c, probeUntil) })

	send := func(name string, build func(w *helix.WriteQueryBuilder)) error {
		w := helix.WriteQuery(name)
		build(w)
		return c.Exec(ctx, w.Returning(), &map[string]json.RawMessage{})
	}
	add := func(w *helix.WriteQueryBuilder, key string, props ...helix.PropPair) {
		props = append([]helix.PropPair{helix.Prop(keyProp, helix.ExprVal(key))}, props...)
		w.VarAs("n", helix.G().AddN(probeLabel, props))
	}
	node := func(key string) *helix.Traversal {
		return helix.G().NWithLabelWhere(probeLabel, helix.SourceEq(keyProp, helix.ExprVal(key))).Limit(1)
	}

	require.NoError(t, send("probe_with", func(w *helix.WriteQueryBuilder) {
		w.ParamI64("until", time.Now().Add(time.Hour).UnixMilli())
		add(w, "a", helix.Prop("until", helix.ExprParam("until")))
	}), "with the property")
	require.NoError(t, send("probe_absent", func(w *helix.WriteQueryBuilder) { add(w, "b") }), "without it: accepted")
	require.Equal(t, "invalid_secondary_index_value", CodeOf(send("probe_null", func(w *helix.WriteQueryBuilder) {
		add(w, "c", helix.Prop("until", helix.Null()))
	})), "a null in add_n")
	require.Equal(t, "invalid_secondary_index_value", CodeOf(send("probe_set_null", func(w *helix.WriteQueryBuilder) {
		w.VarAs("b", node("b"))
		w.VarAsIf("s", helix.VarNotEmpty("b"), helix.G().N(helix.NodeVar("b")).SetProperty("until", helix.Null()))
	})), "a null by set_property")
	require.Equal(t, "invalid_secondary_index_value", CodeOf(send("probe_bool", func(w *helix.WriteQueryBuilder) {
		add(w, "d", helix.Prop("until", helix.ExprVal(true)))
	})), "a bool on a range index")
	require.NoError(t, send("probe_remove", func(w *helix.WriteQueryBuilder) {
		w.VarAs("a", node("a"))
		w.VarAsIf("r", helix.VarNotEmpty("a"), helix.G().N(helix.NodeVar("a")).RemoveProperty("until"))
	}), "remove_property")

	q := helix.ReadQuery("probe_page")
	q.VarAs("rows", helix.G().NWithLabelWhere(probeLabel, helix.SourceGt("until", q.ParamI64("zero", 0))).ValueMap(keyProp, "until"))
	var out map[string]json.RawMessage
	require.NoError(t, c.Exec(ctx, q.Returning("rows"), &out))
	require.Equal(t, "[]", string(out["rows"]), "nobody has the property any more")
	q = helix.ReadQuery("probe_all")
	q.VarAs("rows", helix.G().NWithLabel(probeLabel).ValueMap(keyProp))
	require.NoError(t, c.Exec(ctx, q.Returning("rows"), &out))
	var keys []map[string]string
	require.NoError(t, json.Unmarshal(out["rows"], &keys))
	got := make([]string, len(keys))
	for i, k := range keys {
		got[i] = k[keyProp]
	}
	require.ElementsMatch(t, []string{"a", "b"}, got, "a and b, and neither c nor d: both refusals wrote nothing")
}

func mustInt(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(json.Number)
	require.True(t, ok, "a count comes back as a number, %T", v)
	i, err := n.Int64()
	require.NoError(t, err)
	return i
}

// TestLiveQueryLogPageByMode: the statistics read the query log split by
// mode, and the engine's diagnostics name a filter without an index on
// every call (`queries.missing_indexes`, measured 2026-12-04: "QueryLog.mode
// (node equality): 1 query, last seen …"). The control drops the schema's
// index and the read is named; built again, the same page runs and the
// diagnostics keep quiet about the query log's mode.
func TestLiveQueryLogPageByMode(t *testing.T) {
	c, ctx := live(t)
	// The schema, whatever another test left behind — and back again at the
	// end, so the control's drop is no one's to trip over.
	_, err := c.Ensure(ctx, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = c.Ensure(ctx, 0) })

	_, err = c.Cypher(ctx, "wipe_query_log", "MATCH (n:"+LabelQueryLog+") DETACH DELETE n", nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.Cypher(ctx, "wipe_query_log_late", "MATCH (n:"+LabelQueryLog+") DETACH DELETE n", nil)
	})

	// A few logged queries, two modes: the page has something to filter.
	w := helix.WriteQuery("log_queries")
	w.ParamArray("rows", []map[string]any{
		{toolProp: "memory_search", modeProp: "vector"},
		{toolProp: "memory_search", modeProp: "fts"},
		{toolProp: "memory_list", modeProp: "vector"},
	}, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{
		toolProp: helix.ParamTypeString(),
		modeProp: helix.ParamTypeString(),
	}))
	body := (&helix.WriteBatch{}).VarAs("n", helix.G().AddN(LabelQueryLog, helix.Props{
		helix.Prop(toolProp, helix.ExprParam(toolProp)),
		helix.Prop(modeProp, helix.ExprParam(modeProp)),
		helix.Prop("at", helix.ExprTimestamp()),
		helix.Prop("latency_ms", helix.ExprVal(int64(3))),
		helix.Prop("results", helix.ExprVal(int64(2))),
	}))
	body.VarAsIf("s", helix.VarNotEmpty("n"), helix.G().N(helix.NodeVar("n")).SetProperty("nid", helix.ExprID()))
	w.ForEachParam("rows", body)
	require.NoError(t, c.Exec(ctx, w.Returning(), &map[string]json.RawMessage{}))

	// The page filtered by mode: the statistics' shape.
	page := func() {
		q := helix.ReadQuery("page_by_mode")
		m := q.ParamString(modeProp, "vector")
		q.VarAs("rows", helix.G().NWithLabelWhere(LabelQueryLog, helix.SourceEq(modeProp, m)).Limit(10).ValueMap(toolProp))
		var out map[string]json.RawMessage
		require.NoError(t, c.Exec(ctx, q.Returning("rows"), &out))
		var rows []map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(out["rows"], &rows), string(out["rows"]))
		require.Len(t, rows, 2, "two logged searches ran vector")
	}

	// The control: without the index the same read is named.
	mode, ok := IndexOf(LabelQueryLog, modeProp)
	require.True(t, ok)
	require.NoError(t, c.Drop(ctx, mode))
	page()
	require.True(t, modeNamed(ctx, t, c), "without the index the diagnostics name the filter")

	_, err = c.Ensure(ctx, 0)
	require.NoError(t, err)
	page()
	require.False(t, modeNamed(ctx, t, c), "with the index the read runs quiet")
}

// modeNamed says whether the server's diagnostics name a missing index on
// the query log's mode. The other checks are no business of this test: an
// in-memory test server always warns about its storage.
func modeNamed(ctx context.Context, t *testing.T, c *Client) bool {
	t.Helper()
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	for _, ch := range checks {
		if ch.ID == "queries.missing_indexes" && strings.Contains(ch.Summary+" "+ch.Detail, "QueryLog.mode") {
			return true
		}
	}
	return false
}
