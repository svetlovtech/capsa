package service

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// embeddingCounter counts the calls a service makes to its provider: what
// the import of a sidecar must not do is embed.
type embeddingCounter struct {
	embed.Provider
	calls int
}

func (c *embeddingCounter) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	c.calls++
	return c.Provider.Embed(ctx, texts, kind)
}

// otherIdentity is the fake under another name: the same vectors, recorded
// as another model made them.
type otherIdentity struct{ *embed.Fake }

func (otherIdentity) Name() string { return "other" }

// vectorService is a service on a server of the test's own, with the
// provider given — the second end of a round trip. The repository stands at
// the shipped width (store.VectorDim), so the fake makes vectors of it.
func vectorService(t *testing.T, provider embed.Provider) *Service {
	t.Helper()
	return New(store.New(testdb.Another(t)), provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
}

// vectorFiles is a bundle of three concepts.
var vectorFiles = map[string]string{
	"services/chat.md": chatFile,
	"services/joy.md":  joyFile,
	"guide/print.md":   "---\ntype: Guide\ntitle: print\n---\n# print\n\nThe printer is on the second floor.\n",
}

// exportedWithVectors is a bundle imported, indexed and exported with its
// sidecar: the directory, how many vectors the sidecar carries, and the
// source's service and repo.
func exportedWithVectors(t *testing.T) (dir string, written int, svc *Service) {
	t.Helper()
	ctx := t.Context()
	src, _ := newService(t, embed.NewFake(store.VectorDim))
	dir = writeFiles(t, vectorFiles)
	_, err := src.ImportBundle(ctx, "agent", dir, "kb", false, false)
	require.NoError(t, err)
	_, err = src.IndexPass(ctx, 128)
	require.NoError(t, err)
	out := filepath.Join(t.TempDir(), "out")
	_, err = src.ExportBundle(ctx, "kb", out, false)
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(out, ".capsa"))
	require.ErrorIs(t, err, os.ErrNotExist, "an export without the vectors writes no .capsa/")
	written, err = src.ExportVectors(ctx, "kb", out)
	require.NoError(t, err)
	bundles, err := src.ListBundles(ctx)
	require.NoError(t, err)
	require.Len(t, bundles, 1)
	require.Equal(t, int(bundles[0].Chunks), written, "every chunk's vector is in the sidecar")
	require.EqualValues(t, 0, bundles[0].Pending)
	return out, written, src
}

// TestVectorsRoundTrip is the sidecar's point: a bundle exported with its
// vectors and imported into another graph under the same identity is
// indexed there without one call to the provider — pending 0 — and the
// vector search answers what it answered where the vectors were made.
func TestVectorsRoundTrip(t *testing.T) {
	ctx := t.Context()
	out, written, src := exportedWithVectors(t)
	query := &Query{Text: "the printer is on the second floor", Bundle: "kb", Mode: ModeVector, Limit: 1}
	before, err := src.Search(ctx, token(t, src, store.ScopeRead), query)
	require.NoError(t, err)
	require.Len(t, before.Hits, 1)

	counter := &embeddingCounter{Provider: embed.NewFake(store.VectorDim)}
	dst := vectorService(t, counter)
	_, err = dst.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	bundles, err := dst.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, written, bundles[0].Pending, "without the sidecar every chunk waits, as before")

	v, err := dst.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, VectorStats{Taken: written}, v.VectorStats)
	bundles, err = dst.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 0, bundles[0].Pending)
	require.Equal(t, 0, counter.calls, "no call to the provider: the vectors were taken, not made")

	// The indexing step that follows has nothing left: nothing is embedded.
	step, err := dst.IndexPass(ctx, 128)
	require.NoError(t, err)
	require.Equal(t, 0, step.Embedded)
	require.Equal(t, 0, counter.calls)

	// The vector search on the second graph answers what the first did:
	// the same file first, at the same score — the vector is the one that
	// was made where the bundle was indexed, not one made again.
	calls := counter.calls
	after, err := dst.Search(ctx, token(t, dst, store.ScopeRead), query)
	require.NoError(t, err)
	require.Len(t, after.Hits, 1)
	require.Equal(t, before.Hits[0].Path, after.Hits[0].Path)
	require.Equal(t, before.Hits[0].Heading, after.Hits[0].Heading)
	require.InDelta(t, before.Hits[0].Score, after.Hits[0].Score, 0.0001)
	require.Equal(t, calls+1, counter.calls, "the search embedded the query alone")

	// Taken again: every chunk already carries the identity's vector.
	v, err = dst.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, VectorStats{Kept: written}, v.VectorStats)
}

