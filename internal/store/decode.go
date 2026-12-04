package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// Millis is t as the graph keeps an instant: milliseconds since the epoch.
// It is what an i64 parameter of a time carries.
func Millis(t time.Time) int64 { return t.UnixMilli() }

// TimeAt is an instant the graph kept, in milliseconds since the epoch: UTC,
// at millisecond precision — the one form a time.Time has in this store.
func TimeAt(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// Row is one object of a value_map: the properties the node has, and only
// those — an absent property is not a key. The accessors read a property by
// its name and remember the first value they could not read: a test's
// `require.NoError(t, row.Err())` at the end of a row says the row was
// well-formed. A number the server computed comes as `20.0`: Int64 and Int
// read it as 20. A Row's methods remember that on the row itself: range the
// slice by its index (`rows[i].Str(…)`, `rows[i].Err()`), never by copy.
type Row struct {
	props map[string]json.RawMessage
	err   error
}

// Rows decodes a value_map's answer into one Row per object; no answer is no
// rows.
func Rows(raw json.RawMessage) ([]Row, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var objects []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &objects); err != nil {
		return nil, fmt.Errorf("a value_map's answer: %w", err)
	}
	rows := make([]Row, len(objects))
	for i, object := range objects {
		rows[i] = Row{props: object}
	}
	return rows, nil
}

// Decode fills dst — a pointer to a slice of structs — with the objects of a
// value_map's answer: a field from the property of its `json` tag (`$id`
// included), absent as the zero value. A number the server computed is read
// into an integer field as the integer it is (`20.0` into 20). An instant is
// an i64 of milliseconds: read it into an int64 and call TimeAt, or read the
// row with Rows and Time.
func Decode(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return fmt.Errorf("a value_map's answer: %w", err)
	}
	clean, err := json.Marshal(wholeNumbers(value))
	if err != nil {
		return fmt.Errorf("a value_map's answer: %w", err)
	}
	if err := json.Unmarshal(clean, dst); err != nil {
		return fmt.Errorf("a value_map's answer into %T: %w", dst, err)
	}
	return nil
}

// wholeNumbers rewrites every number of the value that is whole — `20.0`,
// `2e3` — as the integer it is, so encoding/json can read it into an int64.
func wholeNumbers(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = wholeNumbers(item)
		}
		return v
	case []any:
		for i, item := range v {
			v[i] = wholeNumbers(item)
		}
		return v
	case json.Number:
		if _, err := v.Int64(); err == nil {
			return v
		}
		if f, err := v.Float64(); err == nil && f == math.Trunc(f) && f >= math.MinInt64 && f < math.MaxInt64 {
			return int64(f)
		}
		return v
	default:
		return value
	}
}

// Err is the first property that could not be read, if one was.
func (r *Row) Err() error {
	if r == nil {
		return nil
	}
	return r.err
}

// Has reports whether the node has the property.
func (r *Row) Has(prop string) bool {
	if r == nil {
		return false
	}
	_, ok := r.props[prop]
	return ok
}

// Keys are the node's properties, sorted.
func (r *Row) Keys() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.props))
	for key := range r.props {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

// Raw is a property as the server sent it.
func (r *Row) Raw(prop string) (json.RawMessage, bool) {
	if r == nil {
		return nil, false
	}
	raw, ok := r.props[prop]
	return raw, ok
}

// ID is the node's `$id`, 0 when the answer did not carry it.
func (r *Row) ID() int64 { return r.Int64("$id") }

// Str is a string property, "" when absent.
func (r *Row) Str(prop string) string {
	if r == nil {
		return ""
	}
	raw, ok := r.props[prop]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		r.fail(prop, err)
		return ""
	}
	return s
}

// Int64 is an integer property — `20` or `20.0` — 0 when absent.
func (r *Row) Int64(prop string) int64 {
	n, ok := r.number(prop)
	if !ok {
		return 0
	}
	if i, err := n.Int64(); err == nil {
		return i
	}
	f, err := n.Float64()
	if err != nil || f != math.Trunc(f) || f < math.MinInt64 || f >= math.MaxInt64 {
		if err == nil {
			err = fmt.Errorf("not a whole number: %s", n.String())
		}
		r.fail(prop, err)
		return 0
	}
	return int64(f)
}

// Int is an integer property as an int; a value beyond it is an error.
func (r *Row) Int(prop string) int {
	n := r.Int64(prop)
	if n < int64(math.MinInt) || n > int64(math.MaxInt) {
		r.fail(prop, fmt.Errorf("beyond an int: %d", n))
		return 0
	}
	return int(n)
}

// Float64 is a number property, 0 when absent.
func (r *Row) Float64(prop string) float64 {
	n, ok := r.number(prop)
	if !ok {
		return 0
	}
	f, err := n.Float64()
	if err != nil {
		r.fail(prop, err)
		return 0
	}
	return f
}

// Float32 is a number property as the float a score is, 0 when absent.
func (r *Row) Float32(prop string) float32 { return float32(r.Float64(prop)) }

// Bool is a boolean property, false when absent.
func (r *Row) Bool(prop string) bool {
	if r == nil {
		return false
	}
	raw, ok := r.props[prop]
	if !ok {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		r.fail(prop, err)
		return false
	}
	return b
}

// Time is an instant property, the zero time when absent.
func (r *Row) Time(prop string) time.Time {
	if !r.Has(prop) {
		return time.Time{}
	}
	return TimeAt(r.Int64(prop))
}

// TimePtr is an instant property, nil when absent.
func (r *Row) TimePtr(prop string) *time.Time {
	if !r.Has(prop) {
		return nil
	}
	t := TimeAt(r.Int64(prop))
	return &t
}

// Strs is a string-array property, nil when absent.
func (r *Row) Strs(prop string) []string {
	if r == nil {
		return nil
	}
	raw, ok := r.props[prop]
	if !ok {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		r.fail(prop, err)
		return nil
	}
	return out
}

// Vec is a vector property, nil when absent.
func (r *Row) Vec(prop string) []float32 {
	if r == nil {
		return nil
	}
	raw, ok := r.props[prop]
	if !ok {
		return nil
	}
	var out []float32
	if err := json.Unmarshal(raw, &out); err != nil {
		r.fail(prop, err)
		return nil
	}
	return out
}

// JSON is a property stored as JSON text — an audit row's detail — as JSON;
// `{}` when absent or empty.
func (r *Row) JSON(prop string) json.RawMessage {
	s := r.Str(prop)
	if s == "" {
		return json.RawMessage(`{}`)
	}
	if !json.Valid([]byte(s)) {
		r.fail(prop, errors.New("not JSON text"))
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(s)
}

func (r *Row) number(prop string) (json.Number, bool) {
	if r == nil {
		return "", false
	}
	raw, ok := r.props[prop]
	if !ok {
		return "", false
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		r.fail(prop, err)
		return "", false
	}
	return n, true
}

func (r *Row) fail(prop string, err error) {
	if r.err == nil {
		r.err = fmt.Errorf("the property %s: %w", prop, err)
	}
}
