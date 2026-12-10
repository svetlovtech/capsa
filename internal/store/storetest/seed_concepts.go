package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// concept is a concept as the suite writes it: its file under a bundle.
type concept struct {
	path, typ, status string
	title             string
	content           string
	staleMalformed    bool
	chunks            []store.ChunkInput
}

// seedConcept stores a concept through the one write, as a first write: its
// file is stored as given and its chunks are the ones it names — pending, as
// a write without vectors leaves them. A missing status is stable.
func seedConcept(t *testing.T, r store.Store, b *store.Bundle, c *concept) store.UpsertConceptResult {
	t.Helper()
	status := c.status
	if status == "" {
		status = okf.StatusStable
	}
	in := &store.Concept{BundleID: b.ID, Path: c.path, Type: c.typ, Title: c.title, Status: status,
		StaleMalformed: c.staleMalformed, Content: c.content}
	res, err := r.UpsertConceptIn(t.Context(), in, b, actorAnn, store.WriteOptions{Chunks: c.chunks})
	require.NoError(t, err)
	return res
}
