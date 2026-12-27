package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/adminui"
	"github.com/svetlovtech/capsa/internal/filestore/filestoretest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The upload of a file as an asset over the HTTP API: multipart alone, the first part that names a file the
// file, its bytes under the one bound, no store set refused by name.

// uploadBody is a multipart body of one file part under its name and type.
func uploadBody(t *testing.T, name, mediaType string, content []byte) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
	h.Set("Content-Type", mediaType)
	part, err := w.CreatePart(h)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return w.FormDataContentType(), &buf
}

// postFile calls the upload's door with a token's bearer.
func postFile(t *testing.T, mux http.Handler, jwt, slug, contentType string, body *bytes.Buffer, title string) resp {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, V1Prefix+"/bundles/"+slug+"/files", body)
	req.Header.Set("Content-Type", contentType)
	if title != "" {
		req.Header.Set(headerTitle, title)
	}
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return resp{status: rec.Code, raw: rec.Body.String()}
}

// A text file uploaded as multipart is an asset: 201 with its row — the hash of its bytes, its state read —
// and its concept of the type Asset. A body that is not multipart is 415 and nothing is stored; with no
// file store set the upload is 503 naming the setting; a body over the bound is 413 and nothing stays.
func TestPostFileIsAnAsset(t *testing.T) {
	st := teststore.Store(t)
	svc, mux, _ := adminOver(t, st)
	_, err := svc.CreateBundle(t.Context(), "test", nameTest, "Test", "")
	require.NoError(t, err)
	jwt, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(t.Context(), jwt)
	require.NoError(t, err)
	content := []byte("The harbour lights are on from the first of November.\n")
	sum := sha256.Sum256(content)

	// No store set: refused by name, and nothing is written.
	ct, body := uploadBody(t, "harbour.txt", "text/plain", content)
	r := postFile(t, mux, jwt, nameTest, ct, body, "")
	assert.Equal(t, http.StatusServiceUnavailable, r.status, r.raw)
	assert.Contains(t, r.raw, "CAPSA_FILES_DIR")
	_, err = svc.GetConcept(t.Context(), tok, nameTest, "harbour")
	assert.ErrorIs(t, err, service.ErrNotFound)

	svc.SetFileDir(t.TempDir())
	ct, body = uploadBody(t, "harbour.txt", "text/plain", content)
	r = postFile(t, mux, jwt, nameTest, ct, body, "The harbour")
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Contains(t, r.raw, `"path":"harbour.txt"`)
	assert.Contains(t, r.raw, `"sha256":"`+hex.EncodeToString(sum[:])+`"`)
	assert.Contains(t, r.raw, `"state":"`+store.AssetRead+`"`)
	assert.Contains(t, r.raw, `"kind":"`+store.AssetUpload+`"`)
	assert.Contains(t, r.raw, `"media_type":"text/plain"`)
	c, err := svc.GetConcept(t.Context(), tok, nameTest, "harbour")
	require.NoError(t, err)
	assert.Equal(t, "Asset", c.Type)
	assert.Equal(t, "The harbour", c.Title)

	// Not multipart: 415, and nothing is stored under that name.
	r = call(t, mux, http.MethodPost, V1Prefix+"/bundles/"+nameTest+"/files", jwt, "plain bytes")
	assert.Equal(t, http.StatusUnsupportedMediaType, r.status, r.raw)
	_, err = svc.GetConcept(t.Context(), tok, nameTest, "plain")
	assert.ErrorIs(t, err, service.ErrNotFound)

	// Over the bound, the envelope with the bytes: 413, and nothing is stored.
	small := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{FileMaxBytes: 8})
	small.SetFileDir(t.TempDir())
	h := NewHandler(small)
	smallMux := http.NewServeMux()
	h.Register(smallMux)
	ct, body = uploadBody(t, "big.txt", "text/plain", bytes.Repeat([]byte("a"), 64))
	r = postFile(t, smallMux, jwt, nameTest, ct, body, "")
	assert.Equal(t, http.StatusRequestEntityTooLarge, r.status, r.raw)
	_, err = svc.GetConcept(t.Context(), tok, nameTest, "big")
	assert.ErrorIs(t, err, service.ErrNotFound)
}

