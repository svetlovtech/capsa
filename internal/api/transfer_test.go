package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The two routes of a whole bundle over /api/v1: an import stores what a request's form carried as
// the import of a directory stores it, and an export answers the files the export of a directory
// writes. A script sends them; no tool does.

// v1FormConcept is a concept a form carries.
const v1FormConcept = "---\ntype: How-to\n---\nДеплой\nШаг один из формы.\n"

// smokeDir is the bundle the smoke test imports: three concepts and their index.md.
var smokeDir = filepath.Join("..", "..", "testdata", "smoke")

// filePart is one part of an import's form: a file's part, its name the file's path in the bundle,
// or — field set — a field of the form that carries no file.
type filePart struct {
	name    string
	content string
	field   bool
}

// form is the body of an import as a script sends it, its parts in the order given. It returns the
// request's Content-Type and its body.
func form(t *testing.T, parts ...filePart) (contentType, body string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		// The name goes in a quoted string as it is: a name that is not a path is the request's
		// own, and the part must carry it for the route to refuse it.
		name := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p.name)
		disposition := `form-data; name="` + name + `"`
		if !p.field {
			disposition += `; filename="file.md"`
		}
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", disposition)
		w, err := mw.CreatePart(h)
		require.NoError(t, err)
		_, err = io.WriteString(w, p.content)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	return mw.FormDataContentType(), buf.String()
}

// cutForm is a form's body cut before its end: inside its last file's content, the byte before the
// closing boundary. The file is shorter than it was sent and the form never closes. A cut inside a
// part's headers is not this case: the standard reader takes such a body for a form that ended.
func cutForm(t *testing.T, body string) string {
	t.Helper()
	end := strings.LastIndex(body, "\r\n--")
	require.NotEqual(t, -1, end, "the form's closing boundary")
	return body[:end-1]
}

// cutClosing is a form's body with its closing boundary line taken away: every part of it is whole,
// and the form never says it ended.
func cutClosing(t *testing.T, body string) string {
	t.Helper()
	end := strings.LastIndex(body, "\r\n--")
	require.NotEqual(t, -1, end, "the form's closing boundary")
	return body[:end]
}

// request is sent to the mounted routes with a bearer and the body's Content-Type: a form is
// refused without it.
func request(method, path, jwt, contentType string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Content-Type", contentType)
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	return req
}

func send(h http.Handler, method, path, jwt, contentType, body string) resp {
	return serve(h, request(method, path, jwt, contentType, strings.NewReader(body)))
}

func serve(h http.Handler, req *http.Request) resp {
	rec := serveRecorded(h, req)
	raw := rec.Body.String()
	out := resp{status: rec.Code, raw: raw}
	_ = json.Unmarshal([]byte(raw), &out.body)
	return out
}

func serveRecorded(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// tree is a directory's files: each file's path from the root and its bytes.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	require.NoError(t, err)
	return files
}

// archiveTree is the files of a gzip'd tar stream, each by the name it has in the archive.
func archiveTree(t *testing.T, r io.Reader) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(r)
	require.NoError(t, err, "the answer is gzip")
	files := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		require.Equal(t, byte(tar.TypeReg), h.Typeflag, "%s: a file, no link", h.Name)
		b, err := io.ReadAll(tr)
		require.NoError(t, err)
		files[h.Name] = string(b)
	}
	return files
}

// smokeFiles is testdata/smoke as a form carries it: index.md and a concept's file each, in path order.
func smokeFiles(t *testing.T) []filePart {
	t.Helper()
	parts := make([]filePart, 0, len(tree(t, smokeDir)))
	for p, content := range tree(t, smokeDir) {
		parts = append(parts, filePart{name: p, content: content})
	}
	slices.SortFunc(parts, func(a, b filePart) int { return strings.Compare(a.name, b.name) })
	require.Len(t, parts, 4, "index.md and three concepts")
	return parts
}

func mustToken(t *testing.T, f *v1Fix, plaintext string) *store.Token {
	t.Helper()
	tok, err := f.svc.Authenticate(t.Context(), plaintext)
	require.NoError(t, err)
	return tok
}

// held is what a bundle holds as a client sees it: each concept's path, what it is, its version and
// its content.
func held(t *testing.T, f *v1Fix, tok *store.Token, slug string) map[string]string {
	t.Helper()
	list, err := f.svc.ListConcepts(t.Context(), tok, slug, "", false)
	require.NoError(t, err)
	out := map[string]string{}
	for i := range list {
		c := &list[i]
		v, err := f.svc.GetConcept(t.Context(), tok, slug, c.Path)
		require.NoError(t, err)
		out[c.Path] = fmt.Sprintf("%s %s %d %d\n%s", c.Type, c.Status, c.Version, v.Version, v.Content)
	}
	return out
}

