package main

// A change of the width under one model, through the product: the two commands and the search.

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// widthProvider is a provider that honours `dimensions`: every vector is the fake's, at the width asked for.
func widthProvider(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) //nolint:errchkjson // a test double answers whatever it is asked
		vectors, err := embedtest.NewFake(req.Dimensions).Embed(r.Context(), req.Input, embed.Document)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		data := make([]map[string]any, 0, len(vectors))
		for i, v := range vectors {
			data = append(data, map[string]any{keyEmbedding: v, keyIndex: i})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{keyData: data}) //nolint:errchkjson // a map of numbers
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", srv.URL+"/v1")
	t.Setenv(envEmbeddingsModel, "bge-m3")
	t.Setenv("CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "")
}

// otherWidth counts the chunks whose vector stands at a width other than dim: the test's own statement on the
// database, since no door of the store answers a width.
func otherWidth(t *testing.T, db *sql.DB, dim int) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM chunks WHERE embedding IS NOT NULL AND vector_dims(embedding) <> $1`, dim).Scan(&n))
	return n
}

// pendingStats is what `capsa stats` counts for the model: the stale vectors of the installation and the pending
// chunks of the bundle.
func pendingStats(t *testing.T) (stale, pending float64) {
	t.Helper()
	code, out := runArgs(t, "stats")
	require.Equal(t, exitOK, code, out.stderr)
	doc := mustJSON(t, out)
	bundles, ok := doc["bundles"].([]any)
	require.True(t, ok, "bundles: %v", doc["bundles"])
	require.Len(t, bundles, 1)
	row, ok := bundles[0].(map[string]any)
	require.True(t, ok)
	stale, ok = doc["stale_embeddings"].(float64)
	require.True(t, ok, "stale_embeddings: %v", doc["stale_embeddings"])
	pending, ok = row["pending_chunks"].(float64)
	require.True(t, ok, "pending_chunks: %v", row["pending_chunks"])
	return stale, pending
}

// searchWidth searches the bundle in the mode given, through the service as the CLI opens it under the settings of
// the moment: the paths found, in their order, and why a leg fell back.
func searchWidth(t *testing.T, mode string) (paths []string, fallback string) {
	t.Helper()
	c := &cli{}
	require.NoError(t, c.load())
	t.Cleanup(c.close)
	svc, err := c.service()
	require.NoError(t, err)
	reader := &store.Token{Name: "reader", AllBundles: true, Scopes: []string{scopeRead}}
	found, err := svc.Search(t.Context(), reader, &service.Query{Text: "beacon", Bundle: slugSmoke, Mode: mode})
	require.NoError(t, err)
	for i := range found.Hits {
		paths = append(paths, found.Hits[i].Path)
	}
	return paths, found.Fallback
}

// A change of the width under one model is a model switch: `capsa stats` counts every chunk pending and its vector
// stale, `capsa index` makes every vector again at the new width and its document says how many it made again from
// another width, nothing stays pending, and a search in `vector` and in `hybrid` finds what it found at the old
// width.
func TestAChangeOfTheWidthUnderOneModelIsAModelSwitch(t *testing.T) {
	clearSettings(t)
	// The home alone: the vectors are counted in the home's tables, where the base lives with the setting off.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	_, db, dsn := teststore.StoreOnDB(t)
	t.Setenv(envDatabaseURL, dsn)
	widthProvider(t)

	// At 1024 the bundle is imported with its vectors made.
	t.Setenv("CAPSA_EMBEDDINGS_DIM", "1024")
	smoke := smokeBundle(t) // before the first runArgs: each call changes the working directory
	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	imported := oneJSONDocument(t, out)
	chunks, ok := imported["embedded"].(float64)
	require.True(t, ok, "embedded: %v", imported["embedded"])
	require.NotZero(t, chunks)
	require.NotContains(t, imported, "at_another_width", "at the first width nothing is made again from another")
	require.EqualValues(t, 0, imported["pending_chunks"])
	stale, pending := pendingStats(t)
	assert.Zero(t, stale)
	assert.Zero(t, pending)
	assert.Zero(t, otherWidth(t, db, 1024), "every vector stands at the width it was made at")
	vectorBefore, _ := searchWidth(t, "vector")
	require.NotEmpty(t, vectorBefore)
	hybridBefore, _ := searchWidth(t, "hybrid")
	require.NotEmpty(t, hybridBefore)

	// The width changes under one model: every chunk is pending and its vector stale.
	t.Setenv("CAPSA_EMBEDDINGS_DIM", "768")
	stale, pending = pendingStats(t)
	assert.EqualValues(t, chunks, otherWidth(t, db, 768), "before the pass every vector is of the old width")
	t.Logf("at 768 before the pass: %d chunks, stale_embeddings=%v, pending_chunks=%v", int64(chunks), stale, pending)
	vectorWaiting, vectorWhy := searchWidth(t, "vector")
	hybridWaiting, hybridWhy := searchWidth(t, "hybrid")
	t.Logf("at 768 before the pass: vector found %d (%q), hybrid found %d (%q)", len(vectorWaiting), vectorWhy, len(hybridWaiting), hybridWhy)
	assert.Equal(t, chunks, stale, "every vector is stale for the model at the new width")
	assert.Equal(t, chunks, pending, "every chunk is pending at the new width")
	require.Contains(t, hybridWaiting, "concepts/harbor-lighthouse", "the words still find the concept")

	// The pass makes every vector again at the new width, and nothing stays pending.
	code, out = runArgs(t, keyIndex)
	require.Equal(t, exitOK, code, out.stderr)
	document := oneJSONDocument(t, out)
	made := document["embedded"]
	t.Logf("capsa index at 768: embedded %v, at_another_width %v", made, document["at_another_width"])
	assert.EqualValues(t, chunks, made, "every chunk is made again at the new width")
	assert.EqualValues(t, chunks, document["at_another_width"], "the document says how many it made again from a vector at another width")
	stale, pending = pendingStats(t)
	assert.Zero(t, stale)
	assert.Zero(t, pending)
	assert.Zero(t, otherWidth(t, db, 768), "after the pass no vector of the old width stands")
	vectorAfter, _ := searchWidth(t, "vector")
	assert.Equal(t, vectorBefore, vectorAfter, "the vector search finds what it found at the old width")
	hybridAfter, _ := searchWidth(t, "hybrid")
	assert.Equal(t, hybridBefore, hybridAfter, "and so does the hybrid")
}
