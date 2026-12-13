package service

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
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
type otherIdentity struct{ *embedtest.Fake }

func (otherIdentity) Name() string { return "other" }

// vectorService is a service on a server of the test's own, with the
// provider given — the second end of a round trip. The repository stands at
// the shipped width (store.VectorDim), so the fake makes vectors of it.
func vectorService(t *testing.T, provider embed.Provider) *Service {
	t.Helper()
	return New(teststore.Store(t), provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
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
	src, _ := newService(t, embedtest.NewFake(store.VectorDim))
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
// vectors and imported into another database under the same identity is
// indexed there without one call to the provider — pending 0 — and the
// vector search answers what it answered where the vectors were made.
func TestVectorsRoundTrip(t *testing.T) {
	ctx := t.Context()
	out, written, src := exportedWithVectors(t)
	query := &Query{Text: "the printer is on the second floor", Bundle: "kb", Mode: ModeVector, Limit: 1}
	before, err := src.Search(ctx, token(t, src, store.ScopeRead), query)
	require.NoError(t, err)
	require.Len(t, before.Hits, 1)

	counter := &embeddingCounter{Provider: embedtest.NewFake(store.VectorDim)}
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

	// The vector search on the second database answers what the first did:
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

// TestVectorsTaskRoundTrip is a task's vectors across an export: its file
// is written with the rank the store holds for it, a line the stored
// content has not, so the sidecar hashes the file as it is written and the
// import of it takes every vector.
func TestVectorsTaskRoundTrip(t *testing.T) {
	ctx := t.Context()
	src, _ := newService(t, embedtest.NewFake(store.VectorDim))
	files := map[string]string{
		"services/chat.md": chatFile,
		"services/joy.md":  joyFile,
		"guide/print.md":   vectorFiles["guide/print.md"],
		"tasks/ship.md":    "---\ntype: Task\ntitle: Ship\nstatus: open\n---\n# Ship\n\nWrite the runbook of the printer.\n",
	}
	dir := writeFiles(t, files)
	_, err := src.ImportBundle(ctx, "agent", dir, "kb", false, false)
	require.NoError(t, err)
	_, err = src.IndexPass(ctx, 128)
	require.NoError(t, err)
	out := filepath.Join(t.TempDir(), "out")
	_, err = src.ExportBundle(ctx, "kb", out, false)
	require.NoError(t, err)
	written, err := src.ExportVectors(ctx, "kb", out)
	require.NoError(t, err)

	// The task's file carries its rank; the sidecar's hash is of those
	// bytes, not of the content the store keeps.
	file, err := os.ReadFile(filepath.Join(out, "tasks", "ship.md"))
	require.NoError(t, err)
	require.Contains(t, string(file), "x-capsa-rank: ")
	vr, err := OpenVectors(filepath.Join(out, VectorsFile))
	require.NoError(t, err)
	defer func() { _ = vr.Close() }()
	var task *ConceptVectors
	for task == nil {
		line, _, err := vr.Next()
		require.NoError(t, err)
		require.NotNil(t, line, "the sidecar has a line for the task")
		if line.Path == "tasks/ship" {
			task = line
		}
	}
	require.Positive(t, len(task.Chunks))
	require.Equal(t, hash(string(file)), task.Hash)

	counter := &embeddingCounter{Provider: embedtest.NewFake(store.VectorDim)}
	dst := vectorService(t, counter)
	_, err = dst.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err := dst.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, VectorStats{Taken: written}, v.VectorStats)
	require.Equal(t, 0, counter.calls)
	step, err := dst.IndexPass(ctx, 128)
	require.NoError(t, err)
	require.Equal(t, 0, step.Embedded, "the task's chunks were taken, not embedded")
}

// TestVectorsImportTailStale is a sidecar whose last page has nothing to
// store — its one line is a file edited after the export. The page before
// it is taken whole and the stale one is left pending.
func TestVectorsImportTailStale(t *testing.T) {
	ctx := t.Context()
	src, _ := newService(t, embedtest.NewFake(store.VectorDim))
	dir := writeFiles(t, manyFiles(sidecarVectorsPage+1, "a"))
	_, err := src.ImportBundle(ctx, "agent", dir, "kb", false, false)
	require.NoError(t, err)
	_, err = src.IndexPass(ctx, 128)
	require.NoError(t, err)
	out := filepath.Join(t.TempDir(), "out")
	_, err = src.ExportBundle(ctx, "kb", out, false)
	require.NoError(t, err)
	written, err := src.ExportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, sidecarVectorsPage+1, written)
	paths := sidecarPaths(t, out)
	require.Len(t, paths, sidecarVectorsPage+1, "the last line is a page of its own")
	p := filepath.Join(out, paths[len(paths)-1]+".md")
	old, err := os.ReadFile(p)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, append(old, []byte("\nA line added after the export.\n")...), 0o600))

	dst := vectorService(t, embedtest.NewFake(store.VectorDim))
	_, err = dst.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err := dst.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, VectorStats{Taken: sidecarVectorsPage, Stale: 1}, v.VectorStats)
	bundles, err := dst.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, bundles[0].Pending, "the edited concept's chunk waits for the provider")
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

	other := vectorService(t, otherIdentity{embedtest.NewFake(store.VectorDim)})
	_, err = other.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err = other.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "another identity")
	bundles, err := other.ListBundles(ctx)
	require.NoError(t, err)
	require.EqualValues(t, written, bundles[0].Pending, "the chunks are pending as without a sidecar")

	wide := vectorService(t, embedtest.NewFake(16))
	_, err = wide.ImportBundle(ctx, "agent", out, "kb", false, false)
	require.NoError(t, err)
	v, err = wide.ImportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "another identity")

	// The identity is the file's: a control sequence in it reaches stderr
	// quoted, never raw.
	quoted := vectorService(t, embedtest.NewFake(store.VectorDim))
	dir := t.TempDir()
	writeSidecar(t, dir, "other\x1b[31m", store.VectorDim)
	v, err = quoted.ImportVectors(ctx, "kb", dir)
	require.NoError(t, err)
	require.Contains(t, v.Skipped, `another identity: "other\x1b[31m"`)
	require.NotContains(t, v.Skipped+v.Note, "\x1b")

	// No sidecar: the import of today, with a model and without one.
	novectors := vectorService(t, embedtest.NewFake(store.VectorDim))
	_, err = novectors.ImportBundle(ctx, "agent", writeFiles(t, vectorFiles), "kb", false, false)
	require.NoError(t, err)
	v, err = novectors.ImportVectors(ctx, "kb", t.TempDir())
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "no such file")
	require.Empty(t, v.Note, "a directory without a sidecar is the import of today: nothing is printed")

	v, err = plain.ImportVectors(ctx, "kb", t.TempDir())
	require.NoError(t, err)
	require.Contains(t, v.Skipped, "no such file")
	require.Empty(t, v.Note, "and without an embeddings model")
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

	dst := vectorService(t, embedtest.NewFake(store.VectorDim))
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
	dst := vectorService(t, embedtest.NewFake(store.VectorDim))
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
	src, _ := newService(t, embedtest.NewFake(store.VectorDim))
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
	dst := vectorService(t, embedtest.NewFake(store.VectorDim))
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

