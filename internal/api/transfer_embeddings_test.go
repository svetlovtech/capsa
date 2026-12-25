package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/service"
)

// An import over HTTP carries the `embeddings` object beside the counts, as the command's document does. The
// chunks are the server's worker's to embed, so nothing was sent; where no endpoint is set the object says
// that nothing left this host, and how many wait is the import's own count.
func TestV1ImportCarriesTheEmbeddingsObject(t *testing.T) {
	f := newV1Fix(t)
	newBundle(t, &f, "where")
	_, files := ownFiles(t)
	r := importOverHTTP(t, &f, "where", "", filesOf(files)...)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	var got map[string]any
	require.NoError(t, json.Unmarshal(r.body, &got))
	assert.Equal(t, map[string]any{"endpoint": nil, "note": service.EmbeddingsNone}, got["embeddings"])
	assert.Contains(t, got, "pending_chunks", "the import's count, once")
	assert.NotContains(t, got["embeddings"], "sent")
}
