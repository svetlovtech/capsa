package embed

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/metrics"
)

// seriesOf reads a body of the text format: each series' value by its whole name, labels included.
func seriesOf(t *testing.T) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	for line := range strings.SplitSeq(strings.TrimSuffix(string(metrics.Default().Body()), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, " ")
		require.True(t, found, "a value on the line %q", line)
		v, err := strconv.ParseFloat(value, 64)
		require.NoError(t, err, "the value on the line %q", line)
		out[name] = v
	}
	return out
}

// movedBy is how much one series grew while run was made.
func movedBy(t *testing.T, name string, run func()) float64 {
	t.Helper()
	before := seriesOf(t)[name]
	run()
	return seriesOf(t)[name] - before
}

// An ask for vectors is counted by its outcome, and the query cache by its hits and its lookups: a vector the
// cache answered is no request, two looks at one query are two lookups and one hit, a batch that runs out of time
// is split and answered in the end, a client error is a failure.
func TestAsksForVectorsAreCountedByTheirOutcome(t *testing.T) {
	ok := `{"data":[{"index":0,"embedding":[1,0,0]}]}`
	const (
		stored  = `capsa_embeddings_requests_total{outcome="stored"}`
		cached  = `capsa_embeddings_requests_total{outcome="cached"}`
		split   = `capsa_embeddings_requests_total{outcome="split"}`
		failed  = `capsa_embeddings_requests_total{outcome="failed"}`
		hits    = "capsa_query_vector_cache_hits_total"
		lookups = "capsa_query_vector_cache_lookups_total"
	)
	answered, _ := metered(t, &calls{}, "", 0, ok, &OpenAIConfig{})
	c := NewCached(answered, 8)
	one := func(text string) {
		t.Helper()
		_, err := c.Embed(context.Background(), []string{text}, Query)
		require.NoError(t, err)
	}
	assert.InDelta(t, 1, movedBy(t, lookups, func() { one("one query") }), 0, "a miss is a lookup")
	assert.InDelta(t, 1, movedBy(t, hits, func() { one("one query") }), 0, "the second look is a hit")
	assert.Zero(t, movedBy(t, stored, func() { one("one query") }), "the cache made no request")
	assert.InDelta(t, 1, movedBy(t, cached, func() { one("one query") }), 0, "answered by the cache alone")
	assert.InDelta(t, 1, movedBy(t, stored, func() { one("another query") }), 0, "a query the cache never saw is asked")

	refused, _ := metered(t, &calls{}, "", http.StatusBadRequest, `{"error":{"message":"no"}}`, &OpenAIConfig{})
	_, err := refused.Embed(context.Background(), []string{"a document"}, Document)
	require.Error(t, err)
	before := seriesOf(t)
	_, _ = refused.Embed(context.Background(), []string{"a document"}, Document)
	assert.InDelta(t, 1, seriesOf(t)[failed]-before[failed], 0, "a client error is asked once")

	cut := &sized{max: 2}
	slow, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://stub/v1", Model: "m", Dim: 3, Batch: 4, Client: &http.Client{Transport: cut}})
	require.NoError(t, err)
	before = seriesOf(t)
	_, err = slow.Embed(context.Background(), numbered(4), Document)
	require.NoError(t, err)
	after := seriesOf(t)
	assert.InDelta(t, 1, after[split]-before[split], 0, "the batch is split once")
	assert.InDelta(t, 1, after[stored]-before[stored], 0, "the ask is answered in the end")
}