// manyFiles is n concepts of one chunk each, named by their number under
// a letter.
func manyFiles(n int, letter string) map[string]string {
	files := make(map[string]string, n)
	for i := range n {
		files[fmt.Sprintf("%s-%03d.md", letter, i)] = fmt.Sprintf("---\ntype: Note\ntitle: %s %03d\n---\n\n# %s %03d\n\nThe text of concept %03d.\n", letter, i, letter, i, i)
	}
	return files
}

// sidecarPaths is the path of every line of a sidecar.
func sidecarPaths(t *testing.T, dir string) (paths []string) {
	t.Helper()
	vr, err := OpenVectors(filepath.Join(dir, VectorsFile))
	require.NoError(t, err)
	defer func() { _ = vr.Close() }()
	for {
		line, _, err := vr.Next()
		if errors.Is(err, io.EOF) {
			return paths
		}
		require.NoError(t, err)
		if line != nil {
			paths = append(paths, line.Path)
		}
	}
}

// TestVectorsExportStaysInItsBundle: the walk of an export ends where
// another bundle's keys begin, so a sidecar carries its bundle's concepts
// alone.
func TestVectorsExportStaysInItsBundle(t *testing.T) {
	ctx := t.Context()
	_, written, src := exportedWithVectors(t)
	later := writeFiles(t, map[string]string{"zzz/late.md": "---\ntype: Note\ntitle: late\n---\n\n# late\n\nA concept of the bundle whose keys follow.\n"})
	_, err := src.ImportBundle(ctx, "agent", later, "kc", false, false)
	require.NoError(t, err)
	_, err = src.IndexPass(ctx, 128)
	require.NoError(t, err)

	out := filepath.Join(t.TempDir(), "out")
	n, err := src.ExportVectors(ctx, "kb", out)
	require.NoError(t, err)
	require.Equal(t, written, n, "the bundle's vectors alone")
	require.Equal(t, []string{"guide/print", "services/chat", "services/joy"}, sidecarPaths(t, out))
}

