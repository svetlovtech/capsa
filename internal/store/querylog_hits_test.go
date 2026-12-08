package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The row keeps the keys of the concepts its search answered — the first
// QueryLogHits, in the answer's order — and who asked and of what bundle;
// every read of a row answers them, and a row written without them reads
// without the property, as every row written before the property holds none.
func TestQueryLogKeepsTheHitsOfASearch(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	keys := []string{"one/deploy.md", "one/rollback.md", "two/monitoring.md"}
	require.NoError(t, r.QueryLog(ctx, tokenTok, toolMemorySearch, "q", "bundle-id", modeVector, time.Millisecond, 3, nil, keys))
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "none", "", modeFTS, time.Millisecond, 0, nil, nil))

	queries, err := r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 2)
	assert.Equal(t, keys, queries[1].Hits, "the answer's keys, in its order")
	assert.Equal(t, tokenTok, queries[1].TokenID)
	assert.Equal(t, "bundle-id", queries[1].Bundle)
	assert.Nil(t, queries[0].Hits, "an empty answer makes no property")
	assert.Empty(t, queries[0].TokenID)
	assert.Empty(t, queries[0].Bundle)
	row, found, err := r.One(ctx, helixdb.LabelQueryLog, "query", "none", "hits")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, row.Has("hits"), "no property is written for no hit")

	before, err := r.QueriesBefore(ctx, queries[0].ID+1, toolMemorySearch, "", 10)
	require.NoError(t, err)
	require.Len(t, before, 2)
	assert.Equal(t, keys, before[1].Hits)
	assert.Equal(t, tokenTok, before[1].TokenID)
	one, err := r.QueryByID(ctx, queries[1].ID)
	require.NoError(t, err)
	assert.Equal(t, keys, one.Hits)
	assert.Equal(t, "bundle-id", one.Bundle)
	one, err = r.QueryByID(ctx, queries[0].ID)
	require.NoError(t, err)
	assert.Nil(t, one.Hits)
}

// More keys than a row keeps are cut to the first QueryLogHits, and an empty
// one is left out.
func TestQueryLogHitsKeepTheFirstEight(t *testing.T) {
	nine := []string{"a/1", "a/2", "a/3", "a/4", "a/5", "a/6", "a/7", "a/8", "a/9"}
	assert.Equal(t, nine[:QueryLogHits], queryLogHits(nine))
	assert.Equal(t, []string{"a/1", "a/2"}, queryLogHits([]string{"", "a/1", "", "a/2"}))
	assert.Nil(t, queryLogHits(nil))
	assert.Equal(t, 8, QueryLogHits)
}

// The decode of a row: one that keeps the concepts it answered, and one
// without the property.
func TestQueryEntryOfReadsWhatARowHas(t *testing.T) {
	props := map[string]json.RawMessage{
		"nid":        json.RawMessage(`7`),
		"tool":       json.RawMessage(`"memory_search"`),
		"query":      json.RawMessage(`"q"`),
		"mode":       json.RawMessage(`"vector"`),
		"latency_ms": json.RawMessage(`12`),
		"results":    json.RawMessage(`2`),
		"top_score":  json.RawMessage(`0.5`),
		"at":         json.RawMessage(`1796747193000`),
	}
	with := make(map[string]json.RawMessage, len(props)+3)
	for k, v := range props {
		with[k] = v
	}
	with["token_id"] = json.RawMessage(`"tok"`)
	with["bundle"] = json.RawMessage(`"bun"`)
	with["hits"] = json.RawMessage(`["a/one.md","a/two.md"]`)
	e, err := queryEntryOf(&Row{props: with})
	require.NoError(t, err)
	assert.Equal(t, int64(7), e.ID)
	assert.Equal(t, []string{"a/one.md", "a/two.md"}, e.Hits)
	assert.Equal(t, "tok", e.TokenID)
	assert.Equal(t, "bun", e.Bundle)
	require.NotNil(t, e.TopScore)
	assert.Equal(t, float32(0.5), *e.TopScore)
	assert.True(t, time.UnixMilli(1796747193000).Equal(e.CreatedAt))

	e, err = queryEntryOf(&Row{props: props})
	require.NoError(t, err)
	assert.Nil(t, e.Hits)
	assert.Empty(t, e.TokenID)
	assert.Empty(t, e.Bundle)
	assert.Equal(t, 2, e.Results)
}