// TestVectorsImportSkipped is when nothing is taken, and why: no embeddings
// model, another identity, another width, no sidecar, another format.
func TestVectorsImportSkipped(t *testing.T) {
	ctx := t.Context()
	out, written, _ := exportedWithVectors(t)

	plain := vectorService(t, nil)
	_, err := plain.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err := plain.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "no embeddings model")

	other := vectorService(t, otherIdentity{embed.NewFake(store.VectorDim)})
	_, err = other.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err = other.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "another identity")
	bundles, err := other.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, written, bundles[0].Pending, "the chunks are pending as without a sidecar")

	wide := vectorService(t, embed.NewFake(16))
	_, err = wide.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err = wide.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "another identity")

	// No sidecar: the import of today.
	novectors := vectorService(t, embed.NewFake(store.VectorDim))
	_, err = novectors.ImportBundle(ctx, "agent", writeFiles(t, vectorFiles), "kb", false, false)
	require.NoError(t, err)
	v, err = novectors.ImportVectors(ctx, "kb", t.TempDir())
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "no such file")
	require.Empty(t, v.Note, "a directory without a sidecar is the import of today: nothing is printed")
}

// TestVectorsImportStale is a file edited after the export: its vectors are
// stale and its chunks pending; the rest is taken. And a record the concept
// no longer has is refused — counted, never an error.
func TestVectorsImportStale(t *testing.T) {
	ctx := t.Context()
	out, written, _ := exportedWithVectors(t)
	p := filepath.Join(out, "guide", "print.md")
	old, err := os.ReadFile(p)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, append(old, []byte("\nA line added after the export.\n")...), 0o600))

	dst := vectorService(t, embed.NewFake(store.VectorDim))
	_, err = dst.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err := dst.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, "", v.Skipped)
	require.Equal(t, 1, v.Stale, "the edited concept's vector")
	require.Equal(t, written-1, v.Taken, "the rest is taken")
	bundles, err := dst.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, bundles[0].Pending, "the edited concept's chunk waits for the provider")
}

// writeSidecar writes a sidecar by hand under dir: the header of an
// identity, then the lines given.
func writeSidecar(t *testing.T, dir, identity string, dim int, lines ...ConceptVectors) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".capsa"), 0o750))
	f, err := os.Create(filepath.Join(dir, VectorsFile))
	require.NoError(t, err)
	z := gzip.NewWriter(f)
	h, err := json.Marshal(VectorHeader{Format: vectorsFormat, Version: vectorsVersion, Identity: identity, Dim: dim, Concepts: len(lines)})
	require.NoError(t, err)
	_, err = z.Write(append(h, '\n'))
	require.NoError(t, err)
	for _, l := range lines {
		b, err := json.Marshal(l)
		require.NoError(t, err)
		_, err = z.Write(append(b, '\n'))
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())
	require.NoError(t, f.Close())
}

// TestVectorsImportRefused is a record the stored concept does not have —
// an ordinal beyond its chunks: refused, counted in the document, and
// never an error; nothing is stored and nothing is pending the less.
func TestVectorsImportRefused(t *testing.T) {
	ctx := t.Context()
	out, written, _ := exportedWithVectors(t)
	dst := vectorService(t, embed.NewFake(store.VectorDim))
	_, err := dst.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	stored, _, _, err := dst.repo.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/guide/print"}})
	require.NoError(t, err)
	require.Len(t, stored, 1)
	v := make([]float32, store.VectorDim)
	v[0] = 1
	dir := t.TempDir()
	writeSidecar(t, dir, dst.chunkIdentity(), store.VectorDim, ConceptVectors{Path: "guide/print", Hash: stored[0].Hash,
		Chunks: []VectorRecord{{Ord: 99, Input: "x", V: encodeVector(v)}}})
	o, err := dst.ImportVectors(ctx, "kb", dir)
	require.NoError(t, err)
	require.Equal(t, "", o.Skipped)
	require.Equal(t, VectorStats{Refused: 1}, o.VectorStats)
	bundles, err := dst.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, written, bundles[0].Pending, "nothing was taken")
}