// TestVectorsExportWalksEveryPage: a bundle of more concepts than a page
// is walked to its last concept, and the look-ahead row's chunks are never
// the page's.
func TestVectorsExportWalksEveryPage(t *testing.T) {
	ctx := t.Context()
	src, _ := newService(t, embedtest.NewFake(store.VectorDim))
	_, err := src.ImportBundle(ctx, "agent", writeFiles(t, manyFiles(vectorsPage+1, "p")), "kb", false, false)
	require.NoError(t, err)
	_, err = src.IndexPass(ctx, 128)
	require.NoError(t, err)

	out := filepath.Join(t.TempDir(), "out")
	written, err := src.ExportVectors(ctx, "kb", out)
	require.NoError(t, err)
	paths := sidecarPaths(t, out)
	require.Len(t, paths, vectorsPage+1)
	require.Equal(t, vectorsPage+1, written)
	require.Equal(t, "p-000", paths[0])
	require.Equal(t, fmt.Sprintf("p-%03d", vectorsPage), paths[len(paths)-1])
}

// TestSplitVectorPage: a request carries at most sidecarVectorsPage
// vectors; a concept of more goes in more than one, each part under the
// concept's version and in ordinal order.
func TestSplitVectorPage(t *testing.T) {
	one := store.ConceptVectorsIn{ID: 7, Version: 2, Ords: ordsOf(450), Vectors: vectorsOf(450)}
	two := store.ConceptVectorsIn{ID: 9, Version: 1, Ords: ordsOf(250), Vectors: vectorsOf(250)}
	reqs := splitVectorPage([]store.ConceptVectorsIn{{}, one, two, {}})

	sizes := make([]int, 0, len(reqs))
	got := map[int64][]int{}
	for _, req := range reqs {
		n := 0
		for _, c := range req {
			require.Len(t, c.Vectors, len(c.Ords))
			got[c.ID] = append(got[c.ID], c.Ords...)
			n += len(c.Ords)
		}
		require.LessOrEqual(t, n, sidecarVectorsPage, "a request's bound")
		sizes = append(sizes, n)
	}
	require.Equal(t, []int{sidecarVectorsPage, sidecarVectorsPage, sidecarVectorsPage, 100}, sizes)
	require.Equal(t, ordsOf(450), got[7])
	require.Equal(t, ordsOf(250), got[9])
}

// ordsOf and vectorsOf are a concept's chunks: the ordinals from zero, a
// vector each.
func ordsOf(n int) []int {
	ords := make([]int, n)
	for i := range n {
		ords[i] = i
	}
	return ords
}

func vectorsOf(n int) [][]float32 {
	v := make([][]float32, n)
	for i := range n {
		v[i] = []float32{float32(i)}
	}
	return v
}

// TestVectorsVersionGuard is the store's own guard: a concept the store
// finds at another version than the record's sets no vector and is not
// counted; at its version every pending chunk is set once — a chunk that
// carries the identity's vector is not written over.
func TestVectorsVersionGuard(t *testing.T) {
	ctx := t.Context()
	src, _ := newService(t, embedtest.NewFake(store.VectorDim))
	dir := writeFiles(t, map[string]string{
		"guide/two.md": "---\ntype: Guide\ntitle: two\n---\n# One\n\nThe first text.\n\n# Two\n\nThe second text.\n",
	})
	_, err := src.ImportBundle(ctx, "agent", dir, "kb", false, false)
	require.NoError(t, err)
	identity := src.chunkIdentity()
	page, _, _, err := src.repo.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/guide/two"}})
	require.NoError(t, err)
	require.Len(t, page, 1)
	c := page[0]
	n := len(c.Chunks)
	require.Positive(t, n)
	vectors := vectorsOfWidth(n, store.VectorDim)
	one := store.ConceptVectorsIn{ID: c.ID, Ords: ordsOf(n), Vectors: vectors}

	one.Version = c.Version + 1
	set, err := src.repo.StoreChunkVectors(ctx, identity, []store.ConceptVectorsIn{one}, true)
	require.NoError(t, err)
	require.Equal(t, 0, set, "another version: nothing is set, and nothing is counted")

	one.Version = c.Version
	set, err = src.repo.StoreChunkVectors(ctx, identity, []store.ConceptVectorsIn{one}, true)
	require.NoError(t, err)
	require.Equal(t, n, set, "the chunks at their version are set")
	set, err = src.repo.StoreChunkVectors(ctx, identity, []store.ConceptVectorsIn{one}, true)
	require.NoError(t, err)
	require.Equal(t, 0, set, "the identity's own vector is kept")

	stored, _, _, err := src.repo.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/guide/two"}, Identity: identity})
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.Len(t, stored[0].Chunks, n, "every chunk is the identity's now")
	for i := range stored[0].Chunks {
		require.Equal(t, i, stored[0].Chunks[i].Ord)
		require.Equal(t, vectors[i], stored[0].Chunks[i].Vector)
	}
}

// vectorsOfWidth is n vectors of the width given, the store's: each with
// one non-zero place, so the store takes them and tells them apart.
func vectorsOfWidth(n, dim int) [][]float32 {
	v := make([][]float32, n)
	for i := range n {
		v[i] = make([]float32, dim)
		v[i][i%dim] = float32(i + 1)
	}
	return v
}
