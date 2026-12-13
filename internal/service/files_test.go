package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// sumOf is a file's name in blobs: its SHA-256 as 64 lower-case hex characters.
func sumOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// countingReader counts how many times a byte of it was asked for.
type countingReader struct {
	r     io.Reader
	reads int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	return c.r.Read(p)
}

// putFile stores a file through the door as a write-scoped token would, with its length declared.
func putFile(f serviceFixture, name, mediaType, title string, content []byte, r io.Reader) (*File, error) {
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	return f.svc.PutFile(context.Background(), tok, f.slug, name, title, mediaType, int64(len(content)), r)
}

// A file is stored as written and its text becomes a Document in the same request: the blob is found by its
// hash, the frontmatter carries the hash and the reader, the chunks are the text's. The same source again is
// no change.
func TestAFileIsStoredWithItsText(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n\n## Steps\n\n- step one\n- step two\n")

	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	file, err := putFile(f, "docs/deploy.txt", "text/plain; charset=utf-8", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)
	assert.Equal(t, "docs/deploy", file.Path)
	assert.Equal(t, 1, file.Version)
	assert.Equal(t, sumOf(content), file.SHA256)
	assert.EqualValues(t, len(content), file.Bytes)
	assert.Equal(t, "txt", file.Text.Reader)
	assert.Equal(t, utf8.RuneCount(content), file.Text.Characters)

	// The blob, by its hash, as it was written.
	meta, rc, err := f.svc.GetFile(ctx, tok, f.slug, file.SHA256)
	require.NoError(t, err)
	back, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "text/plain", meta.MediaType)
	assert.True(t, bytes.Equal(content, back), "the bytes as they were written")

	// The concept: a Document with the source's hash and its reader.
	v, err := f.svc.GetConcept(ctx, tok, f.slug, file.Path)
	require.NoError(t, err)
	c, err := okf.ParseConcept(file.Path, "docs", []byte(v.Content))
	require.NoError(t, err)
	assert.Equal(t, okf.DocumentType, c.Type)
	assert.Equal(t, "The deploy flow", c.Title)
	assert.Equal(t, file.SHA256, c.Frontmatter[okf.SourceSHAKey])
	assert.Equal(t, "txt", c.Frontmatter[okf.SourceReaderKey])
	assert.Contains(t, c.Body, "Everything deploys from the repo root.")

	// The same source again: the same version — no change, never a second version.
	again, err := putFile(f, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)
	assert.Equal(t, 1, again.Version, "the same file is no change")
	assert.Equal(t, file.SHA256, again.SHA256)
}

// A stream that ends before the length its client declared is refused whole: no blob, no concept. A read-scoped
// token is refused before a byte is read.
func TestAFileRefusedStoresNothing(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)

	_, err = putFile(f, "short.txt", "text/plain", "", bytes.Repeat([]byte("x"), 100), strings.NewReader("short"))
	require.ErrorIs(t, err, store.ErrBlobHash)
	n, err := f.repo.CountBlobs(ctx)
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{}, n, "no blob")

	tok := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	counting := &countingReader{r: bytes.NewReader([]byte("a note"))}
	_, err = f.svc.PutFile(ctx, tok, f.slug, "note.txt", "", "text/plain", 6, counting)
	assert.ErrorIs(t, err, ErrForbidden)
	assert.Zero(t, counting.reads, "not a byte was read")
}

// A bundle without a Document is exported and imported as it was before the door: the export of the bundle an
// export was imported into is the first export, byte for byte.
func TestABundleWithoutADocumentExportsAndImportsByteForByte(t *testing.T) {
	svc, _ := newService(t, nil)
	src, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", src, "smoke", false, false)
	require.NoError(t, err)
	first := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "smoke", first, false)
	require.NoError(t, err)
	was := treeOf(t, first)
	require.NotEmpty(t, was)

	again := writeFiles(t, nil)
	for rel, data := range was {
		if data == nil {
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(again, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(again, rel), data, 0o600))
	}
	_, err = svc.ImportBundle(t.Context(), "import", again, "copy", false, false)
	require.NoError(t, err)
	second := t.TempDir()
	_, err = svc.ExportBundle(t.Context(), "copy", second, false)
	require.NoError(t, err)
	assert.Equal(t, was, treeOf(t, second), "the export of the bundle without a Document, byte for byte")
}

