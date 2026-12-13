package service

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// A concept's file names a source when it is a Document's with a well-formed hash; any other concept, a
// Document of a wrapped file, and a key that is not a hash name none. A name under files/ is a source's by
// the same rule.
func TestASourceIsNamedByItsHash(t *testing.T) {
	const sum = "0f343b0931126a20f133d67c2b018a3b0f343b0931126a20f133d67c2b018a3b"
	hashed := "---\ntype: Document\n" + okf.SourceSHAKey + ": " + sum + "\n" + okf.SourceReaderKey + ": txt\n---\nthe text\n"
	for name, tc := range map[string]struct {
		content string
		want    string
	}{
		"a Document with its source": {content: hashed, want: sum},
		"a wrapped file":             {content: "---\ntype: Document\n---\na plain file\n"},
		"another type with the key":  {content: "---\ntype: Note\n" + okf.SourceSHAKey + ": " + sum + "\n---\n"},
		"a key that is not a hash": {
			content: "---\ntype: Document\n" + okf.SourceSHAKey + ": ../../etc/passwd\n---\n",
		},
		"an upper-case hash":         {content: "---\ntype: Document\n" + okf.SourceSHAKey + ": " + strings.ToUpper(sum) + "\n---\n"},
		"a file that does not parse": {content: "---\ntype: [Document\n---\n"},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := sourceHashOf(&store.ConceptContent{Path: "docs/spec", Content: tc.content})
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.want != "", ok)
		})
	}
	for name, want := range map[string]bool{
		SourceName(sum):      true,
		"files/" + sum + "/": false,
		"files/notes.md":     false,
		"docs/" + sum:        false,
		"index.md":           false,
	} {
		_, ok := SourceOf(name)
		assert.Equal(t, want, ok, name)
	}
}

// writeSource writes the bytes under files/<sha256>, private as a concept's file. A delta leaves a file that
// is there with the hash's bytes alone — nothing is read of the stream —, writes over one that is another,
// and a whole export writes again. Bytes that are not the ones the name says leave nothing: a half-written
// source is removed.
func TestWriteSourceKeepsWhatHolds(t *testing.T) {
	content := []byte("%PDF-1.7 a file as it was written\n")
	sum := sumOf(content)
	wrong := []byte("another file, as long as the first\n")
	for name, changedOnly := range map[string]bool{"a whole export": false, "a delta": true} {
		t.Run(name, func(t *testing.T) {
			root := openRoot(t, t.TempDir())
			wrote, err := writeSource(root, sum, int64(len(content)), bytes.NewReader(content), changedOnly)
			require.NoError(t, err)
			assert.True(t, wrote)
			raw, err := root.ReadFile(SourceName(sum))
			require.NoError(t, err)
			assert.Equal(t, content, raw, "the bytes as they were")
			info, err := root.Stat(SourceName(sum))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "private to the owner, as a concept's file")

			if changedOnly {
				wrote, err = writeSource(root, sum, int64(len(content)), failingReader{}, true)
				require.NoError(t, err)
				assert.False(t, wrote, "the one there holds: nothing is read, nothing is written")
			}
			require.NoError(t, root.WriteFile(SourceName(sum), wrong, 0o600))
			wrote, err = writeSource(root, sum, int64(len(content)), bytes.NewReader(content), changedOnly)
			require.NoError(t, err)
			assert.True(t, wrote, "written over: the one there was another")
			raw, err = root.ReadFile(SourceName(sum))
			require.NoError(t, err)
			assert.Equal(t, content, raw)

			_, err = writeSource(root, sum, int64(len(wrong)), bytes.NewReader(wrong), changedOnly)
			require.ErrorIs(t, err, store.ErrBlobHash)
			_, statErr := root.Stat(SourceName(sum))
			assert.ErrorIs(t, statErr, os.ErrNotExist, "nothing stays of bytes that are not the hash's")
		})
	}
}

