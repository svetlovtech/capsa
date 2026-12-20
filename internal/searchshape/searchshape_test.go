package searchshape_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
)

// hit is a hit with every key set, as a search answers one.
func hit() service.Hit {
	return service.Hit{Bundle: "ops", Path: "notes/backups", Type: "Note", Title: "Backups", Description: "D", Status: "stable",
		TrustTier: "unverified", Stale: true, Heading: "H", Text: "the passage", Score: 0.5, Version: 2,
		Snippet: "a line", Links: 2, Tags: []string{"backup"}, Updated: "2026-12-17T10:00:00Z"}
}

// keysOf is the object's keys in the order its bytes carry them.
func keysOf(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	require.NoError(t, err)
	require.Equal(t, json.Delim('{'), tok)
	var keys []string
	for dec.More() {
		key, err := dec.Token()
		require.NoError(t, err)
		keys = append(keys, key.(string))
		var value json.RawMessage
		require.NoError(t, dec.Decode(&value))
	}
	return keys
}

// TestAnswerIsTheListingWithNoFields: a search asked for no fields answers every key of a hit but
// the passage, in the hit's order, under the mode the search ran in.
func TestAnswerIsTheListingWithNoFields(t *testing.T) {
	out := searchshape.Answer(&service.Result{Mode: "hybrid", Hits: []service.Hit{hit()}}, nil)
	assert.Equal(t, "hybrid", out.Mode)
	raw, err := json.Marshal(out.Hits[0])
	require.NoError(t, err)
	assert.Equal(t, searchshape.ListingKeys, keysOf(t, raw))
	assert.NotContains(t, string(raw), searchshape.FieldText)
}

// TestAnswerKeepsTheNamedKeys: fields name what a hit carries — exactly that, in the hit's order.
func TestAnswerKeepsTheNamedKeys(t *testing.T) {
	out := searchshape.Answer(&service.Result{Hits: []service.Hit{hit()}}, []string{searchshape.FieldText, searchshape.FieldPath})
	raw, err := json.Marshal(out.Hits[0])
	require.NoError(t, err)
	assert.Equal(t, `{"path":"notes/backups","text":"the passage"}`, string(raw))
}

// TestHitsCarryATitleAndAnArray: a title is never empty — the path's last segment stands in — and
// tags are an array, empty when the concept has none.
func TestHitsCarryATitleAndAnArray(t *testing.T) {
	h := hit()
	h.Title, h.Tags = "  ", nil
	hits := searchshape.Hits([]service.Hit{h}, nil)
	assert.Equal(t, "backups", hits[0].Title)
	raw, err := json.Marshal(hits[0])
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"tags":[]`)
	assert.Equal(t, searchshape.HitKeys, keysOf(t, raw))
}

// TestKeepsIsEveryKeyWithNoProjection: a hit with no projection keeps every key; one with a
// projection keeps what the projection named.
func TestKeepsIsEveryKeyWithNoProjection(t *testing.T) {
	h := hit()
	whole := searchshape.NewHit(&h, nil)
	assert.True(t, whole.Keeps(searchshape.FieldText))
	projected := searchshape.NewHit(&h, searchshape.Projection([]string{searchshape.FieldPath}))
	assert.True(t, projected.Keeps(searchshape.FieldPath))
	assert.False(t, projected.Keeps(searchshape.FieldText))
	assert.Equal(t, slices.DeleteFunc(slices.Clone(searchshape.HitKeys), func(key string) bool { return key == searchshape.FieldText }),
		searchshape.ListingKeys)
}
