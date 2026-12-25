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

// TestAnswerIsTheListingWithNoFields: a search asked for no fields answers the five default keys, in the hit's
// order, under the mode the search ran in — and the hit's bundle beside them where the search named none: an
// agent that cannot tell a hit's base cannot read the concept. Every default key is one a hit has.
func TestAnswerIsTheListingWithNoFields(t *testing.T) {
	for _, c := range []struct{ name, bundle, want string }{
		{"a bundle named: the five keys", "ops", `{"path":"notes/backups","title":"Backups","heading":"H","score":0.5,"snippet":"a line"}`},
		{"no bundle named: the hit's bundle first", "", `{"bundle":"ops","path":"notes/backups","title":"Backups","heading":"H","score":0.5,"snippet":"a line"}`},
	} {
		out := searchshape.Answer(&service.Result{Mode: "hybrid", Hits: []service.Hit{hit()}}, nil, c.bundle)
		assert.Equal(t, "hybrid", out.Mode, c.name)
		raw, err := json.Marshal(out.Hits[0])
		require.NoError(t, err)
		assert.Equal(t, c.want, string(raw), c.name)
		assert.NotContains(t, string(raw), searchshape.FieldText, "%s: no passage", c.name)
	}
	for _, key := range searchshape.DefaultKeys {
		assert.Contains(t, searchshape.HitKeys, key, "a default key is one a hit has")
	}
	assert.NotContains(t, searchshape.DefaultKeys, searchshape.FieldText)
	assert.NotContains(t, searchshape.DefaultKeys, "description")
}

// TestAnswerKeepsTheNamedKeys: fields name what a hit carries — exactly that, in the hit's order; the hit's
// bundle is the caller's to name where keys are named, a bundle given or not.
func TestAnswerKeepsTheNamedKeys(t *testing.T) {
	out := searchshape.Answer(&service.Result{Hits: []service.Hit{hit()}}, []string{searchshape.FieldText, searchshape.FieldPath}, "")
	raw, err := json.Marshal(out.Hits[0])
	require.NoError(t, err)
	assert.Equal(t, `{"path":"notes/backups","text":"the passage"}`, string(raw))
	// The fifteen that are not the passage are one fields away, as they were.
	out = searchshape.Answer(&service.Result{Hits: []service.Hit{hit()}}, searchshape.ListingKeys, "")
	raw, err = json.Marshal(out.Hits[0])
	require.NoError(t, err)
	assert.Equal(t, searchshape.ListingKeys, keysOf(t, raw))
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
