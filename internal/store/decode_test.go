package store

import (
	"encoding/json"
	"math"
	"strings"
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

// tokenNode is what a test reads of a node: one field per property.
type tokenNode struct {
	ID     string   `json:"id"`
	N      int64    `json:"n"`
	Count  int      `json:"count"`
	At     int64    `json:"at"`
	Scopes []string `json:"scopes"`
	Active bool     `json:"active"`
	Model  string   `json:"embedding_model"`
}

// Decode fills a slice of structs from a value_map: by the json tag, `$id`
// included; a number the server computed lands in an integer field; what a
// struct does not name is dropped, and what the node lacks stays zero.
func TestDecodeIntoStructs(t *testing.T) {
	var nodes []tokenNode
	err := Decode(json.RawMessage(`[
		{"$id":145348,"id":"a","n":20.0,"count":3,"at":1796417049447,"scopes":["read"],"active":true,"embedding_model":"bge-m3","extra":"dropped"},
		{"$id":2,"id":"b","n":21,"count":4}]`), &nodes)
	require.NoError(t, err)
	require.Len(t, nodes, 2)
	assert.Equal(t, tokenNode{ID: "a", N: 20, Count: 3, At: 1796417049447, Scopes: []string{ScopeRead}, Active: true, Model: "bge-m3"}, nodes[0])
	assert.Equal(t, tokenNode{ID: "b", N: 21, Count: 4}, nodes[1], "the node's missing properties are zero values")

	for _, raw := range []string{"", "null", "[]"} {
		require.NoError(t, Decode(json.RawMessage(raw), &nodes))
	}
	err = Decode(json.RawMessage(`[{"n":"twenty"}]`), &nodes)
	require.Error(t, err, "a string where an integer is")
}

// wholeNumbers rewrites a number that is whole whatever its spelling —
// `20.0`, `2e3` — as the integer it is, and leaves a fraction, a number
// beyond the exact and a string alone.
func TestWholeNumbers(t *testing.T) {
	var value any
	dec := json.NewDecoder(strings.NewReader(`{"a":20.0,"b":[2e3,2.5],"c":"20.0","d":1e300,"e":9007199254740993}`))
	dec.UseNumber()
	require.NoError(t, dec.Decode(&value))
	out, err := json.Marshal(wholeNumbers(value))
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":20,"b":[2000,2.5],"c":"20.0","d":1e300,"e":9007199254740993}`, string(out))
}

// Millis and TimeAt are one instant's two forms: an i64 of milliseconds and
// a time at millisecond precision, UTC.
func TestMillisAndTimeAt(t *testing.T) {
	at := time.Date(2026, 12, 4, 12, 34, 56, 789_000_000, time.FixedZone("MSK", 3*3600))
	ms := Millis(at)
	assert.Equal(t, at.UnixMilli(), ms)
	back := TimeAt(ms)
	assert.Equal(t, time.UTC, back.Location())
	assert.Zero(t, back.Nanosecond()%int(time.Millisecond), "no finer than a millisecond")
	assert.Equal(t, time.Date(2026, 12, 4, 9, 34, 56, 789_000_000, time.UTC), back)
	assert.Equal(t, ms, Millis(back), "the round trip loses nothing the graph keeps")

	assert.True(t, TimeAt(0).Equal(time.Unix(0, 0).UTC()))
	assert.Equal(t, int64(math.MinInt64+796), Millis(time.UnixMilli(math.MinInt64+796)), "the whole range of the i64")
}