// rowCount is how many rows the audit log holds.
func rowCount(t *testing.T, f *v1Fix) int {
	t.Helper()
	page, err := f.svc.AuditSince(t.Context(), 0, 200)
	require.NoError(t, err)
	return len(page.Audit)
}

// loggedV1 is a server whose service keeps its log lines, with one bundle and a token that may read
// and write into it: what a refused request left in the logs is the test's.
func loggedV1(t *testing.T, logs io.Writer) (*service.Service, http.Handler, string) {
	t.Helper()
	svc := service.New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(logs, nil)), service.Config{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	admin, _, err := svc.CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	r := call(t, mux, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"vault"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	full, _, err := svc.CreateToken(t.Context(), "test", "full", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	return svc, mux, full
}

// TestV1TransferNeedsItsScope: an import needs write and an export read; neither makes a bundle; a
// token restricted to another bundle finds nothing to export, and its import is refused as every
// write into that bundle is.
func TestV1TransferNeedsItsScope(t *testing.T) {
	f := newV1Fix(t)
	importPath, exportPath := f.path("/bundles/{slug}/import", slugOps), f.path("/bundles/{slug}/export", slugOps)
	ct, body := form(t, filePart{name: "howto/new.md", content: v1FormConcept})
	assert.Equal(t, http.StatusForbidden, send(f.h, http.MethodPost, importPath, f.reader, ct, body).status, "an import needs write")
	assert.Equal(t, http.StatusForbidden, send(f.h, http.MethodGet, exportPath, f.writer, "", "").status, "an export needs read")
	assert.Equal(t, http.StatusUnauthorized, send(f.h, http.MethodPost, importPath, "", ct, body).status)
	assert.Equal(t, http.StatusUnauthorized, send(f.h, http.MethodGet, exportPath, "", "", "").status)

	assert.Equal(t, http.StatusNotFound, send(f.h, http.MethodPost, V1Prefix+"/bundles/ghost/import", f.full, ct, body).status, "the route creates no bundle")
	assert.Equal(t, http.StatusNotFound, send(f.h, http.MethodGet, V1Prefix+"/bundles/ghost/export", f.full, "", "").status)

	// A foreign bundle: its export is not found, as on every read; its import is refused as every
	// write into it is, with the status the next write route answers.
	assert.Equal(t, http.StatusNotFound, send(f.h, http.MethodGet, f.path("/bundles/{slug}/export", "else"), f.other, "", "").status)
	aWrite := call(t, f.h, http.MethodPut, V1Prefix+"/bundles/else/concepts/howto/y", f.other, `{"content":"x"}`).status
	assert.Equal(t, aWrite, send(f.h, http.MethodPost, f.path("/bundles/{slug}/import", "else"), f.other, ct, body).status, "a foreign bundle's import: as every write into it")
	foreign := held(t, &f, mustToken(t, &f, f.full), "else")
	assert.Len(t, foreign, 1, "nothing reached the foreign bundle: its one concept, and not the form's")
	assert.NotContains(t, foreign, "howto/new", "the form's file did not reach the foreign bundle")
}

// TestV1ExportIsWhatCapsaExportWrites: the archive's files are the directory capsa export writes,
// byte for byte, the generated index.md among them; the headers name what the answer is and the
// bundle; the export writes no row.
func TestV1ExportIsWhatCapsaExportWrites(t *testing.T) {
	f := newV1Fix(t)
	r := call(t, f.h, http.MethodPost, "/api/admin/bundles", f.admin, `{"slug":"kb"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	st, err := f.svc.ImportBundleWith(t.Context(), "test", smokeDir, "kb", service.ImportOptions{})
	require.NoError(t, err)
	require.Equal(t, 3, st.Concepts)

	out := t.TempDir()
	_, err = f.svc.ExportBundle(t.Context(), "kb", out, false)
	require.NoError(t, err)
	want := tree(t, out)
	require.Contains(t, want, "index.md", "the generated index.md is among the files")
	require.Equal(t, st.Concepts+1, len(want), "a concept's file each, and the generated index.md")
	rows := rowCount(t, &f)

	rec := serveRecorded(f.h, request(http.MethodGet, V1Prefix+"/bundles/kb/export", f.full, "", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, mimeGZIP, rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "kb", "the archive is named after the bundle")
	assert.Equal(t, want, archiveTree(t, rec.Body), "the archive is the directory, file for file and byte for byte")
	assert.Equal(t, rows, rowCount(t, &f), "an export writes no row")
}

// TestV1ImportIsWhatCapsaImportStores: what the route stores into one bundle is what the import of
// the directory stores into another — the same concepts at the same versions — and the answer is the
// import's counts. The audit row is the import's, under the token's name as on every write over
// /api/v1; a request that changes nothing writes none.
func TestV1ImportIsWhatCapsaImportStores(t *testing.T) {
	f := newV1Fix(t)
	for _, slug := range []string{"cli", "door"} {
		r := call(t, f.h, http.MethodPost, "/api/admin/bundles", f.admin, `{"slug":"`+slug+`"}`)
		require.Equal(t, http.StatusCreated, r.status, r.raw)
	}
	want, err := f.svc.ImportBundleWith(t.Context(), "cli", smokeDir, "cli", service.ImportOptions{})
	require.NoError(t, err)
	require.Equal(t, 3, want.Concepts)
	tok := mustToken(t, &f, f.full)

	ct, body := form(t, smokeFiles(t)...)
	r := send(f.h, http.MethodPost, V1Prefix+"/bundles/door/import", f.full, ct, body)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.ImportStats
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	for _, c := range []struct {
		name string
		a, b int
	}{{"concepts", want.Concepts, got.Concepts}, {"created", want.Created, got.Created}, {"updated", want.Updated, got.Updated},
		{"unchanged", want.Unchanged, got.Unchanged}, {"edges", want.Edges, got.Edges}, {"pending chunks", want.Pending, got.Pending}} {
		assert.Equal(t, c.a, c.b, c.name)
	}
	assert.Equal(t, want.Lint, got.Lint, "the linter's counts")
	assert.True(t, got.Complete)
	assert.Empty(t, got.Prune, "no prune rides the route")

	stored := held(t, &f, tok, "door")
	assert.Equal(t, held(t, &f, tok, "cli"), stored, "the route stores what the import of the directory stores")
	assert.Len(t, stored, 3)
	rows := doorRows(auditRows(t, &f, "bundle.import"))
	require.Len(t, rows, 1, "the import's row")
	assert.Equal(t, "api:full", rows[0].Actor, "the actor is the token's, as on every write over /api/v1")
	total := rowCount(t, &f)

	r = send(f.h, http.MethodPost, V1Prefix+"/bundles/door/import", f.full, ct, body)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.Equal(t, 3, got.Unchanged)
	assert.Zero(t, got.Created)
	assert.Equal(t, total, rowCount(t, &f), "a request that changed nothing writes no row")
	assert.Equal(t, stored, held(t, &f, tok, "door"))
}

// TestV1ImportRefusesBeforeAnythingIsStored: a part whose name is not a path in the bundle is 400,
// and the file before it is not stored; the answer names the part's place, never its name or its
// content. Only a file's part is taken. A body that is not a form, or one that is cut, is 422.
func TestV1ImportRefusesBeforeAnythingIsStored(t *testing.T) {
	f := newV1Fix(t)
	tok := mustToken(t, &f, f.full)
	path := f.path("/bundles/{slug}/import", slugOps)
	before, rows := held(t, &f, tok, slugOps), rowCount(t, &f)
	for _, name := range []string{"../zzrefused.md", "/zzrefused.md", "a//zzrefused.md", `a\zzrefused.md`, "", ".", "a/./zzrefused.md", "a/../zzrefused.md"} {
		ct, body := form(t, filePart{name: "aa/first.md", content: v1FormConcept}, filePart{name: name, content: "REFUSED CONTENT\n"})
		r := send(f.h, http.MethodPost, path, f.full, ct, body)
		require.Equal(t, http.StatusBadRequest, r.status, "name %q: %s", name, r.raw)
		assert.Contains(t, r.raw, "file 2", "name %q: the refusal names the part's place", name)
		assert.NotContains(t, r.raw, "REFUSED CONTENT")
		assert.NotContains(t, r.raw, "zzrefused", "name %q: never the name", name)
	}
	assert.Equal(t, before, held(t, &f, tok, slugOps), "nothing was stored")
	assert.Equal(t, rows, rowCount(t, &f), "nothing was audited")

	// A field of the form is not a file: it is not stored, and the file beside it is. A concept's
	// path is its file's without the extension.
	ct, body := form(t, filePart{name: "howto/from-form.md", content: "a field, not a file", field: true}, filePart{name: "howto/from-form.md", content: v1FormConcept})
	r := send(f.h, http.MethodPost, path, f.full, ct, body)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	var got service.ImportStats
	require.NoError(t, json.Unmarshal([]byte(r.raw), &got))
	assert.Equal(t, 1, got.Created)
	stored := held(t, &f, tok, slugOps)
	require.Contains(t, stored, "howto/from-form", "the file's part is stored")
	assert.Contains(t, stored["howto/from-form"], "Шаг один из формы.")
	assert.NotContains(t, stored["howto/from-form"], "a field, not a file", "the field is not a file")

	assert.Equal(t, http.StatusUnprocessableEntity, send(f.h, http.MethodPost, path, f.full, "application/json", `{"path":"tasks/first"}`).status, "not a form")
	// A body that is not a form — empty, with no boundary line — or one cut inside a file or right
	// after one is 422: nothing is stored, and no answer names a file.
	ct, body = form(t, filePart{name: "howto/cut.md", content: v1FormConcept})
	for _, c := range []struct{ name, contentType, body string }{
		{"a form's content type over a body without its boundary", ct, "no boundary line in this body"},
		{"an empty body under a form's content type", ct, ""},
		{"a body cut inside its last file", ct, cutForm(t, body)},
		{"a form whose closing boundary is cut away", ct, cutClosing(t, body)},
	} {
		r := send(f.h, http.MethodPost, path, f.full, c.contentType, c.body)
		assert.Equal(t, http.StatusUnprocessableEntity, r.status, "%s: %s", c.name, r.raw)
		assert.NotContains(t, r.raw, "Шаг один", "%s: the answer carries no file's content", c.name)
	}
	assert.NotContains(t, held(t, &f, tok, slugOps), "howto/cut", "a cut body stores nothing")
}

// TestV1ImportRefusesWhatLooksLikeASecret: a line that looks like a secret is 422 — the bundle, the
// count and the rule — and neither the answer nor a log line carries the file's name, its line or
// the value. Nothing is stored.
func TestV1ImportRefusesWhatLooksLikeASecret(t *testing.T) {
	logs := &bytes.Buffer{}
	svc, h, full := loggedV1(t, logs)
	tok, err := svc.Authenticate(t.Context(), full)
	require.NoError(t, err)
	generated := "generated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n"
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	clean := "---\ntype: Note\ntitle: Clean note\ndescription: A kept note.\n" + generated + "---\n# Clean\n\nText.\n"
	leaky := "---\ntype: Note\ntitle: The leaky note\ndescription: Holds a line.\n" + generated + "---\n# Leaky\n\nThe key is " + line + ".\n"

	rows := func() int {
		page, err := svc.AuditSince(t.Context(), 0, 200)
		require.NoError(t, err)
		return len(page.Audit)
	}
	before := rows()
	ct, body := form(t, filePart{name: "notes/clean.md", content: clean}, filePart{name: "notes/leaky.md", content: leaky})
	r := send(h, http.MethodPost, V1Prefix+"/bundles/vault/import", full, ct, body)
	require.Equal(t, http.StatusUnprocessableEntity, r.status, r.raw)
	assert.Contains(t, r.raw, "import into vault")
	assert.Contains(t, r.raw, "1 line")
	assert.Contains(t, r.raw, okf.RuleSecret)
	for _, secret := range []string{"A1b2", "leaky.md", "notes/", "The leaky note", "The key is", ":9"} {
		assert.NotContains(t, r.raw, secret)
		assert.NotContains(t, logs.String(), secret)
	}
	list, err := svc.ListConcepts(t.Context(), tok, "vault", "", false)
	require.NoError(t, err)
	assert.Empty(t, list, "nothing was stored")
	assert.Equal(t, before, rows(), "nothing was audited")
}

// repeat is a reader of one byte, without end.
type repeat byte

func (r repeat) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}

// overCap is a form whose one file is longer than the cap of a body: streamed, and never held whole.
func overCap() (string, io.Reader) {
	const boundary = "ie1overcap"
	head := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"big.md\"; filename=\"file.md\"\r\n\r\n"
	return "multipart/form-data; boundary=" + boundary,
		io.MultiReader(strings.NewReader(head), io.LimitReader(repeat('a'), maxImportBody+4096), strings.NewReader("\r\n--"+boundary+"--\r\n"))
}

// TestV1ImportOverTheCapIs413: a body over the cap is 413, and nothing of it is stored or audited.
func TestV1ImportOverTheCapIs413(t *testing.T) {
	f := newV1Fix(t)
	tok := mustToken(t, &f, f.full)
	before, rows := held(t, &f, tok, slugOps), rowCount(t, &f)
	ct, body := overCap()
	r := serve(f.h, request(http.MethodPost, f.path("/bundles/{slug}/import", slugOps), f.full, ct, body))
	require.Equal(t, http.StatusRequestEntityTooLarge, r.status, r.raw)
	assert.Equal(t, before, held(t, &f, tok, slugOps))
	assert.Equal(t, rows, rowCount(t, &f))
}

// peekReader tells watch at its first byte, as peekWriter does at its own: the moments a private
// directory exists while a request runs.
type peekReader struct {
	io.Reader
	watch func()
}

func (r *peekReader) Read(p []byte) (int, error) {
	if r.watch != nil {
		r.watch()
		r.watch = nil
	}
	return r.Reader.Read(p)
}

type peekWriter struct {
	*httptest.ResponseRecorder
	watch func()
}

func (w *peekWriter) Write(p []byte) (int, error) {
	if w.watch != nil {
		w.watch()
		w.watch = nil
	}
	return w.ResponseRecorder.Write(p)
}

// watched serves a request and calls watch at the first byte of its body and of its answer.
func watched(h http.Handler, req *http.Request, watch func()) resp {
	req.Body = io.NopCloser(&peekReader{Reader: req.Body, watch: watch})
	rec := httptest.NewRecorder()
	h.ServeHTTP(&peekWriter{ResponseRecorder: rec, watch: watch}, req)
	raw := rec.Body.String()
	out := resp{status: rec.Code, raw: raw}
	_ = json.Unmarshal([]byte(raw), &out.body)
	return out
}

// TestV1TransferLeavesNoPrivateDirectory: an import and an export work in a private directory under
// the OS temp. It exists while the request runs — read from inside the request — and is gone at the
// end of a failed request as at the end of a good one. The root is this test's own, so no other
// run's directory is counted.
func TestV1TransferLeavesNoPrivateDirectory(t *testing.T) {
	f := newV1Fix(t)
	private := t.TempDir()
	// The old value stands back before the test ends, and so before the fixture's own cleanup: its
	// server started under the old root.
	t.Setenv("TMPDIR", private)
	tok := mustToken(t, &f, f.full)
	_, err := f.svc.ImportBundleWith(t.Context(), "test", smokeDir, slugOps, service.ImportOptions{})
	require.NoError(t, err)
	importPath, exportPath := f.path("/bundles/{slug}/import", slugOps), f.path("/bundles/{slug}/export", slugOps)
	ct, good := form(t, filePart{name: "howto/from-form.md", content: v1FormConcept})
	refusedCT, refused := form(t, filePart{name: "../zzrefused.md", content: "x\n"})
	overCT, overBody := overCap()
	cutCT, cut := form(t, filePart{name: "howto/cut.md", content: v1FormConcept})

	for _, c := range []struct {
		name   string
		req    *http.Request
		status int
		prefix string
	}{
		{"an import", request(http.MethodPost, importPath, f.full, ct, strings.NewReader(good)), http.StatusOK, "capsa-import-"},
		{"an import refused", request(http.MethodPost, importPath, f.full, refusedCT, strings.NewReader(refused)), http.StatusBadRequest, "capsa-import-"},
		{"an import over the cap", request(http.MethodPost, importPath, f.full, overCT, overBody), http.StatusRequestEntityTooLarge, "capsa-import-"},
		{"an import cut", request(http.MethodPost, importPath, f.full, cutCT, strings.NewReader(cutForm(t, cut))), http.StatusUnprocessableEntity, "capsa-import-"},
		{"an export", request(http.MethodGet, exportPath, f.full, "", nil), http.StatusOK, "capsa-export-"},
	} {
		var during []string
		r := watched(f.h, c.req, func() {
			names, err := os.ReadDir(private)
			require.NoError(t, err)
			for _, n := range names {
				during = append(during, n.Name())
			}
		})
		require.Equal(t, c.status, r.status, c.name)
		require.Len(t, during, 1, "%s: one private directory while the request ran", c.name)
		assert.True(t, strings.HasPrefix(during[0], c.prefix), "%s: %s", c.name, during[0])
		left, err := os.ReadDir(private)
		require.NoError(t, err)
		assert.Empty(t, left, "%s: the directory is gone at the end", c.name)
	}
	assert.Contains(t, held(t, &f, tok, slugOps), "howto/from-form", "the import stored its file")
}

// v1Call is call for a line of /api/v1 whose body has a type of its own: an import's is a multipart
// form.
func v1Call(t *testing.T, h http.Handler, method, path, jwt, pattern string) resp {
	t.Helper()
	if pattern == "/bundles/{slug}/import" {
		ct, body := form(t, filePart{name: "howto/from-form.md", content: v1FormConcept})
		return send(h, method, path, jwt, ct, body)
	}
	return call(t, h, method, path, jwt, v1Body(route{method: method, pattern: pattern}))
}
