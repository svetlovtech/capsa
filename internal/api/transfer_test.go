package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// zEntry is one entry of an archive: its header and its bytes. A test makes an archive of entries
// and reads an answer's into them.
type zEntry struct {
	hdr  tar.Header
	data string
}

// file is a regular entry named name.
func file(name, data string) zEntry {
	return zEntry{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600}, data: data}
}

// archiveOf makes the archive of entries, in their order.
func archiveOf(t *testing.T, entries ...zEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for i := range entries {
		e := &entries[i]
		hdr := e.hdr
		hdr.Size = int64(len(e.data))
		require.NoError(t, tw.WriteHeader(&hdr), "the entry's header")
		_, err := tw.Write([]byte(e.data))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// headerBlock is a tar header block written by hand: one the standard library's writer will not write —
// an entry that says it holds more bytes than its body has, or than its type holds.
func headerBlock(t *testing.T, name string, typeflag byte, size int64) []byte {
	t.Helper()
	var b [512]byte
	octal := func(field []byte, v int64) {
		digits := strconv.FormatInt(v, 8)
		require.LessOrEqual(t, len(digits), len(field)-1, "the field holds its number")
		copy(field[len(field)-1-len(digits):len(field)-1], digits)
	}
	copy(b[0:100], name)
	octal(b[100:108], 0o600)
	octal(b[124:136], size)
	for i := 148; i < 156; i++ {
		b[i] = ' ' // the checksum's place, as it is summed
	}
	b[156] = typeflag
	copy(b[257:263], "ustar\x00")
	copy(b[263:265], "00")
	var sum int
	for i := range b {
		sum += int(b[i])
	}
	octal(b[148:155], int64(sum))
	return b[:]
}

// sizedEntry is an archive of one entry that says it holds size bytes and ends there: the import
// refuses it before it reads a byte of it.
func sizedEntry(t *testing.T, size int64) []byte {
	t.Helper()
	block := headerBlock(t, "big.bin", tar.TypeReg, size)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(block)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// gzipOf is data in gzip: a body that is gzip and no archive.
func gzipOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(data)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// readArchive reads an archive as a client does: every entry, in its order.
func readArchive(t *testing.T, body []byte) []zEntry {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(body))
	require.NoError(t, err, "the answer is an archive in gzip")
	tr := tar.NewReader(zr)
	var out []zEntry
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		require.NoError(t, err)
		data, err := io.ReadAll(tr)
		require.NoError(t, err)
		out = append(out, zEntry{hdr: *hdr, data: string(data)})
	}
}

// archiveNames is the order of an archive's entries, by name.
func archiveNames(entries []zEntry) []string {
	out := make([]string, 0, len(entries))
	for i := range entries {
		out = append(out, entries[i].hdr.Name)
	}
	return out
}

// exportHead is the first entry of an export's archive — its cursors and what it removed — with the
// entries after it.
func exportHead(t *testing.T, body []byte) (service.ExportHead, []zEntry) {
	t.Helper()
	entries := readArchive(t, body)
	require.NotEmpty(t, entries, "the archive's entries")
	require.Equal(t, exportMeta, entries[0].hdr.Name, "the first entry")
	var h service.ExportHead
	require.NoError(t, json.Unmarshal([]byte(entries[0].data), &h))
	return h, entries[1:]
}

// exportCursor is where an export says the next one starts: the head of the feed as it read it.
func exportCursor(t *testing.T, out rawResp) int64 {
	t.Helper()
	head, _ := exportHead(t, out.body)
	return head.Cursor
}

// dirFiles is a directory as an archive's files: every regular file under its name from the root.
func dirFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	require.NoError(t, err)
	return files
}

// archiveAsDir unpacks an export's archive into dir, as a person who got the archive would: the files
// it holds, by name.
func archiveAsDir(t *testing.T, body []byte, dir string) map[string]string {
	t.Helper()
	entries := readArchive(t, body)
	for i := range entries {
		e := &entries[i]
		require.Equal(t, byte(tar.TypeReg), e.hdr.Typeflag, "%s: a regular file", e.hdr.Name)
		p := filepath.Join(dir, filepath.FromSlash(e.hdr.Name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(e.data), 0o600))
	}
	return dirFiles(t, dir)
}