// The read door of an asset, by its concept's path: the row without the query, the bytes with content=1 —
// under the mime type, with nosniff, the console's Content-Security-Policy and the disposition of a
// Document's source, an HTML an attachment always; both doors answer alike. A path that is no asset, and a
// foreign bundle, are the not-found of a concept; bytes the store holds not are named, never a panic; no
// store set is 503 by name; a content that is neither absent nor 1 is 400.
func TestGetAssetAnswersTheRowAndTheBytes(t *testing.T) {
	st := teststore.Store(t)
	svc, mux, _ := adminOver(t, st)
	_, err := svc.CreateBundle(t.Context(), "test", nameTest, "Test", "")
	require.NoError(t, err)
	dir := t.TempDir()
	svc.SetFileDir(dir)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-uploader", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "test", "else", "Else", "")
	require.NoError(t, err)
	foreign, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-other", []string{store.ScopeRead}, []string{"else"})
	require.NoError(t, err)

	upload := func(name, mediaType string, b []byte) {
		ct, body := uploadBody(t, name, mediaType, b)
		require.Equal(t, http.StatusCreated, postFile(t, mux, writer, nameTest, ct, body, "").status)
	}
	const page = "<html><script>alert(1)</script></html>"
	text := []byte("The harbour lights are on from the first of November.\n")
	sum, pageSum := sha256.Sum256(text), sha256.Sum256([]byte(page))
	upload("harbour.txt", "text/plain", text)
	// The door takes the concept's path — the file's name without its extension; the row keeps the name.
	upload("page.html", "text/html", []byte(page))
	require.Equal(t, http.StatusCreated, call(t, mux, http.MethodPut, V1Prefix+"/bundles/"+nameTest+"/concepts/howto/x", writer, `{"content":"---\ntype: How-to\n---\nДеплой\nШаг один.\n"}`).status)

	const door = V1Prefix + "/bundles/" + nameTest + "/assets/"
	// The row: the facts memory_file answers, the path the concept's.
	r := call(t, mux, http.MethodGet, door+"harbour", reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Contains(t, r.raw, `"path":"harbour.txt"`)
	assert.Contains(t, r.raw, `"sha256":"`+hex.EncodeToString(sum[:])+`"`)
	assert.Contains(t, r.raw, `"media_type":"text/plain"`)
	assert.Contains(t, r.raw, `"state":"`+store.AssetRead+`"`)

	// The bytes: as written, under the row's type, with the console's CSP and the rule of a Document's source.
	out := callBytes(t, mux, http.MethodGet, door+"harbour?content=1", reader, "", nil)
	require.Equal(t, http.StatusOK, out.status, string(out.body))
	assert.Equal(t, string(text), string(out.body))
	assert.Equal(t, "text/plain", out.contentType)
	assert.Equal(t, "inline", out.disposition, "a plain text is one a browser may be shown")
	assert.Equal(t, adminui.CSP, callHead(t, mux, door+"harbour?content=1", reader).Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", callHead(t, mux, door+"harbour?content=1", reader).Get("X-Content-Type-Options"))

	out = callBytes(t, mux, http.MethodGet, door+"page?content=1", reader, "", nil)
	require.Equal(t, http.StatusOK, out.status, string(out.body))
	assert.Equal(t, page, string(out.body))
	assert.Equal(t, "text/html", out.contentType)
	assert.Equal(t, attach(hex.EncodeToString(pageSum[:])), out.disposition, "an HTML is saved, never run under capsa's origin")

	// The admin API answers the same row and the same bytes.
	root, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-root", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	assert.Contains(t, call(t, mux, http.MethodGet, "/api/admin/bundles/"+nameTest+"/assets/harbour", root, "").raw, `"path":"harbour.txt"`)
	assert.Equal(t, http.StatusForbidden, call(t, mux, http.MethodGet, "/api/admin/bundles/"+nameTest+"/assets/harbour", reader, "").status, "the admin API needs admin")

	// A path that is no asset: unknown, or a concept of another type — the not-found of a concept.
	for _, path := range []string{"nowhere", "howto/x"} {
		assert.Equal(t, http.StatusNotFound, call(t, mux, http.MethodGet, door+path, reader, "").status, path)
		assert.Equal(t, http.StatusNotFound, call(t, mux, http.MethodGet, door+path+"?content=1", reader, "").status, path)
	}
	// A foreign bundle is as an unknown one, the row and the bytes alike.
	assert.Equal(t, http.StatusNotFound, call(t, mux, http.MethodGet, door+"harbour", foreign, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, mux, http.MethodGet, door+"harbour?content=1", foreign, "").status)
	// The bytes need read.
	wonly, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-writer", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, call(t, mux, http.MethodGet, door+"harbour?content=1", wonly, "").status)

	// A content that is neither absent nor 1.
	assert.Equal(t, http.StatusBadRequest, call(t, mux, http.MethodGet, door+"harbour?content=yes", reader, "").status)

	// A blob the store holds not: named, and the row stands.
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, hex.EncodeToString(sum[:])) {
			return os.Remove(p)
		}
		return err
	}))
	r = call(t, mux, http.MethodGet, door+"harbour?content=1", reader, "")
	assert.Equal(t, http.StatusNotFound, r.status, r.raw)
	assert.Contains(t, r.raw, "bytes are not in the store")
	assert.Equal(t, http.StatusOK, call(t, mux, http.MethodGet, door+"harbour", reader, "").status, "the row is answered still")

	// No store set: 503, naming the setting; the row needs no store.
	bare := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{FileMaxBytes: fileBound})
	bareMux := http.NewServeMux()
	NewHandler(bare).Register(bareMux)
	r = call(t, bareMux, http.MethodGet, door+"page?content=1", reader, "")
	assert.Equal(t, http.StatusServiceUnavailable, r.status, r.raw)
	assert.Contains(t, r.raw, "CAPSA_FILES_DIR")
	assert.Equal(t, http.StatusOK, call(t, bareMux, http.MethodGet, door+"page", reader, "").status)
}

