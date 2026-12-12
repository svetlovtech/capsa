package postgres

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The plan of the near pass's statement on a bundle the planner weighs: 1,000 concepts of three chunks beside
// another bundle's 100. Every vector is a unit vector on one axis — the same each run — and the statistics are
// the seed's. The statement orders the chunks by its distance to its key, a parameter: with a sequential scan and
// a sort refused, the index of the vector search answers in that order and nothing is sorted by the distance.
// Which of the ways the planner takes on a bundle is its own, on its statistics and its settings.

const (
	nearPlanConcepts = 1000
	nearPlanOther    = 100
	nearPlanChunks   = 3
)

func nearPlanVector(i int) []float32 {
	return nearAxis(i % store.VectorDim)
}

// nearPlanSeed writes a bundle of concepts of three chunks, every chunk with a vector of the model, and answers
// the first concept's id.
func nearPlanSeed(t *testing.T, s *Store, slug string, concepts int) (first int64) {
	t.Helper()
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, slug, slug, "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	for c := range concepts {
		in := make([]store.ChunkInput, nearPlanChunks)
		vecs := make([][]float32, nearPlanChunks)
		for i := range in {
			in[i] = store.ChunkInput{Ord: i, Text: fmt.Sprintf("%s %d %d", slug, c, i)}
			vecs[i] = nearPlanVector(c*nearPlanChunks + i)
		}
		path := fmt.Sprintf("n-%04d", c)
		res, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: path, Type: "Note",
			Status: okf.StatusStable, Content: path, ContentHash: "h-" + path}, b, "seeder", store.WriteOptions{Chunks: in})
		require.NoError(t, err)
		n, err := s.SetChunkEmbeddings(ctx, res.ID, res.Version, nearModel, []int{0, 1, 2}, vecs)
		require.NoError(t, err)
		require.Equal(t, nearPlanChunks, n)
		if c == 0 {
			first = res.ID
		}
	}
	return first
}

// nearPlanNodes is a plan as one line a node: its type and what it reads, then one line a sort key of its.
func nearPlanNodes(plan string) ([]string, error) {
	var parsed []struct {
		Plan map[string]json.RawMessage `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(plan), &parsed); err != nil {
		return nil, err
	}
	var nodes []string
	var walk func(node map[string]json.RawMessage)
	walk = func(node map[string]json.RawMessage) {
		var parts []string
		for _, key := range []string{"Node Type", "Relation Name", "Alias", "Index Name"} {
			var text string
			if json.Unmarshal(node[key], &text) == nil && text != "" {
				parts = append(parts, key+": "+text)
			}
		}
		nodes = append(nodes, strings.Join(parts, " | "))
		var keys []string
		if json.Unmarshal(node["Sort Key"], &keys) == nil {
			for _, key := range keys {
				nodes = append(nodes, "Sort Key: "+key)
			}
		}
		var children []map[string]json.RawMessage
		if json.Unmarshal(node["Plans"], &children) == nil {
			for _, child := range children {
				walk(child)
			}
		}
	}
	for _, entry := range parsed {
		walk(entry.Plan)
	}
	return nodes, nil
}

func TestNearPassAsksTheVectorIndex(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	first := nearPlanSeed(t, s, "near-plan", nearPlanConcepts)
	nearPlanSeed(t, s, "near-other", nearPlanOther)
	_, err := db.ExecContext(ctx, `ANALYZE`)
	require.NoError(t, err)

	var version int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT version FROM concepts WHERE id = $1`, first).Scan(&version))
	c := nearWaiting{id: first, version: version, key: ""}
	key, own, ok, err := s.nearKey(ctx, c, nearModel)
	require.NoError(t, err)
	require.True(t, ok, "the concept waits and every chunk carries the model's vector")
	require.True(t, key.Valid, "the mean of three vectors is a key")
	require.Equal(t, nearPlanChunks, own)
	statement := s.nearStatement(c, nearModel, key, own)

	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }() // before any assertion can end the test with the transaction open
	require.NoError(t, setVectorSettings(ctx, tx))
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off; SET LOCAL enable_sort = off`)
	require.NoError(t, err)
	plan, err := explainJSON(ctx, tx, statement)
	require.NoError(t, err)
	nodes, err := nearPlanNodes(plan)
	require.NoError(t, err)
	for _, node := range nodes {
		t.Log(node)
	}
	require.Contains(t, nodes, "Node Type: Index Scan | Relation Name: chunks | Alias: k | Index Name: "+vectorIndex,
		"the chunks are read through the index of the vector search")
	for _, node := range nodes {
		require.NotContains(t, node, "<=>", "the order is the index's: nothing is sorted by the distance")
	}
}