// filesOf is a directory's files as entries, in path order.
func filesOf(files map[string]string) []zEntry {
	entries := make([]zEntry, 0, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entries = append(entries, file(name, files[name]))
	}
	return entries
}

// rawResp is an answer read as bytes: an archive's, or an error's.
type rawResp struct {
	status      int
	contentType string
	disposition string
	body        []byte
}

// callBytes is call with a body of bytes under a content type.
func callBytes(t *testing.T, h http.Handler, method, path, jwt, contentType string, body []byte) rawResp {
	t.Helper()
	return callReader(t, h, method, path, jwt, contentType, bytes.NewReader(body))
}

// callReader is callBytes whose body is a reader: one longer than memory holds.
func callReader(t *testing.T, h http.Handler, method, path, jwt, contentType string, body io.Reader) rawResp {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rawResp{status: rec.Code, contentType: rec.Header().Get("Content-Type"), disposition: rec.Header().Get("Content-Disposition"), body: rec.Body.Bytes()}
}

// feedHead is the head of the change feed: the cursor an export names.
func feedHead(t *testing.T, f *v1Fix, slug string) int64 {
	t.Helper()
	head, err := f.svc.FeedHead(t.Context(), slug)
	require.NoError(t, err)
	return head
}

// importRowCount is how many rows the audit log holds for bundle.import: what an import that stored
// nothing must leave as it was.
func importRowCount(t *testing.T, f *v1Fix) int {
	t.Helper()
	return len(auditRows(t, f, "bundle.import"))
}

// importRow is the bundle's import row in the change feed: a change of the whole bundle, naming no path.
func importRow(t *testing.T, f *v1Fix, slug string) store.Change {
	t.Helper()
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.full)
	require.NoError(t, err)
	cursor := int64(0)
	for {
		page, err := f.svc.Changes(t.Context(), tok, &cursor, slug, service.MaxChangesLimit)
		require.NoError(t, err)
		for _, ch := range page.Changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
			if ch.Kind == "bundle.import" {
				assert.Empty(t, ch.Path, "the row names no path: never the temporary directory")
				return ch
			}
		}
		if !page.HasMore {
			t.Fatalf("no import row for %s", slug)
		}
		cursor = page.Next
	}
}

// concepts lists a bundle's concepts through the door.
func concepts(t *testing.T, f *v1Fix, slug string) []any {
	t.Helper()
	r := call(t, f.h, http.MethodGet, v1Prefix+"/bundles/"+slug+"/concepts", f.full, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	list, _ := r.obj()["concepts"].([]any)
	return list
}

// importDirs lists what an import left under the server's temporary directory: capsa's entries.
func importDirs(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(os.TempDir())
	require.NoError(t, err)
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "capsa-import-") {
			out = append(out, e.Name())
		}
	}
	return out
}

const (
	ownIndex = "---\nokf_version: \"0.3\"\ntitle: \"One's own\"\ndescription: \"A bundle this test writes.\"\n---\n\n# One's own\n"
	ownTask  = "---\ntype: Task\ntitle: Ship\ndescription: Put a release out.\nstatus: open\n---\n## Work\n\nDo it.\n"
	ownHowTo = "---\ntype: How-to\ntitle: Deploy Harbor\ndescription: The steps.\n---\n\n# Deploy Harbor\n\n1. Start it.\n"
	ownNote  = "---\ntype: Note\ntitle: Планы на лето\ndescription: What is wanted.\n---\n\n# Планы на лето\n\nText.\n"
	// ownNotePath is a concept's path with a space and a non-ASCII letter.
	ownNotePath = "notes/Планы на лето"
)

// ownFiles is a directory of this test: a task, a nested folder, and a name with a space and a
// non-ASCII letter — written under a directory of the test's, and named by path.
func ownFiles(t *testing.T) (dir string, files map[string]string) {
	t.Helper()
	files = map[string]string{"index.md": ownIndex, "tasks/ship.md": ownTask, "guides/deploy/harbor.md": ownHowTo, ownNotePath + ".md": ownNote}
	dir = t.TempDir()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(data), 0o600))
	}
	return dir, files
}