// callHead is the answer's head alone: the headers of a GET.
func callHead(t *testing.T, mux http.Handler, path, jwt string) http.Header {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	req.Header.Set("Authorization", "Bearer "+jwt)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Header()
}

// An asset whose bytes are in a bucket is served as one on disk is, with no file directory set: the upload's
// door answers the row with the hash of the object, and the read door streams the object — as written, under
// its type, inline. The store is the S3 store over a fake of the service, on the loopback.
func TestAnAssetInABucketIsServedByTheReadDoor(t *testing.T) {
	st := teststore.Store(t)
	svc, mux, _ := adminOver(t, st)
	_, err := svc.CreateBundle(t.Context(), "test", nameTest, "Test", "")
	require.NoError(t, err)
	bucket := filestoretest.NewS3(t)
	svc.SetFileStore(bucket.Store(t))
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-uploader", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	text := []byte("The harbour lights are on from the first of November.\n")
	sum := sha256.Sum256(text)
	ct, body := uploadBody(t, "harbour.txt", "text/plain", text)
	r := postFile(t, mux, writer, nameTest, ct, body, "The harbour")
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Contains(t, r.raw, `"sha256":"`+hex.EncodeToString(sum[:])+`"`)
	got, ok := bucket.Object(hex.EncodeToString(sum[:]))
	require.True(t, ok, "the bytes are the object under their hash")
	assert.Equal(t, text, got)

	const door = V1Prefix + "/bundles/" + nameTest + "/assets/"
	r = call(t, mux, http.MethodGet, door+"harbour", reader, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Contains(t, r.raw, `"sha256":"`+hex.EncodeToString(sum[:])+`"`)
	out := callBytes(t, mux, http.MethodGet, door+"harbour?content=1", reader, "", nil)
	require.Equal(t, http.StatusOK, out.status, string(out.body))
	assert.Equal(t, string(text), string(out.body))
	assert.Equal(t, "text/plain", out.contentType)
	assert.Equal(t, "inline", out.disposition, "a plain text is one a browser may be shown")
}

// A base's assets are listed at the bare path — the admin API's alone: a page, the newest row first, each row
// beside its concept's path, and a cursor where a page stands after it; the last page carries none. A state that
// is not one of the five, a connection that is not a row's id and a cursor of another base — or one this route
// did not make — are 400; a limit outside the page's bound is the page's own. A token
// without the admin scope is refused, and one restricted to another base reads a foreign base as unknown: 404,
// its own open. The rows alone: the answer carries no byte of a file.
func TestAssetsAreListedForAnAdministratorAlone(t *testing.T) {
	st := teststore.Store(t)
	svc, mux, admin := adminOver(t, st)
	_, err := svc.CreateBundle(t.Context(), "test", nameTest, "Test", "")
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "test", "else", "Else", "")
	require.NoError(t, err)
	svc.SetFileDir(t.TempDir())
	writer, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-uploader", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	restricted, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "list-admin", []string{store.ScopeAdmin}, []string{"else"})
	require.NoError(t, err)
	text := []byte("The harbour lights are on from the first of November.\n")
	for _, name := range []string{"one.txt", "two.txt"} {
		ct, body := uploadBody(t, name, "text/plain", text)
		require.Equal(t, http.StatusCreated, postFile(t, mux, writer, nameTest, ct, body, "").status)
	}
	const door = "/api/admin/bundles/"
	list := func(path, jwt string) resp { return call(t, mux, methodGET, door+path, jwt, "") }

	r := list(nameTest+"/assets", admin)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows := r.obj()["assets"].([]any)
	require.Len(t, rows, 2)
	first := rows[0].(map[string]any)
	assert.Equal(t, "two.txt", first["name"], "the newest row is the first")
	assert.Equal(t, "two", first["concept_path"], "a row stands beside its concept's path — the file's name without its extension")
	assert.Equal(t, "read", first["state"])
	assert.NotContains(t, r.raw, "next_cursor", "the last page carries no cursor")
	assert.NotContains(t, r.raw, "The harbour lights", "no byte of a file is in a listing")

	r = list(nameTest+"/assets?limit=1", admin)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	require.Len(t, r.obj()["assets"], 1)
	cursor := r.obj()["next_cursor"].(string)
	assert.NotEmpty(t, cursor, "a page stands after this one")
	r = list(nameTest+"/assets?limit=1&cursor="+cursor, admin)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rest := r.obj()["assets"].([]any)
	require.Len(t, rest, 1)
	assert.Equal(t, "one.txt", rest[0].(map[string]any)["name"], "the page continues after the cursor's row")
	assert.NotContains(t, r.raw, "next_cursor")
	assert.Equal(t, http.StatusBadRequest, list("else/assets?cursor="+cursor, admin).status, "a cursor of another base is refused")
	// A cursor this route did not make — not of the encoding, not JSON, or made for another base — is 400, and
	// one of this base without the id of a row — absent, zero or negative — as well: the first page is asked
	// without a cursor, never through one. A limit outside the page's bound is the page's own.
	assert.Equal(t, http.StatusBadRequest, list(nameTest+"/assets?cursor=%3F%3F", admin).status, "a cursor that is not the encoding")
	assert.Equal(t, http.StatusBadRequest, list(nameTest+"/assets?cursor=YWJj", admin).status, "a cursor that is not JSON")
	assert.Equal(t, http.StatusBadRequest, list(nameTest+"/assets?cursor=eyJzbHVnIjoib3RoZXIiLCJpZCI6MX0", admin).status, "a cursor made for another base")
	for _, c := range []struct{ body, why string }{
		{fmt.Sprintf(`{"slug":%q}`, nameTest), "a cursor without an id"},
		{fmt.Sprintf(`{"slug":%q,"id":0}`, nameTest), "a cursor whose id is zero"},
		{fmt.Sprintf(`{"slug":%q,"id":-1}`, nameTest), "a cursor whose id is negative"},
		{fmt.Sprintf(`{"slug":%q,"id":1.5}`, nameTest), "a cursor whose id is not a whole number"},
		{fmt.Sprintf(`{"slug":%q,"id":"1"}`, nameTest), "a cursor whose id is not a number"},
	} {
		r := list(nameTest+"/assets?cursor="+base64.RawURLEncoding.EncodeToString([]byte(c.body)), admin)
		assert.Equal(t, http.StatusBadRequest, r.status, "%s: %s", c.why, c.body)
	}
	for _, limit := range []string{"-1", "1000"} {
		r = list(nameTest+"/assets?limit="+limit, admin)
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Len(t, r.obj()["assets"], 2, "limit=%s: a limit outside the bound is the page's own", limit)
	}

	assert.Equal(t, http.StatusBadRequest, list(nameTest+"/assets?state=shelved", admin).status, "a state that is not one of the five")
	assert.Equal(t, http.StatusBadRequest, list(nameTest+"/assets?connection=abc", admin).status, "a connection that is not a row's id")
	r = list(nameTest+"/assets?connection=999999", admin)
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Empty(t, r.obj()["assets"], "an id no row of this base holds names no file — as one of another base's connections does")
	assert.NotContains(t, r.raw, "next_cursor")
	assert.Equal(t, http.StatusOK, list(nameTest+"/assets?state=read", admin).status)
	assert.Empty(t, list(nameTest+"/assets?state=failed", admin).obj()["assets"], "a state no row stands at answers an empty page")

	assert.Equal(t, http.StatusForbidden, list(nameTest+"/assets", reader).status, "the admin API needs the admin scope")
	assert.Equal(t, http.StatusNotFound, list(nameTest+"/assets", restricted).status, "a base the token was not given is as unknown")
	assert.Equal(t, http.StatusNotFound, list("ghost/assets", admin).status, "an unknown base")
	assert.Equal(t, http.StatusOK, list("else/assets", restricted).status, "its own base it reads")
}

