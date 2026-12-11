package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// concept is a concept as the suite writes it: its file under a bundle, its
// tags, and its OKF links by the target's path. A link to a path not stored yet is no
// edge: it waits for the relink pass, as a file's link does.
type concept struct {
	path, typ, status  string
	title, description string
	content            string
	tags               []string
	staleMalformed     bool
	chunks             []store.ChunkInput
	links              []store.LinkInput
	// frontmatter is the concept's frontmatter as a write stores it — every key
	// as parsed, serialized to the one JSON text a row keeps. Nil: none.
	frontmatter map[string]any
}

// seedConcept stores a concept through the one write, as a first write: its
// file is stored as given and its chunks are the ones it names — pending, as
// a write without vectors leaves them. A missing status is stable. The
// content's hash is set as the service sets it, of the content: so a concept
// written again with other content is a new version — its links are the ones
// it names, the old ones dropped — and the same content changes nothing.
func seedConcept(t *testing.T, r store.Store, b *store.Bundle, c *concept) store.UpsertConceptResult {
	t.Helper()
	status := c.status
	if status == "" {
		status = okf.StatusStable
	}
	sum := sha256.Sum256([]byte(c.content))
	in := &store.Concept{BundleID: b.ID, Path: c.path, Type: c.typ, Title: c.title, Description: c.description,
		Tags: c.tags, Status: status, StaleMalformed: c.staleMalformed, Content: c.content,
		ContentHash: hex.EncodeToString(sum[:])}
	if c.frontmatter != nil {
		fm, err := json.Marshal(c.frontmatter) //nolint:errchkjson // the suite's values are strings and lists of them
		require.NoError(t, err)
		in.Frontmatter = fm
	}
	res, err := r.UpsertConceptIn(t.Context(), in, b, actorAnn, store.WriteOptions{Chunks: c.chunks, Links: c.links})
	require.NoError(t, err)
	return res
}
