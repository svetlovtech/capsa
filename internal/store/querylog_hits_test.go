package store

import (
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// A row written without hits has no property for them: the absence is the
// default, never an empty array.
func TestAQueryLogRowWithoutHitsHasNoProperty(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "none", "", modeFTS, time.Millisecond, 0, nil, nil))
	row, found, err := r.One(ctx, helixdb.LabelQueryLog, "query", "none", "hits")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, row.Has("hits"), "no property is written for no hit")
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
	maps.Copy(with, props)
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