// The Document a stored file became lints clean in the store, as the file lints clean on disk: no error, no warning.
func TestLintBundleIsCleanOnAStoredDocument(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	_, err = putFile(f, "docs/deploy.txt", "text/plain; charset=utf-8", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)

	rep, err := f.svc.LintBundle(ctx, token(t, f.svc, store.ScopeRead), f.slug, okf.LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, rep.Files)
	assert.Zero(t, rep.Errors, "%v", keysOf(rep))
	assert.Zero(t, rep.Warnings, "%v", keysOf(rep))
}

// A file over a task another token's lease holds is refused as every write of the concept is: the lease is named,
// the task stands and no blob stays.
func TestAFileOverAClaimedTaskIsRefused(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	holder := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	_, err = f.svc.TaskCreate(ctx, holder, f.slug, TaskInput{Title: "made"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(ctx, holder, f.slug, "tasks/made", "")
	require.NoError(t, err)
	before := f.get(t, "tasks/made")

	rival := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	_, err = f.svc.PutFile(ctx, rival, f.slug, "tasks/made.txt", "", "text/plain", 6, strings.NewReader("a note"))
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	after := f.get(t, "tasks/made")
	assert.Equal(t, before.Version, after.Version, "the task stands")
	assert.Equal(t, okf.TaskInProgress, after.Status)
	n, err := f.repo.CountBlobs(ctx)
	require.NoError(t, err)
	assert.Equal(t, store.BlobSizes{}, n, "no blob")
}

// withoutSources is an export's tree without the sources under files/: the directory of one who copied a
// bundle's files and not its originals. A Document imported from it stands without its source.
func withoutSources(tree map[string][]byte) map[string]string {
	out := map[string]string{}
	for rel, data := range tree {
		if top, _, _ := strings.Cut(rel, string(filepath.Separator)); data != nil && top != SourceDir {
			out[rel] = string(data)
		}
	}
	return out
}

// rewritten names the files under dir whose bytes are not those of before: written again, or new.
func rewritten(t *testing.T, dir string, before map[string][]byte) []string {
	t.Helper()
	var out []string
	for rel, data := range treeOf(t, dir) {
		if old, had := before[rel]; data != nil && (!had || !bytes.Equal(old, data)) {
			out = append(out, rel)
		}
	}
	return out
}

// The same file stored again through the door over a concept that stands under its path. Over a Document that
// holds its source the write is no change, as it always was: the version stands, the feed names nothing and a
// mirror's window writes nothing. Over a Document whose source the store does not hold — imported without
// files/<sha256> — and over a Note that names no source, the write is a change: the concept takes a version,
// the feed names its write by the path and never by the blob's own row, and the window carries the file and
// the source to the mirror. Once the store holds the source, the next write of the same file is no change.
func TestTheSameFileAgainIsAChangeWhileTheStoreDoesNotHoldItsSource(t *testing.T) {
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	sum := sumOf(content)
	source := SourceName(sum)
	for _, tc := range []struct {
		name string
		// stands lays under docs/deploy the concept the door's write meets.
		stands func(t *testing.T, f serviceFixture)
		// version is what the door answers, fed the kinds the feed names since the cursor and carried the
		// files of the mirror the window writes.
		version int
		fed     []string
		carried []string
	}{
		{
			name: "a Document holding its source",
			stands: func(t *testing.T, f serviceFixture) {
				t.Helper()
				_, err := putFile(f, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
				require.NoError(t, err)
			},
			version: 1,
		},
		{
			name: "a Document whose source the store does not hold",
			stands: func(t *testing.T, f serviceFixture) {
				t.Helper()
				// Stored through the door elsewhere, exported and imported without files/: the state the
				// import's line tells a person to mend through the door.
				other := newServiceFixture(t)
				_, err := other.svc.CreateBundle(t.Context(), "test", other.slug, "Knowledge", "")
				require.NoError(t, err)
				_, err = putFile(other, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
				require.NoError(t, err)
				exported := t.TempDir()
				_, err = other.svc.ExportBundle(t.Context(), other.slug, exported, false)
				require.NoError(t, err)
				st, err := f.svc.ImportBundle(t.Context(), "import", writeFiles(t, withoutSources(treeOf(t, exported))), f.slug, false, false)
				require.NoError(t, err)
				require.Equal(t, 1, st.SourcesMissing, "the Document stands without its source")
			},
			version: 2, fed: []string{store.ActionConceptPut}, carried: []string{"docs/deploy.md", source},
		},
		{
			name: "a Note that names no source",
			stands: func(t *testing.T, f serviceFixture) {
				t.Helper()
				_, _, err := f.svc.PutConcept(t.Context(), token(t, f.svc, store.ScopeRead, store.ScopeWrite), f.slug, "docs/deploy", "---\ntype: Note\ntitle: The deploy flow\n---\na note before\n")
				require.NoError(t, err)
			},
			version: 2, fed: []string{store.ActionConceptPut}, carried: []string{"docs/deploy.md", source},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture(t)
			ctx := t.Context()
			_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
			require.NoError(t, err)
			tc.stands(t, f)

			// A folder kept in step with the bundle, and the cursor its next export starts from.
			mirror := t.TempDir()
			_, err = f.svc.ExportBundle(ctx, f.slug, mirror, false)
			require.NoError(t, err)
			before := treeOf(t, mirror)
			cursor, err := f.svc.FeedHead(ctx, f.slug)
			require.NoError(t, err)

			again, err := putFile(f, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
			require.NoError(t, err)
			assert.Equal(t, sum, again.SHA256)
			assert.Equal(t, tc.version, again.Version)

			since := cursor
			page, err := f.svc.Changes(ctx, systemToken("cli:import"), &since, f.slug, MaxChangesLimit)
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.fed, kinds(page), "the feed since the cursor")
			for _, c := range page.Changes {
				assert.Equal(t, "docs/deploy", c.Path, "the row names the Document's path")
			}
			assert.NotNil(t, auditOf(auditEntries(t, f.repo), store.ActionBlobPut, sum), "the blob's row is in the audit log")

			d, err := f.svc.ExportBundleSince(ctx, f.slug, mirror, cursor, true)
			require.NoError(t, err)
			assert.False(t, d.Whole, "a concept's row names a concept, not the whole bundle")
			assert.Equal(t, len(tc.fed), d.Changed)
			assert.ElementsMatch(t, tc.carried, rewritten(t, mirror, before), "the files the window carries")
			raw, err := os.ReadFile(filepath.Join(mirror, filepath.FromSlash(source)))
			require.NoError(t, err, "the source is in the mirror: carried by the window, or there from the whole export")
			assert.Equal(t, content, raw, "the source as it was written")

			// The store holds the source now: the same file again is no change.
			before, cursor = treeOf(t, mirror), d.Cursor
			third, err := putFile(f, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
			require.NoError(t, err)
			assert.Equal(t, tc.version, third.Version, "the version stands")
			since = cursor
			page, err = f.svc.Changes(ctx, systemToken("cli:import"), &since, f.slug, MaxChangesLimit)
			require.NoError(t, err)
			assert.Empty(t, page.Changes, "the feed names nothing")
			later, err := f.svc.ExportBundleSince(ctx, f.slug, mirror, cursor, true)
			require.NoError(t, err)
			assert.Zero(t, later.Written, "nothing changed: nothing is written")
			assert.Empty(t, rewritten(t, mirror, before))
		})
	}
}