// A concept under files/<sha256>/ and a Document's source cannot share one path. A directory where the
// source goes is named, in a whole export as in a delta — nothing of it is removed, and the bundle's export
// ends there: neither the concept nor the source is omitted silently.
func TestWriteSourceNamesADirectoryWhereTheSourceGoes(t *testing.T) {
	content := []byte("a file as it was written\n")
	sum := sumOf(content)
	note := SourceName(sum) + "/note.md"
	for name, changedOnly := range map[string]bool{"a whole export": false, "a delta": true} {
		t.Run(name, func(t *testing.T) {
			root := openRoot(t, writeFiles(t, map[string]string{note: "a concept under the path\n"}))
			wrote, err := writeSource(root, sum, int64(len(content)), bytes.NewReader(content), changedOnly)
			require.Error(t, err)
			assert.False(t, wrote)
			assert.ErrorContains(t, err, SourceName(sum)+": a directory stands where a Document's source goes")
			raw, err := root.ReadFile(note)
			require.NoError(t, err, "the concept's directory is as it was")
			assert.Equal(t, "a concept under the path\n", string(raw))
		})
	}
}

// The archive of a bundle where a concept stands under files/<sha256>/ and a Document's source of that hash is
// held is refused before its first byte — whole, and in step with the feed where the window carries both —
// naming the path as an export into a directory does; the sink's Begin is never called, since an answer that
// has begun has no status to give. A window that carries the concept alone carries no collision, and is answered.
func TestTheArchiveOfACollisionIsRefusedBeforeItsFirstByte(t *testing.T) {
	f := newServiceFixture(t)
	file, _ := withDocument(t, f, "docs/run.txt")
	ctx := t.Context()
	tok := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	source := SourceName(file.SHA256)
	other := SourceName(sumOf([]byte("a source the store does not hold")))
	_, _, err := f.svc.PutConcept(ctx, tok, f.slug, other+"/note", "---\ntype: Note\n---\na concept under the path\n")
	require.NoError(t, err, "a concept under files/<another 64-hex name>/ is a valid path")
	afterOther, err := f.svc.FeedHead(ctx, f.slug)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(ctx, tok, f.slug, source+"/note", "---\ntype: Note\n---\na concept under the path\n")
	require.NoError(t, err, "the path is a valid one")

	for name, since := range map[string]*int64{"a whole export": nil, "the window that carries the Document and the concept": new(int64)} {
		t.Run(name, func(t *testing.T) {
			s := &begunSink{}
			err := f.svc.ExportBundleTo(ctx, f.slug, since, s)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrSourcePath)
			assert.ErrorContains(t, err, source+": a directory stands where a Document's source goes")
			assert.False(t, s.begun, "the answer never began")
		})
	}

	// The Document is before this window: its source is not in the archive, and the concept's file is carried alone.
	s := newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, &afterOther, s))
	assert.Equal(t, []string{source + "/note.md", "index.md"}, s.names)
}

// A concept under files/<64 hex>/ where the store holds no source of that hash is no collision: the archive
// carries it — whole, and in the window that names it — as any concept's file.
func TestAConceptUnderAnotherHexDirectoryIsExported(t *testing.T) {
	f := newServiceFixture(t)
	file, content := withDocument(t, f, "docs/run.txt")
	ctx := t.Context()
	cursor, err := f.svc.FeedHead(ctx, f.slug)
	require.NoError(t, err)
	other := SourceName(sumOf([]byte("a source the store does not hold")))
	_, _, err = f.svc.PutConcept(ctx, token(t, f.svc, store.ScopeRead, store.ScopeWrite), f.slug, other+"/note", "---\ntype: Note\n---\na concept under the path\n")
	require.NoError(t, err)

	s := newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, nil, s))
	assert.Equal(t, []string{"docs/run.md", SourceName(file.SHA256), other + "/note.md", "index.md"}, s.names)
	assert.Equal(t, content, s.files[SourceName(file.SHA256)])

	s = newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, &cursor, s))
	assert.Equal(t, []string{other + "/note.md", "index.md"}, s.names)
}

// exportCounter counts the two listings of a bundle's concepts an export asks of the store. Every other
// method is the store's own.
type exportCounter struct {
	store.Store
	listed int // ListConcepts: the paths and titles, for index.md
	read   int // ListConceptContents: the files
}

func (c *exportCounter) ListConcepts(ctx context.Context, slug, prefix string, includeNotCurrent bool) ([]store.ConceptSummary, error) {
	c.listed++
	return c.Store.ListConcepts(ctx, slug, prefix, includeNotCurrent)
}

func (c *exportCounter) ListConceptContents(ctx context.Context, slug string) ([]store.ConceptContent, error) {
	c.read++
	return c.Store.ListConceptContents(ctx, slug)
}

// Unwrap answers the store counted (store.Unwrapper).
func (c *exportCounter) Unwrap() store.Store { return c.Store }