// TestVectorsSidecarIsInvisible: the sidecar is a dot-path. An export
// without the vectors writes the files an export with them writes, and
// leaves a sidecar of an earlier export where it is; the scan, the lint,
// the import's secret gate and the prune never read it — whatever it holds.
func TestVectorsSidecarIsInvisible(t *testing.T) {
	ctx := t.Context()
	src, _ := newService(t, embed.NewFake(store.VectorDim))
	_, err := src.ImportBundle(ctx, "agent", writeFiles(t, vectorFiles), "kb", false, false)
	require.NoError(t, err)
	_, err = src.IndexPass(ctx, 128)
	require.NoError(t, err)
	plain := filepath.Join(t.TempDir(), "plain")
	_, err = src.ExportBundle(ctx, "kb", plain, false)
	require.NoError(t, err)
	with := filepath.Join(t.TempDir(), "with")
	_, err = src.ExportBundle(ctx, "kb", with, false)
	require.NoError(t, err)
	n, err := src.ExportVectors(ctx, "kb", with)
	require.NoError(t, err)
	require.Positive(t, n)
	files := treeOf(t, plain)
	seen := treeOf(t, with)
	_, has := seen[".capsa"]
	require.True(t, has, "the sidecar is written under a directory of its own")
	require.Equal(t, files, withoutKeys(seen, ".capsa", VectorsFile), "the sidecar changes no file beside it")

	// A sidecar whose bytes would be named as a secret if anything read
	// them — assembled here, so that no file of the tree holds it.
	raw := []byte("-----BEGIN " + "PRIVATE KEY-----\n")
	require.NotEmpty(t, okf.SecretsIn(VectorsFile, raw), "the test's bytes would be refused in a file of the bundle")
	sidecar := filepath.Join(with, VectorsFile)
	require.NoError(t, os.WriteFile(sidecar, raw, 0o600))

	b, err := okf.ScanBundle(with)
	require.NoError(t, err)
	require.Len(t, b.Concepts, len(vectorFiles))
	require.Empty(t, b.Assets)
	require.Empty(t, b.Skipped)
	report, err := okf.LintBundle(b, okf.LintOptions{})
	require.NoError(t, err)
	require.Empty(t, okf.SecretsOf(report))

	// The import's gate reads the files alone; the prune finds no concept
	// in the sidecar and removes no file.
	dst := vectorService(t, embed.NewFake(store.VectorDim))
	st, err := dst.ImportBundle(ctx, "agent", with, "kb", false, false)
	require.NoError(t, err, "the sidecar is not stored, and does not refuse the directory")
	require.Equal(t, len(vectorFiles), st.Concepts)
	require.NoError(t, os.Remove(filepath.Join(with, "guide", "print.md")))
	st, err = dst.ImportBundle(ctx, "agent", with, "kb", true, false)
	require.NoError(t, err)
	require.Equal(t, 1, st.Removed)
	_, err = os.Stat(sidecar)
	require.NoError(t, err, "the prune removes concepts, never a file")

	// Exported again without the vectors, into the directory that holds
	// one: no file capsa did not write in this run is touched.
	_, err = src.ExportBundle(ctx, "kb", with, true)
	require.NoError(t, err)
	data, err := os.ReadFile(sidecar)
	require.NoError(t, err)
	require.Equal(t, raw, data, "a sidecar of an earlier export stays")
}

func withoutKeys(m map[string][]byte, keys ...string) map[string][]byte {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		if !slices.Contains(keys, k) {
			out[k] = v
		}
	}
	return out
}