// unranked is a directory's files with a task's rank line — the moment of its import — as a mark.
func unranked(files map[string]string) map[string]string {
	out := make(map[string]string, len(files))
	for name, data := range files {
		out[name] = rankLine.ReplaceAllString(data, okf.RankKey+": <rank>")
	}
	return out
}

var rankLine = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(okf.RankKey) + `: -?\d+$`)

// without is files minus one.
func without(files map[string]string, name string) map[string]string {
	rest := maps.Clone(files)
	delete(rest, name)
	return rest
}

// newBundle creates a bundle through the admin API.
func newBundle(t *testing.T, f *v1Fix, slug string) {
	t.Helper()
	r := call(t, f.h, http.MethodPost, "/api/admin/bundles", f.admin, `{"slug":"`+slug+`"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
}

// importOverHTTP is an import through /api/v1: the entries as an archive, under the query asked.
func importOverHTTP(t *testing.T, f *v1Fix, slug, query string, entries ...zEntry) rawResp {
	t.Helper()
	return callBytes(t, f.h, http.MethodPost, v1Prefix+"/bundles/"+slug+"/import"+query, f.full, mimeGzip, archiveOf(t, entries...))
}

// exportOverHTTP is an export through /api/v1, whole, or with since when it is not negative.
func exportOverHTTP(t *testing.T, f *v1Fix, slug string, since int64) rawResp {
	t.Helper()
	path := v1Prefix + "/bundles/" + slug + "/export"
	if since >= 0 {
		path += "?since=" + strconv.FormatInt(since, 10)
	}
	r := callBytes(t, f.h, http.MethodGet, path, f.full, "", nil)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	assert.Equal(t, mimeGzip, r.contentType, "the answer is an archive in gzip")
	assert.Equal(t, `attachment; filename="`+slug+`.tar.gz"`, r.disposition)
	return r
}

// TestV1ExportRefusesACollision: a bundle where a concept stands under files/<sha256>/ and a Document's source
// of that hash is held has no archive an import takes. The door refuses it — 409, the cause as an export into a
// directory names it — before the archive's first byte, whole and with since; a concept under another 64-hex
// name is no collision, and its archive is answered.
func TestV1ExportRefusesACollision(t *testing.T) {
	f := newV1Fix(t)
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.full)
	require.NoError(t, err)
	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	file, err := f.svc.PutFile(t.Context(), tok, slugOps, "docs/deploy.txt", "The deploy flow", "text/plain", int64(len(content)), bytes.NewReader(content))
	require.NoError(t, err)
	source := service.SourceName(file.SHA256)
	_, _, err = f.svc.PutConcept(t.Context(), tok, slugOps, source+"/note", "---\ntype: Note\n---\na concept under the path\n")
	require.NoError(t, err, "the path is a valid one")
	unheld := sha256.Sum256([]byte("a source the store does not hold"))
	other := service.SourceName(hex.EncodeToString(unheld[:]))
	_, _, err = f.svc.PutConcept(t.Context(), tok, "else", other+"/note", "---\ntype: Note\n---\na concept under the path\n")
	require.NoError(t, err)

	for name, query := range map[string]string{"whole": "", "with since": "?since=0"} {
		t.Run(name, func(t *testing.T) {
			r := callBytes(t, f.h, http.MethodGet, v1Prefix+"/bundles/"+slugOps+"/export"+query, f.full, "", nil)
			require.Equal(t, http.StatusConflict, r.status, string(r.body))
			assert.Equal(t, mimeJSON, r.contentType, "no archive: an error with its detail")
			assert.Contains(t, string(r.body), source+": a directory stands where a Document's source goes")
			assert.Empty(t, r.disposition)
		})
	}

	r := exportOverHTTP(t, &f, "else", -1)
	assert.Contains(t, archiveNames(readArchive(t, r.body)), other+"/note.md", "a concept under another 64-hex name is no collision")
}

// TestV1TransferIsTheLocalOne: a bundle imported and exported through the routes is the one the service
// imports and exports from a directory, file for file. Two directories: the smoke bundle, and one with
// a task, a nested folder, a name with a space and a non-ASCII letter.
func TestV1TransferIsTheLocalOne(t *testing.T) {
	f := newV1Fix(t)
	own, _ := ownFiles(t)
	for _, b := range []struct{ name, dir, local, remote string }{
		{"the smoke bundle", filepath.Join("..", "..", "testdata", "smoke"), "smoke-local", "smoke-remote"},
		{"a task, a nested folder, a space and a non-ASCII letter", own, "own-local", "own-remote"},
	} {
		t.Run(b.name, func(t *testing.T) {
			newBundle(t, &f, b.local)
			newBundle(t, &f, b.remote)
			_, err := f.svc.ImportBundleWith(t.Context(), "test:local", b.dir, b.local, service.ImportOptions{})
			require.NoError(t, err)
			local := filepath.Join(t.TempDir(), "out")
			_, err = f.svc.ExportBundle(t.Context(), b.local, local, false)
			require.NoError(t, err)

			in := callBytes(t, f.h, http.MethodPost, v1Prefix+"/bundles/"+b.remote+"/import", f.full, mimeGzip, archiveOf(t, filesOf(dirFiles(t, b.dir))...))
			require.Equal(t, http.StatusOK, in.status, string(in.body))
			out := exportOverHTTP(t, &f, b.remote, -1)

			remote := filepath.Join(t.TempDir(), "out")
			got := archiveAsDir(t, out.body, remote)
			head, entries := exportHead(t, out.body)
			delete(got, exportMeta) // the archive's own first entry
			// A task's default rank is the moment of its import, and the two are two moments: apart from it
			// every file is equal.
			assert.Equal(t, unranked(dirFiles(t, local)), unranked(got), "every file equal, none extra, none missing")
			names := archiveNames(entries)
			assert.Equal(t, "index.md", names[len(names)-1], "index.md comes last")
			assert.Equal(t, slices.Sorted(maps.Keys(without(got, "index.md"))), names[:len(names)-1], "the concepts in path order")
			for _, e := range entries {
				assert.Equal(t, int64(exportMode), e.hdr.Mode, "%s: the mode", e.hdr.Name)
				assert.True(t, e.hdr.ModTime.IsZero() || e.hdr.ModTime.Equal(time.Unix(0, 0)), "%s: no time", e.hdr.Name)
			}
			assert.Zero(t, head.Since)
			assert.False(t, head.Whole)
			assert.Empty(t, head.Removed)
			assert.Equal(t, feedHead(t, &f, b.remote), head.Cursor)
			assert.Equal(t, "api:full", importRow(t, &f, b.remote).Actor, "the audit names the token under the API's name")
			// The same bytes at every export until the bundle changes.
			assert.Equal(t, out.body, exportOverHTTP(t, &f, b.remote, -1).body)
		})
	}
}

// TestV1OwnTaskCarriesItsRank: a task's file as the archive carries it has its x-capsa-rank, as the export
// into a directory writes it.
func TestV1OwnTaskCarriesItsRank(t *testing.T) {
	f := newV1Fix(t)
	newBundle(t, &f, "rank")
	_, files := ownFiles(t)
	require.Equal(t, http.StatusOK, importOverHTTP(t, &f, "rank", "", filesOf(files)...).status)
	_, entries := exportHead(t, exportOverHTTP(t, &f, "rank", -1).body)
	for _, e := range entries {
		if e.hdr.Name == "tasks/ship.md" {
			assert.Contains(t, e.data, okf.RankKey+":", "the task's rank is in its file")
			return
		}
	}
	t.Fatalf("the task's file is not in the archive")
}

// TestV1ExportSince: with since — the cursor an earlier export named — the archive carries what
// ExportBundleSince writes into a directory: after a change the changed file and index.md; after a
// prune every concept, and the entry names what the prune took away. The cursor is the feed's head.
func TestV1ExportSince(t *testing.T) {
	f := newV1Fix(t)
	newBundle(t, &f, "step")
	newBundle(t, &f, "step-local")
	own, files := ownFiles(t)
	_, err := f.svc.ImportBundleWith(t.Context(), "test:local", own, "step-local", service.ImportOptions{})
	require.NoError(t, err)
	local := filepath.Join(t.TempDir(), "out")
	_, err = f.svc.ExportBundle(t.Context(), "step-local", local, false)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, importOverHTTP(t, &f, "step", "", filesOf(files)...).status)

	// After a change: the changed file alone, and index.md.
	since := exportCursor(t, exportOverHTTP(t, &f, "step", -1))
	before := feedHead(t, &f, "step")
	changed := "---\ntype: How-to\ntitle: Deploy Harbor\ndescription: The steps, once more.\n---\n\n# Deploy Harbor\n\n1. Start it again.\n"
	for _, slug := range []string{"step", "step-local"} {
		r := call(t, f.h, http.MethodPut, v1Prefix+"/bundles/"+slug+"/concepts/guides/deploy/harbor", f.full, `{"content":`+strconv.Quote(changed)+`}`)
		require.Equal(t, http.StatusOK, r.status, r.raw)
	}
	out := exportOverHTTP(t, &f, "step", since)
	head, entries := exportHead(t, out.body)
	assert.Equal(t, []string{"guides/deploy/harbor.md", "index.md"}, archiveNames(entries), "the changed file and index.md")
	assert.Equal(t, since, head.Since)
	assert.False(t, head.Whole)
	assert.Empty(t, head.Removed)
	assert.Equal(t, feedHead(t, &f, "step"), head.Cursor)
	_, err = f.svc.ExportBundleSince(t.Context(), "step-local", local, before, true) // the directory rule is the export's
	require.NoError(t, err)
	stored := dirFiles(t, local)
	assert.Equal(t, stored["guides/deploy/harbor.md"], entries[0].data, "the changed file as the export in step writes it")
	assert.Equal(t, stored["index.md"], entries[1].data)

	// After a prune: the entry names what the prune took away, and every concept is in the archive —
	// the feed shows an import, a change of the whole bundle.
	since = exportCursor(t, exportOverHTTP(t, &f, "step", -1))
	before = feedHead(t, &f, "step")
	r := importOverHTTP(t, &f, "step", "?prune=true&yes=true", filesOf(without(files, ownNotePath+".md"))...)
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	out = exportOverHTTP(t, &f, "step", since)
	head, entries = exportHead(t, out.body)
	assert.Equal(t, []string{ownNotePath}, head.Removed)
	assert.True(t, head.Whole)
	assert.ElementsMatch(t, []string{"guides/deploy/harbor.md", "tasks/ship.md", "index.md"}, archiveNames(entries), "the concept the prune took away is not in the archive")
	_, err = f.svc.ImportBundleWith(t.Context(), "test:local", own, "step-local", service.ImportOptions{Prune: true, Yes: true, Exclude: []string{ownNotePath + ".md"}})
	require.NoError(t, err)
	_, err = f.svc.ExportBundleSince(t.Context(), "step-local", local, before, true)
	require.NoError(t, err)
	got := map[string]string{}
	for _, e := range entries {
		got[e.hdr.Name] = e.data
	}
	assert.Equal(t, unranked(dirFiles(t, local)), unranked(got), "the directory after the same steps as the archive holds")
}

// TestV1ImportRefused: what an import refuses stores nothing and writes no row, and leaves nothing under
// the server's temporary directory — a line that looks like a secret, an archive that is not one, an
// entry that is not a plain regular file, a bound gone over.
func TestV1ImportRefused(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	f := newV1Fix(t)
	newBundle(t, &f, "gate")
	path := v1Prefix + "/bundles/gate/import"
	clean := file("notes/clean.md", "---\ntype: Note\ntitle: Clean\ndescription: A kept note.\n---\n\n# Clean\n\nText.\n")
	line := "ghp_" +
		"A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	leaky := file("notes/leaky.md", "---\ntype: Note\ntitle: The leaky note\ndescription: Holds a line.\n---\n\n# Leaky\n\nThe key is "+line+".\n")

	// The secret gate answers before anything is written: no concept, no row, no directory.
	before := importRowCount(t, &f)
	r := callBytes(t, f.h, http.MethodPost, path, f.full, mimeGzip, archiveOf(t, clean, leaky))
	require.Equal(t, http.StatusBadRequest, r.status, string(r.body))
	assert.Contains(t, string(r.body), "secret")
	assert.Equal(t, before, importRowCount(t, &f), "no row")
	assert.Empty(t, importDirs(t), "the directory is gone")
	// allow-secrets stores the archive as written.
	r = callBytes(t, f.h, http.MethodPost, path+"?allow-secrets=true", f.full, mimeGzip, archiveOf(t, clean, leaky))
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	assert.Len(t, concepts(t, &f, "gate"), 2)
	assert.Greater(t, importRowCount(t, &f), before)

	// A body of another content type is 415.
	assert.Equal(t, http.StatusUnsupportedMediaType, callBytes(t, f.h, http.MethodPost, path, f.full, mimeJSON, []byte(`{"content":"x"}`)).status)

	kept := len(concepts(t, &f, "gate"))
	for _, c := range badArchives(t) {
		before := importRowCount(t, &f)
		r := callReader(t, f.h, http.MethodPost, path, f.full, c.contentType, bytes.NewReader(c.body))
		assert.Equal(t, c.status, r.status, "%s: %s", c.name, r.body)
		assert.Equal(t, before, importRowCount(t, &f), "%s: no row", c.name)
		assert.Len(t, concepts(t, &f, "gate"), kept, "%s: nothing stored", c.name)
		assert.Empty(t, importDirs(t), "%s: the directory is gone", c.name)
	}
}

// badArchive is a body an import refuses, with the status it answers.
type badArchive struct {
	name        string
	body        []byte
	contentType string
	status      int
}

// badArchives is what an import refuses: a body that is no archive, an entry that is not a plain regular
// file, and three of the four bounds. The body's, as it came, is not here: only bytes gzip cannot shrink
// reach it, and more of them than this host's memory holds at once.
func badArchives(t *testing.T) []badArchive {
	t.Helper()
	link := zEntry{hdr: tar.Header{Name: "link.md", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777}}
	device := zEntry{hdr: tar.Header{Name: "dev/null", Typeflag: tar.TypeChar, Mode: 0o600}}
	whole := archiveOf(t, file("a.md", "one"))
	many := make([]zEntry, maxImportFiles+1)
	for i := range many {
		many[i] = file("dir/file-"+strconv.Itoa(i)+".md", "")
	}
	return []badArchive{
		{"a body that is not gzip", []byte("not an archive, not even gzip"), mimeGzip, http.StatusBadRequest},
		{"a gzip of what is not a tar archive", gzipOf(t, bytes.Repeat([]byte("x"), 1024)), mimeGzip, http.StatusBadRequest},
		{"an archive that ends early", whole[:len(whole)/2], mimeGzip, http.StatusBadRequest},
		{"a link", archiveOf(t, file("notes/first.md", "one"), link), mimeGzip, http.StatusBadRequest},
		{"a device", archiveOf(t, device), mimeGzip, http.StatusBadRequest},
		{"..", archiveOf(t, file("../escape.md", "x")), mimeGzip, http.StatusBadRequest},
		{"a name under ..", archiveOf(t, file("a/../../escape.md", "x")), mimeGzip, http.StatusBadRequest},
		{"an absolute path", archiveOf(t, file("/etc/passwd", "x")), mimeGzip, http.StatusBadRequest},
		{"an empty name", archiveOf(t, file("", "x")), mimeGzip, http.StatusBadRequest},
		{"a dot", archiveOf(t, file(".", "x")), mimeGzip, http.StatusBadRequest},
		{"a name with an empty part", archiveOf(t, file("a//b.md", "x")), mimeGzip, http.StatusBadRequest},
		{"a file under one that is a file", archiveOf(t, file("a", ""), file("a/b.md", "x")), mimeGzip, http.StatusBadRequest},
		{"a file named twice", archiveOf(t, file("a.md", "one"), file("a.md", "two")), mimeGzip, http.StatusBadRequest},
		{"a name over its bound", archiveOf(t, file(strings.Repeat("a", maxImportName+1), "x")), mimeGzip, http.StatusRequestEntityTooLarge},
		{"a size over its bound", sizedEntry(t, maxImportBytes+1), mimeGzip, http.StatusRequestEntityTooLarge},
		{"the files over their bound", archiveOf(t, many...), mimeGzip, http.StatusRequestEntityTooLarge},
	}
}

// TestV1TransferRestriction: a token restricted to another bundle gets the 404 an unknown bundle gets,
// on both routes, an archive in the body as any other.
func TestV1TransferRestriction(t *testing.T) {
	f := newV1Fix(t)
	in := archiveOf(t, file("howto/x.md", "Деплой\n"))
	var answers [2][2]rawResp
	for i, slug := range []string{"else", "ghost"} {
		path := v1Prefix + "/bundles/" + slug
		answers[i][0] = callBytes(t, f.h, http.MethodPost, path+"/import", f.other, mimeGzip, in)
		answers[i][1] = callBytes(t, f.h, http.MethodGet, path+"/export", f.other, "", nil)
	}
	for _, r := range []rawResp{answers[0][0], answers[0][1], answers[1][0], answers[1][1]} {
		assert.Equal(t, http.StatusNotFound, r.status, string(r.body))
	}
	assert.Equal(t, string(answers[1][0].body), strings.Replace(string(answers[0][0].body), "else", "ghost", 1), "a foreign bundle answers as an unknown one: the import")
	assert.Equal(t, string(answers[1][1].body), strings.Replace(string(answers[0][1].body), "else", "ghost", 1), "a foreign bundle answers as an unknown one: the export")
	// Through the admin API the same archive is exported.
	assert.Equal(t, http.StatusOK, callBytes(t, f.h, http.MethodGet, prefix+"/bundles/ops/export", f.admin, "", nil).status)
}

// TestV1ImportPruneNeedsYes: a prune that would take more than a tenth of what an import gave is refused
// above the line — 200 with what would go: the files are stored and nothing was deleted.
func TestV1ImportPruneNeedsYes(t *testing.T) {
	f := newV1Fix(t)
	newBundle(t, &f, "prune")
	_, files := ownFiles(t)
	require.Equal(t, http.StatusOK, importOverHTTP(t, &f, "prune", "", filesOf(files)...).status)
	r := importOverHTTP(t, &f, "prune", "?prune=true", file("tasks/ship.md", ownTask))
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	var st service.ImportStats
	require.NoError(t, json.Unmarshal(r.body, &st))
	assert.Equal(t, 2, st.Prune.WouldDelete, "two of the three concepts: above the tenth")
	assert.True(t, st.Prune.NeedsYes)
	assert.Len(t, concepts(t, &f, "prune"), 2, "nothing was deleted (the listing shows no task)")
	r = importOverHTTP(t, &f, "prune", "?prune=true&yes=true", file("tasks/ship.md", ownTask))
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	require.NoError(t, json.Unmarshal(r.body, &st))
	assert.Equal(t, 2, st.Removed)
	assert.Empty(t, concepts(t, &f, "prune"), "the two are gone; the task stays")
}

// TestPlainName: the names an archive may carry under its root, and the rest; and the bounds of an entry.
func TestPlainName(t *testing.T) {
	for name, want := range map[string]string{
		"a.md": "a.md", "./a.md": "a.md", "./a/b/Планы.md": "a/b/Планы.md", "a b/Планы.md": "a b/Планы.md",
		strings.Repeat("a", maxImportName): strings.Repeat("a", maxImportName),
		"":                                 "", ".": "", "..": "", "../a.md": "", "./": "", ".//a.md": "", "a/../b.md": "", "/a.md": "", "a//b.md": "", "a/./b.md": "", "a/": "",
	} {
		got, plain := plainName(name)
		assert.Equal(t, want != "", plain, "%q", name)
		assert.Equal(t, want, got, "%q", name)
	}
	hdr := &tar.Header{Name: strings.Repeat("a", maxImportName+1), Typeflag: tar.TypeReg}
	// A plain name over its bound is a bound gone over, not a malformed one.
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusOf(checkEntry(hdr, 0, 0)), "a name over its bound")
	hdr.Name = "../a.md"
	assert.Equal(t, http.StatusBadRequest, statusOf(checkEntry(hdr, 0, 0)), "a name under ..")
	hdr.Typeflag = tar.TypeSymlink
	assert.Equal(t, http.StatusBadRequest, statusOf(checkEntry(hdr, 0, 0)), "a link")
	hdr.Typeflag, hdr.Name, hdr.Size = tar.TypeReg, "a.md", maxImportBytes
	assert.NoError(t, checkEntry(hdr, maxImportFiles-1, 0))
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusOf(checkEntry(hdr, maxImportFiles, 0)), "the files over their bound")
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusOf(checkEntry(hdr, 0, 1)), "the size over its bound")
}

// The status of what a reader of the archive answered: the body over its bound alone is 413; the rest — a
// body that is not gzip, not a tar archive or one that ends early — is 400. The bound itself is
// http.MaxBytesReader's at maxImportBytes; a body that reaches it is not made here.
func TestReaderError(t *testing.T) {
	assert.Equal(t, http.StatusRequestEntityTooLarge, statusOf(readerError(&http.MaxBytesError{Limit: maxImportBytes})), "the body over its bound")
	for _, err := range []error{io.ErrUnexpectedEOF, gzip.ErrHeader, tar.ErrHeader} {
		assert.Equal(t, http.StatusBadRequest, statusOf(readerError(err)), "%v", err)
	}
}

// TestV1ImportNamesUnderDot: an archive made as tar -C dir . names every entry ./… — the prefix is
// taken off, a directory entry is ignored, and the bundle is the one the plain names give.
func TestV1ImportNamesUnderDot(t *testing.T) {
	f := newV1Fix(t)
	for _, slug := range []string{"plain", "dotted"} {
		newBundle(t, &f, slug)
	}
	plain := filesOf(map[string]string{"index.md": ownIndex, "notes/Заметка.md": ownNote})
	dotted := make([]zEntry, 0, 2+len(plain))
	dotted = append(dotted, zEntry{hdr: tar.Header{Name: "./", Typeflag: tar.TypeDir}}, zEntry{hdr: tar.Header{Name: "./notes/", Typeflag: tar.TypeDir}})
	for i := range plain {
		dotted = append(dotted, file(dotSlash+plain[i].hdr.Name, plain[i].data))
	}
	for slug, entries := range map[string][]zEntry{"plain": plain, "dotted": dotted} {
		r := importOverHTTP(t, &f, slug, "", entries...)
		require.Equal(t, http.StatusOK, r.status, string(r.body))
	}
	// The two exports differ in the first entry alone: the cursor, which moved between them.
	a := readArchive(t, exportOverHTTP(t, &f, "plain", -1).body)[1:]
	b := readArchive(t, exportOverHTTP(t, &f, "dotted", -1).body)[1:]
	assert.Equal(t, a, b, "the same bundle from the plain names and from ./…")
}

// statusOf is the status an error of the handler answers; 0 for one the door does not know.
func statusOf(err error) int {
	code, _ := httpx.StatusCodeOf(err)
	return code
}

// TestWithImportDir: the directory is gone on every end — an error, a panic — and an error of the run
// names neither it nor what was in it.
func TestWithImportDir(t *testing.T) {
	tmp := t.TempDir()
	sentinel := errors.New("refused")
	named := func(_ context.Context, dir string) (*service.ImportStats, error) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("x"), 0o600))
		return nil, fmt.Errorf("read %s: %w", filepath.Join(dir, "a.md"), sentinel)
	}
	_, err := withImportDir(t.Context(), tmp, named)
	require.ErrorIs(t, err, sentinel)
	assert.Contains(t, err.Error(), "<temporary directory>/a.md")
	assert.NotContains(t, err.Error(), "capsa-import-")
	left, err := os.ReadDir(tmp)
	require.NoError(t, err)
	assert.Empty(t, left, "the directory is gone after an error")

	func() {
		defer func() { _ = recover() }()
		_, _ = withImportDir(t.Context(), tmp, func(context.Context, string) (*service.ImportStats, error) { panic("cut in the middle") })
	}()
	left, err = os.ReadDir(tmp)
	require.NoError(t, err)
	assert.Empty(t, left, "the directory is gone after a panic")

	st, err := withImportDir(t.Context(), tmp, func(context.Context, string) (*service.ImportStats, error) {
		return &service.ImportStats{Concepts: 1}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, st.Concepts)
}
