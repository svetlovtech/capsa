package helixdb

// Tests against a live server: HELIX_URL names it, and without it they skip
// — a skip is not a pass. The server is theirs alone: they create nodes of
// the label HelixProbe and an index over it, and remove both.

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/require"
)

const probeLabel = "HelixProbe"

// probeKey is the index of the probe label: unique on key.
var probeKey = Index{"probe.key", helix.NodeUniqueEqualityIndex(probeLabel, "key")}

// live is a client of the server at HELIX_URL.
func live(t *testing.T) (*Client, context.Context) {
	t.Helper()
	raw := os.Getenv("HELIX_URL")
	if raw == "" {
		t.Skip("HELIX_URL is not set: the test needs a HelixDB server")
	}
	c, err := New(raw)
	require.NoError(t, err)
	// Two minutes: a build on an empty label takes far less, and a wait
	// that does not end is a failure, not a hang.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return c, ctx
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

	// The vector indexes of a width no model of ours may have: 3.
	narrow := []Index{
		{IdxChunkVector, helix.NodeVectorIndex(LabelChunk, "embedding", 3, helix.VectorDistanceCosine)},
		{IdxEpisodeVec, helix.NodeVectorIndex(LabelEpisode, "embedding", 3, helix.VectorDistanceCosine)},
	}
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
	for _, ix := range []Index{
		{IdxChunkVector, helix.NodeVectorIndex(LabelChunk, "embedding", 4, helix.VectorDistanceCosine)},
		{IdxEpisodeVec, helix.NodeVectorIndex(LabelEpisode, "embedding", 4, helix.VectorDistanceCosine)},
	} {
		require.NoError(t, c.Drop(ctx, ix))
	}
}

func TestLiveCypherRoundTrip(t *testing.T) {
	c, ctx := live(t)
	key := "round-trip"
	t.Cleanup(func() {
		_, err := c.Cypher(ctx, "probe_delete", "MATCH (n:"+probeLabel+" {key: $key}) DETACH DELETE n", map[string]any{"key": key})
		require.NoError(t, err)
	})

	res, err := c.Cypher(ctx, "probe_create",
		"CREATE (n:"+probeLabel+" {key: $key, at: datetime($at), tags: $tags}) RETURN id(n) AS id, n.at AS at, n.tags AS tags",
		map[string]any{"key": key, "at": "2026-12-04T10:20:30.123Z", "tags": []string{"a", "b"}})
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
			map[string]any{"key": key, "since": tc.param})
		require.NoError(t, err)
		require.Equal(t, int64(tc.n), mustInt(t, res.Rows[0][0]))
	}

	// An unknown parameter is the server's refusal, and it has a code.
	_, err = c.Cypher(ctx, "probe_missing", "MATCH (n:"+probeLabel+" {key: $missing}) RETURN n.key AS key", nil)
	require.Equal(t, "parameter_missing", CodeOf(err))
}

// TestLiveUniqueIndexHoldsUnderConcurrentCreates is what the users' logins
// and the tokens' names lean on: six clients create one key at once, and
// the store holds one node.
func TestLiveUniqueIndexHoldsUnderConcurrentCreates(t *testing.T) {
	c, ctx := live(t)
	require.NoError(t, c.Drop(ctx, probeKey))
	_, err := c.Cypher(ctx, "probe_wipe", "MATCH (n:"+probeLabel+") DETACH DELETE n", nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := c.Cypher(ctx, "probe_wipe", "MATCH (n:"+probeLabel+") DETACH DELETE n", nil)
		require.NoError(t, err)
		require.NoError(t, c.Drop(ctx, probeKey))
	})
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
				map[string]any{"key": "one-key", "who": who})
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
		require.Contains(t, []string{"unique_constraint_violation", "transaction_conflict"}, code)
		require.Positive(t, n)
	}
	res, err := c.Cypher(ctx, "probe_rows", "MATCH (n:"+probeLabel+" {key: $key}) RETURN count(n) AS n", map[string]any{"key": "one-key"})
	require.NoError(t, err)
	require.Equal(t, int64(1), mustInt(t, res.Rows[0][0]))
	require.True(t, did)
}

// TestLiveRetryKeepsAHotNodeWritable: four writers update one node
// twenty-five times each, through the store's retry, and every write ends
// well. How many sends conflict is not asserted: it depends on timing.
func TestLiveRetryKeepsAHotNodeWritable(t *testing.T) {
	c, ctx := live(t)
	wipe := func() {
		_, err := c.Cypher(ctx, "probe_wipe", "MATCH (n:"+probeLabel+") DETACH DELETE n", nil)
		require.NoError(t, err)
	}
	wipe()
	t.Cleanup(wipe)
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
						map[string]any{"key": "hot", "v": w*1000 + i})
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

func mustInt(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(json.Number)
	require.True(t, ok, "a count comes back as a number, %T", v)
	i, err := n.Int64()
	require.NoError(t, err)
	return i
}