// The check of a collision asks of the store nothing that the export did not ask. A window that carries the
// whole bundle — an import is among its rows — reads the concepts once, as its walk does, and lists them
// once, for index.md: the paths the check reads are the rows the walk writes. Where a concept stands under
// files/<64 hex>/ the walk into nothing is made, and it reads none again and lists nothing for an index it
// does not write. A window that is not whole was never asked.
func TestACollisionCheckAsksNothingMore(t *testing.T) {
	st, _, _ := teststore.StoreOnDB(t)
	counting := &exportCounter{Store: st}
	f := serviceFixture{svc: New(counting, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{}), repo: st, slug: "kb"}
	ctx := t.Context()
	tok := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(ctx, tok, f.slug, "notes/plain", "---\ntype: Note\n---\na note under no files directory\n")
	require.NoError(t, err)
	// An import that changes something: its row names the whole bundle, and the window after it carries all.
	dir := writeFiles(t, map[string]string{"notes/added.md": "---\ntype: Note\n---\nadded by the import\n"})
	_, err = f.svc.ImportBundle(ctx, "import", dir, f.slug, false, false)
	require.NoError(t, err)

	s := newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, new(int64), s))
	assert.True(t, s.begin.Whole, "the window carries the whole bundle")
	assert.Equal(t, 1, counting.read, "the concepts are read once")
	assert.Equal(t, 1, counting.listed, "and listed once, for index.md")

	// A concept under another 64-hex name is no collision: the walk into nothing is made, and asks of the
	// store what it names — a file, a source — and nothing more.
	other := SourceName(sumOf([]byte("a source the store does not hold")))
	_, _, err = f.svc.PutConcept(ctx, tok, f.slug, other+"/note", "---\ntype: Note\n---\na concept under the path\n")
	require.NoError(t, err)
	counting.listed, counting.read = 0, 0
	s = newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, new(int64), s))
	assert.Contains(t, s.names, other+"/note.md")
	assert.Equal(t, 1, counting.read, "the rows the check read are the ones the walks write")
	assert.Equal(t, 1, counting.listed, "the walk into nothing lists nothing for an index")

	// A window that carries one concept under no files directory is not walked into nothing.
	later, err := f.svc.FeedHead(ctx, f.slug)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(ctx, tok, f.slug, "notes/later", "---\ntype: Note\n---\na note after the import\n")
	require.NoError(t, err)
	counting.listed, counting.read = 0, 0
	s = newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, &later, s))
	assert.False(t, s.begin.Whole)
	assert.Equal(t, []string{"notes/later.md", "index.md"}, s.names)
	assert.Zero(t, counting.read)
	assert.Equal(t, 1, counting.listed, "index.md alone")
}

// failingReader fails on the first read: a source that holds is not read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

// sink is an ExportSink that keeps what it was given: the names and bytes of Put, the names, sizes and
// bytes of PutFile.
type sink struct {
	names []string
	files map[string][]byte
	begin ExportHead
}

func newSink() *sink { return &sink{files: map[string][]byte{}} }

func (s *sink) Begin(h ExportHead) error { s.begin = h; return nil }

func (s *sink) Put(name string, data []byte) error {
	s.names = append(s.names, name)
	s.files[name] = bytes.Clone(data)
	return nil
}

func (s *sink) PutFile(name string, size int64, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return store.ErrBlobHash
	}
	return s.Put(name, data)
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// withDocument makes a bundle holding one Document — a text file stored through the door — and answers
// its content and the file the door answered.
func withDocument(t *testing.T, f serviceFixture, name string) (file *File, content []byte) {
	t.Helper()
	_, err := f.svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	content = []byte("# Deploy flow\n\nEverything deploys from the repo root.\n\n## Steps\n\n- step one\n- step two\n")
	file, err = putFile(f, name, "text/plain; charset=utf-8", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)
	return file, content
}

