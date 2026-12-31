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

// TestAnswerOfTheNearestWordsIsShort: when only the nearest words answered, a hit is where the concept is —
// its path and its title — whatever fields asked for, with the bundle beside them where the search named
// none; and the answer carries low_confidence: nothing was found, and read before trusting.
func TestAnswerOfTheNearestWordsIsShort(t *testing.T) {
	r := &service.Result{Mode: "fts", Similar: "similar", LowConfidence: true, Hits: []service.Hit{hit(), hit()}}
	for _, c := range []struct {
		name    string
		bundle  string
		fields  []string
		hitJSON string
	}{
		{"a bundle named", "ops", nil, `{"path":"notes/backups","title":"Backups"}`},
		{"no bundle named: the bundle first", "", nil, `{"bundle":"ops","path":"notes/backups","title":"Backups"}`},
		{"fields asked for are not answered", "ops", []string{searchshape.FieldText, "score"}, `{"path":"notes/backups","title":"Backups"}`},
	} {
		out := searchshape.Answer(r, c.fields, c.bundle)
		assert.True(t, out.LowConfidence, c.name)
		assert.Equal(t, "similar", out.Similar, c.name)
		require.Len(t, out.Hits, 2, c.name)
		raw, err := json.Marshal(out.Hits[0])
		require.NoError(t, err)
		assert.Equal(t, c.hitJSON, string(raw), c.name)
	}
	for _, key := range searchshape.SimilarKeys {
		assert.Contains(t, searchshape.HitKeys, key, "a key of the nearest words is one a hit has")
	}
	assert.NotContains(t, searchshape.SimilarKeys, searchshape.FieldText)
}

// TestOpenedIsSaidLastWhateverTheProjectionKeeps: a hit whose document stands in the answer carries
// opened last — after the keys the projection kept, after the whole hit when there is no projection,
// and alone when the projection kept no key the hit has: the mark is spliced in by hand, and the
// bytes are one object in every case. A hit whose document does not stand carries no mark.
func TestOpenedIsSaidLastWhateverTheProjectionKeeps(t *testing.T) {
	bare := hit()
	bare.Description = "" // the one key an empty value leaves out: a projection naming it alone keeps nothing
	for _, c := range []struct {
		name string
		h    *service.Hit
		keep []string
		want string
	}{
		{"after the keys the projection kept", &bare, []string{searchshape.FieldPath, searchshape.FieldTitle},
			`{"path":"notes/backups","title":"Backups","opened":true}`},
		{"alone: the projection kept no key", &bare, []string{"description"}, `{"opened":true}`},
		{"after the whole hit", &bare, nil,
			`{"bundle":"ops","path":"notes/backups","type":"Note","title":"Backups","status":"stable","trust_tier":"unverified","stale":true,` +
				`"heading":"H","text":"the passage","score":0.5,"version":2,"snippet":"a line","links":2,"tags":["backup"],` +
				`"updated":"2026-12-17T10:00:00Z","opened":true}`},
	} {
		opened := searchshape.NewHit(c.h, searchshape.Projection(c.keep))
		opened.Opened = true
		raw, err := json.Marshal(opened)
		require.NoError(t, err, c.name)
		assert.Equal(t, c.want, string(raw), c.name)
	}
	shut := searchshape.NewHit(&bare, searchshape.Projection([]string{searchshape.FieldPath}))
	raw, err := json.Marshal(shut)
	require.NoError(t, err)
	assert.Equal(t, `{"path":"notes/backups"}`, string(raw), "no document in the answer: the projection as it was")
}