// TestGetAssetAnswersTheFourHeaders: an asset's bytes carry the four headers the two doors that serve bytes
// set through one function — the row's mime type, nosniff, the disposition of a Document's source (an HTML
// an attachment always) — and the door of the assets keeps the console's own Content-Security-Policy, never
// the sandbox of a source.
func TestGetAssetAnswersTheFourHeaders(t *testing.T) {
	st := teststore.Store(t)
	svc, mux, _ := adminOver(t, st)
	_, err := svc.CreateBundle(t.Context(), nameTest, nameTest, "Test", "")
	require.NoError(t, err)
	svc.SetFileDir(t.TempDir())
	uploader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "asset-uploader", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	const page = "<html><script>alert(1)</script></html>"
	ct, body := uploadBody(t, "page.html", "text/html", []byte(page))
	require.Equal(t, http.StatusCreated, postFile(t, mux, uploader, nameTest, ct, body, "").status)
	sum := sha256.Sum256([]byte(page))

	head := callHead(t, mux, V1Prefix+"/bundles/"+nameTest+"/assets/page?content=1", uploader)
	assert.Equal(t, "text/html", head.Get("Content-Type"), "the type as the reader of the bytes named it")
	assert.Equal(t, "nosniff", head.Get("X-Content-Type-Options"))
	assert.Equal(t, attach(hex.EncodeToString(sum[:])), head.Get("Content-Disposition"), "an HTML is saved, never run under capsa's origin")
	assert.Equal(t, adminui.CSP, head.Get("Content-Security-Policy"))
}