// The export of a bundle with a Document carries the source under files/<sha256>, once a hash, with the bytes
// as they were written; the stream an archive is made from carries it after the Document's file.
func TestAnExportCarriesADocumentsSource(t *testing.T) {
	f := newServiceFixture(t)
	file, content := withDocument(t, f, "docs/deploy.txt")
	ctx := t.Context()

	dir := t.TempDir()
	n, err := f.svc.ExportBundle(ctx, f.slug, dir, false)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(SourceName(file.SHA256))))
	require.NoError(t, err)
	assert.Equal(t, content, raw, "the source as it was written")
	tree := treeOf(t, dir)
	assert.ElementsMatch(t, []string{"docs", "docs/deploy.md", "files", SourceName(file.SHA256), "index.md"}, slices.Collect(maps.Keys(tree)))
	assert.Equal(t, content, tree[SourceName(file.SHA256)])

	s := newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, nil, s))
	assert.Equal(t, []string{"docs/deploy.md", SourceName(file.SHA256), "index.md"}, s.names, "the source after the Document's file, before index.md")
	assert.Equal(t, content, s.files[SourceName(file.SHA256)])
	assert.Zero(t, s.begin.Since, "a whole export: no since")
	assert.Empty(t, s.begin.Removed)
}

// A bundle with a Document round-trips: an export imported into another bundle exports as the same listing,
// and the concept's file and the source are the same bytes; the source is taken back by the hash, with the
// type its bytes say.
func TestABundleWithADocumentRoundTrips(t *testing.T) {
	f := newServiceFixture(t)
	file, content := withDocument(t, f, "docs/deploy.txt")
	ctx := t.Context()
	first := t.TempDir()
	_, err := f.svc.ExportBundle(ctx, f.slug, first, false)
	require.NoError(t, err)
	was := treeOf(t, first)

	other := newServiceFixture(t)
	st, err := other.svc.ImportBundle(ctx, "import", first, other.slug, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.SourcesStored, "the source is stored by the hash")
	assert.Zero(t, st.SourcesMissing)
	meta, rc, err := other.svc.GetFile(ctx, token(t, other.svc, store.ScopeRead), other.slug, file.SHA256)
	require.NoError(t, err)
	back, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, content, back)
	assert.Equal(t, "text/plain", meta.MediaType, "the type the bytes say, not the one the client gave the door")
	assert.EqualValues(t, len(content), meta.Size)

	// The same import again: the concept is unchanged and the blob that stands is not written again.
	again, err := other.svc.ImportBundle(ctx, "import", first, other.slug, false, false)
	require.NoError(t, err)
	assert.Zero(t, again.SourcesStored, "a blob that stands is not written again")
	assert.Equal(t, 1, again.Unchanged)

	second := t.TempDir()
	_, err = other.svc.ExportBundle(ctx, other.slug, second, false)
	require.NoError(t, err)
	assert.Equal(t, was, treeOf(t, second), "the same listing, the same bytes")
}

// A delta export carries the source of every Document whose row is in the window, once: a later window
// writes nothing of it.
func TestADeltaExportCarriesTheSourceOfADocumentInTheWindow(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(ctx, token(t, f.svc, store.ScopeRead, store.ScopeWrite), f.slug, "notes/plain", "---\ntype: Note\n---\na note before the window\n")
	require.NoError(t, err)
	dir := t.TempDir()
	_, err = f.svc.ExportBundle(ctx, f.slug, dir, false)
	require.NoError(t, err)
	before := treeOf(t, dir)
	cursor, err := f.svc.FeedHead(ctx, f.slug)
	require.NoError(t, err)

	file, content := withFile(t, f, "docs/deploy.txt")
	d, err := f.svc.ExportBundleSince(ctx, f.slug, dir, cursor, true)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"docs/deploy.md", filepath.FromSlash(SourceName(file.SHA256))}, written(t, dir, before), "the Document's file and its source are new; index.md was made again")
	assert.Equal(t, 3, d.Written)
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(SourceName(file.SHA256))))
	require.NoError(t, err)
	assert.Equal(t, content, raw)

	stamp := stampOf(t, dir, SourceName(file.SHA256))
	later, err := f.svc.ExportBundleSince(ctx, f.slug, dir, d.Cursor, true)
	require.NoError(t, err)
	assert.Zero(t, later.Written, "nothing changed: nothing is written")
	assert.Equal(t, stamp, stampOf(t, dir, SourceName(file.SHA256)), "the source that holds is left alone")

	s := newSink()
	require.NoError(t, f.svc.ExportBundleTo(ctx, f.slug, &d.Cursor, s))
	assert.Equal(t, []string{"index.md"}, s.names, "an empty window carries no source")
}

// withFile stores a text file through the door in a bundle that stands.
func withFile(t *testing.T, f serviceFixture, name string) (file *File, content []byte) {
	t.Helper()
	content = []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	file, err := putFile(f, name, "text/plain", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)
	return file, content
}

