package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rowsOf(t *testing.T, raw string) []Row {
	t.Helper()
	rows, err := Rows(json.RawMessage(raw))
	require.NoError(t, err)
	return rows
}

// A value_map's object carries only the properties the node has; a number
// the server computed is `20.0`; an instant is an integer of epoch
// milliseconds. Every accessor reads what is there and nothing else.
func TestRowReadsWhatTheNodeHas(t *testing.T) {
	rows := rowsOf(t, `[{"$id":145348,"name":"ann","seq":20.0,"version":1,"at":1796417049447,"scopes":["read","write"],
		"pending":false,"score":0.75,"until":1796417139447.0,"detail":"{\"version\":3}"}]`)
	require.Len(t, rows, 1)
	row := &rows[0]

	assert.Equal(t, int64(145348), row.ID())
	assert.Equal(t, actorAnn, row.Str("name"))
	assert.Equal(t, int64(20), row.Int64(auditSeqProp), "the server's f64 is the integer it is")
	assert.Equal(t, 20, row.Int(auditSeqProp))
	assert.Equal(t, 1, row.Int(extraVersion))
	assert.Equal(t, TimeAt(1796417049447), row.Time("at"))
	assert.Equal(t, time.UnixMilli(1796417139447).UTC(), row.Time("until"))
	assert.Equal(t, []string{ScopeRead, "write"}, row.Strs("scopes"))
	assert.False(t, row.Bool(chunkPendingProp))
	assert.InEpsilon(t, 0.75, row.Float32("score"), 1e-6)
	assert.JSONEq(t, `{"version":3}`, string(row.JSON("detail")))
	require.NoError(t, row.Err())
	assert.Equal(t, []string{"$id", "at", "detail", "name", chunkPendingProp, "scopes", "score", auditSeqProp, "until", extraVersion}, row.Keys())

	// Absent properties: the zero value, and no error — an absent property
	// is how the graph says "none".
	assert.Empty(t, row.Str("nope"))
	assert.True(t, row.Has("name"))
	assert.False(t, row.Has("nope"))
	assert.Zero(t, row.Int64("nope"))
	assert.Zero(t, row.Int("nope"))
	assert.False(t, row.Bool("nope"))
	assert.Nil(t, row.Strs("nope"))
	assert.Nil(t, row.Vec("embedding"))
	assert.True(t, row.Time("nope").IsZero())
	assert.Nil(t, row.TimePtr("nope"))
	assert.JSONEq(t, `{}`, string(row.JSON("nope")))
	require.NoError(t, row.Err())

	// An instant that is there: a pointer for an optional one.
	at := row.TimePtr("at")
	require.NotNil(t, at)
	assert.Equal(t, time.UnixMilli(1796417049447).UTC(), *at)
}

// A property that is not what an accessor expects is remembered on the row,
// once, and never panics: the first misread is the error.
func TestRowRemembersAMisread(t *testing.T) {
	rows := rowsOf(t, `[{"$id":7,"n":"twenty","t":"not a time","vec":[0.25,0.5],"big":9.3e18}]`)
	row := &rows[0]
	assert.Zero(t, row.Int64("n"))
	assert.Zero(t, row.Int64("t"))
	assert.Equal(t, []float32{0.25, 0.5}, row.Vec("vec"))
	require.Error(t, row.Err())
	require.ErrorContains(t, row.Err(), "the property n")
	assert.Zero(t, row.Int64("big"), "beyond an int64")
	assert.Equal(t, int64(7), row.ID(), "a misread leaves the other properties readable")

	// A whole number is read whatever its spelling; a fraction is not an integer.
	rows = rowsOf(t, `[{"a":2e3,"b":2.5,"c":20,"d":1.0,"e":7}]`)
	row = &rows[0]
	assert.Equal(t, int64(2000), row.Int64("a"))
	assert.InDelta(t, 2.5, row.Float64("b"), 0)
	assert.Zero(t, row.Int64("b"), "a fraction is not an integer: an error, remembered")
	assert.Equal(t, int64(20), row.Int64("c"))
	assert.Equal(t, int64(1), row.Int64("d"))
	assert.Equal(t, int64(7), row.Int64("e"), "the integer after the misread is still read")
	require.ErrorContains(t, row.Err(), "the property b")
}

// A nil row — a lane that was not in the answer — reads as empty and is
// never a panic.
func TestANilRowIsEmpty(t *testing.T) {
	var row *Row
	assert.False(t, row.Has("x"))
	assert.Zero(t, row.ID())
	assert.Empty(t, row.Str("x"))
	assert.Nil(t, row.TimePtr("x"))
	assert.NoError(t, row.Err())
}

// No answer is no rows; an answer that is not a list of objects is an error.
func TestRowsOfNoAnswer(t *testing.T) {
	for _, raw := range []string{"", "null", "[]"} {
		rows, err := Rows(json.RawMessage(raw))
		require.NoError(t, err, "%q", raw)
		assert.Empty(t, rows, "%q", raw)
	}
	_, err := Rows(json.RawMessage(`[7]`))
	require.Error(t, err)
	_, err = Rows(json.RawMessage(`not json`))
	require.Error(t, err)
}