// written names the files under dir that were not in before.
func written(t *testing.T, dir string, before map[string][]byte) []string {
	t.Helper()
	var out []string
	for rel, data := range treeOf(t, dir) {
		if _, old := before[rel]; !old && data != nil {
			out = append(out, rel)
		}
	}
	return out
}

func stampOf(t *testing.T, dir, rel string) int64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	require.NoError(t, err)
	return info.ModTime().UnixNano()
}

// An import that meets a Document whose source is in neither the directory nor the store stores the concept
// and counts it; the plan says the same and writes nothing.
func TestAnImportCountsASourceItCannotFind(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	sum := sumOf([]byte("a file the directory does not hold"))
	dir := writeFiles(t, map[string]string{
		"spec.md": "---\ntype: Document\ntitle: Spec\n" + okf.SourceSHAKey + ": " + sum + "\n" + okf.SourceReaderKey + ": pdf\n---\nthe text that was read\n",
	})
	plan, err := svc.PlanImport(ctx, dir, "docs", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, plan.SourcesMissing, "the plan counts it")
	assert.Zero(t, plan.SourcesStored)

	st, err := svc.ImportBundle(ctx, "import", dir, "docs", false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Created)
	assert.Equal(t, 1, st.SourcesMissing, "the concept is stored, the source is nowhere")
	assert.Zero(t, st.SourcesStored)
}

// An empty source — an empty text file a Document was read from — is stored by the hash as any other: the
// import does not end on the read of its head, and the plan says the same.
func TestAnEmptySourceIsStoredByTheHash(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	sum := sumOf(nil)
	dir := writeFiles(t, map[string]string{
		"spec.md":       "---\ntype: Document\ntitle: Spec\n" + okf.SourceSHAKey + ": " + sum + "\n" + okf.SourceReaderKey + ": txt\n---\nthe text that was read\n",
		SourceName(sum): "",
	})
	plan, err := svc.PlanImport(ctx, dir, "docs", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, plan.SourcesStored)
	assert.Zero(t, plan.SourcesMissing)

	st, err := svc.ImportBundle(ctx, "import", dir, "docs", false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, st.SourcesStored, "the empty source is stored by the hash")
	assert.Zero(t, st.SourcesMissing)
	meta, rc, err := svc.GetFile(ctx, token(t, svc, store.ScopeRead), "docs", sum)
	require.NoError(t, err)
	back, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Empty(t, back)
	assert.EqualValues(t, 0, meta.Size)
}

// Two Documents naming one source: the source is counted stored once — in a plan as in an import, into a
// bundle that stands and into a fresh one — and a source nowhere is counted for each Document naming it.
func TestASourceIsCountedStoredOnce(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	sum := sumOf([]byte("one file two Documents were read from"))
	note := func(title string) string {
		return "---\ntype: Document\ntitle: " + title + "\n" + okf.SourceSHAKey + ": " + sum + "\n" + okf.SourceReaderKey + ": txt\n---\nthe text that was read\n"
	}
	plain := writeFiles(t, map[string]string{"one.md": note("One"), "two.md": note("Two")})
	plan, err := svc.PlanImport(ctx, plain, "docs", ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, plan.SourcesMissing, "a source nowhere is counted for each Document")
	assert.Zero(t, plan.SourcesStored)
	st, err := svc.ImportBundle(ctx, "import", plain, "docs", false, false)
	require.NoError(t, err)
	assert.Equal(t, 2, st.SourcesMissing)
	assert.Zero(t, st.SourcesStored)

	held := writeFiles(t, map[string]string{"one.md": note("One"), "two.md": note("Two"), SourceName(sum): "one file two Documents were read from"})
	for _, slug := range []string{"docs", "later"} {
		plan, err = svc.PlanImport(ctx, held, slug, ImportOptions{})
		require.NoError(t, err)
		assert.Equal(t, 1, plan.SourcesStored, "%s: a hash is counted once in a plan", slug)
		assert.Zero(t, plan.SourcesMissing)
		st, err = svc.ImportBundle(ctx, "import", held, slug, false, false)
		require.NoError(t, err)
		assert.Equal(t, 1, st.SourcesStored, "%s: and once by the import", slug)
		assert.Zero(t, st.SourcesMissing)
	}
}
