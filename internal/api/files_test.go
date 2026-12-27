package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The door of a file, over a store of its own: the service is built by hand — the bound small, the PDF's
// reader the test's own —, a bundle stands, and a token of each scope is on it. With the test server.

// fileBound is the door's bound in these tests, in place of CAPSA_FILE_MAX_MB's 50 MB.
const fileBound = 1024

// pdfBytes is a PDF's head as the bytes name it: the first eight are the mark every reader of PDFs goes by.
var pdfBytes = []byte("%PDF-1.7\n%âãÏÓ\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")

type fileFix struct {
	svc          *service.Service
	h            http.Handler
	admin, write string
}

// newFileFix mounts the doors over a store of the test server, the service under cfg (the bound: fileBound
// when none is named) and two tokens — the installation's and one of the write and read scopes — on the bundle ops.
func newFileFix(t *testing.T, cfg *service.Config) fileFix {
	t.Helper()
	if cfg.FileMaxBytes == 0 {
		cfg.FileMaxBytes = fileBound
	}
	svc := service.New(teststore.Store(t), nil, slog.New(slog.DiscardHandler), *cfg)
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "files-admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	write, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "files-writer", []string{store.ScopeWrite, store.ScopeRead}, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, call(t, mux, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"ops"}`).status)
	return fileFix{svc: svc, h: mux, admin: admin, write: write}
}

// countedBody is a body that counts its reads: a door that refused before a byte leaves the count at 0.
type countedBody struct {
	data  *strings.Reader
	reads int
}

func (b *countedBody) Read(p []byte) (int, error) {
	b.reads++
	return b.data.Read(p)
}

func (b *countedBody) Close() error { return nil }

// fileRequest is a request to the door as the wire brings it: the length the client declared — −1 for none —
// and the type it named.
func fileRequest(method, path, jwt string, body io.Reader, declared int64, contentType string) *http.Request {
	r := httptest.NewRequest(method, path, body)
	r.ContentLength = declared
	if jwt != "" {
		r.Header.Set("Authorization", "Bearer "+jwt)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	return r
}

// serve answers a request's status, headers and body.
func serve(h http.Handler, r *http.Request) (status int, head http.Header, body string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Code, rec.Header(), rec.Body.String()
}

// TestPutFileRefusedBeforeAByte: the rights and the shape are asked before a byte is read, and a refusal of
// the bytes stores nothing — the concept's path stays free.
func TestPutFileRefusedBeforeAByte(t *testing.T) {
	f := newFileFix(t, &service.Config{})
	require.Equal(t, http.StatusCreated, call(t, f.h, http.MethodPost, "/api/admin/bundles", f.admin, `{"slug":"beta","title":"beta"}`).status)
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), nameTest, "files-beta", []string{store.ScopeWrite}, []string{"beta"})
	require.NoError(t, err)

	for _, tc := range []struct {
		name, jwt, contentType string
		declared               int64
		want                   int
		detail                 string
	}{
		{name: "a read-scoped token", jwt: f.read(t), declared: 10, want: http.StatusForbidden, detail: "write"},
		{name: "a token restricted to another bundle", jwt: restricted, declared: 10, want: http.StatusNotFound, detail: "bundle not found"},
		{name: "multipart", jwt: f.write, declared: 10, contentType: "multipart/form-data; boundary=x", want: http.StatusUnsupportedMediaType, detail: "multipart/form-data"},
		{name: "a length declared over the bound", jwt: f.write, declared: fileBound + 1, want: http.StatusRequestEntityTooLarge, detail: "1025 bytes, and the bound is 1024"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &countedBody{data: strings.NewReader("0123456789")}
			status, _, raw := serve(f.h, fileRequest(http.MethodPut, V1Prefix+"/bundles/ops/files/spec.txt", tc.jwt, body, tc.declared, tc.contentType))
			assert.Equal(t, tc.want, status, raw)
			assert.Contains(t, raw, tc.detail)
			assert.Zero(t, body.reads, "no byte of the body was read")
		})
	}
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodGet, "/api/admin/bundles/ops/concepts/spec", f.admin, "").status, "nothing was stored")
}

// objOf is a JSON answer's object.
func objOf(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &m), raw)
	return m
}

// detailOf is an error answer's detail, as a client reads it.
func detailOf(raw string) string {
	var e struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal([]byte(raw), &e)
	return e.Detail
}

// noReaderOf is what the service names as a Document's reader when none read the text.
func noReaderOf(t *testing.T) string {
	t.Helper()
	require.NotEmpty(t, service.NoReader)
	return service.NoReader
}

// read mints a token of the read scope alone.
func (f fileFix) read(t *testing.T) string {
	t.Helper()
	plaintext, _, err := f.svc.Tokens().CreateToken(t.Context(), nameTest, "files-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	return plaintext
}

// TestPutFileRefusedWhole: the bytes themselves refuse the write — over the bound as they stream, short of
// their length, of a format no reader takes, or under a reader that ran past its time — and nothing is stored.
func TestPutFileRefusedWhole(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, detail string
		cfg                       service.Config
		body                      string
		declared                  int64
		want                      int
	}{
		{name: "a stream over the bound, counted", body: strings.Repeat("a", fileBound+1), declared: -1, want: http.StatusRequestEntityTooLarge, detail: "the bound is 1024"},
		{name: "a short stream", body: "0123456789", declared: 100, contentType: "text/plain", want: http.StatusBadRequest, detail: "ended before the length it declared"},
		{name: "a format no reader takes, named", body: "Rar!\x1a\x07\x00 rest", declared: -1, want: http.StatusUnsupportedMediaType, detail: `no reader takes the format "rar"`},
		{name: "a reader past its time bound", body: string(pdfBytes), declared: -1, contentType: "application/pdf", want: http.StatusUnprocessableEntity,
			detail: "the PDF reader ran past its time bound", cfg: service.Config{TextPDFCommand: []string{"sleep", "10"}, PDFTimeout: 200 * time.Millisecond}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFileFix(t, &tc.cfg)
			status, _, raw := serve(f.h, fileRequest(http.MethodPut, V1Prefix+"/bundles/ops/files/spec.pdf", f.write, strings.NewReader(tc.body), tc.declared, tc.contentType))
			assert.Equal(t, tc.want, status, raw)
			assert.Contains(t, detailOf(raw), tc.detail)
			assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodGet, "/api/admin/bundles/ops/concepts/spec", f.admin, "").status, "nothing was stored")
		})
	}
}

// TestPutFileStores: a file is stored as written — a PDF named .txt is a PDF to the bytes —, its text is a
// Document with the source's hash and its reader, and the source comes back by its hash under its type. With
// no PDF reader set the text is not read, and the answer says so; with a command of the test's own it is.
func TestPutFileStores(t *testing.T) {
	sum := sha256.Sum256(pdfBytes)
	hash := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		name, path, contentType, reader string
		cfg                             service.Config
		characters                      int
		by                              string
	}{
		{name: "a PDF named .txt, no reader set", path: "spec.txt", contentType: "text/plain", by: noReaderOf(t), reader: "no text was read: no PDF reader is set — CAPSA_TEXT_PDF_COMMAND"},
		// cat gives the PDF's bytes back: a letter outside ASCII is a character each.
		{name: "a PDF by a command of the test's own", path: "spec.pdf", contentType: "application/pdf", reader: "pdf", by: "pdf", characters: utf8.RuneCount(pdfBytes),
			cfg: service.Config{TextPDFCommand: []string{"cat"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFileFix(t, &tc.cfg)
			status, _, raw := serve(f.h, fileRequest(http.MethodPut, V1Prefix+"/bundles/ops/files/"+tc.path, f.write, strings.NewReader(string(pdfBytes)), int64(len(pdfBytes)), tc.contentType))
			require.Equal(t, http.StatusCreated, status, raw)
			answer := objOf(t, raw)
			assert.Equal(t, "spec", answer["path"])
			assert.Equal(t, hash, answer["sha256"])
			assert.EqualValues(t, len(pdfBytes), answer["bytes"])
			text, _ := answer["text"].(map[string]any)
			assert.Equal(t, tc.reader, text["reader"])
			assert.EqualValues(t, tc.characters, text["characters"])
			assert.GreaterOrEqual(t, answer["chunks"], float64(1), "the text is chunked as any concept's")

			c := call(t, f.h, http.MethodGet, "/api/admin/bundles/ops/concepts/spec", f.admin, "")
			require.Equal(t, http.StatusOK, c.status, c.raw)
			assert.Contains(t, c.raw, "type: Document")
			assert.Contains(t, c.raw, "x-capsa-source-sha256: "+hash)
			assert.Contains(t, c.raw, "x-capsa-source-reader: "+tc.by)

			got, head, raw := serve(f.h, fileRequest(http.MethodGet, V1Prefix+"/bundles/ops/files/"+hash, f.write, nil, 0, ""))
			assert.Equal(t, http.StatusOK, got, raw)
			assert.Equal(t, string(pdfBytes), raw, "the bytes as they were written")
			assert.Equal(t, tc.contentType, head.Get("Content-Type"))
		})
	}
}

// The door answers a session of the console as it answers a bearer: a member with write on the base stores a file
// and reads its source back; a bundle outside the member's bases is as unknown, before a byte is read.
func TestTheDoorOfAFileAnswersASession(t *testing.T) {
	f := newFileFix(t, &service.Config{})
	require.Equal(t, http.StatusCreated, call(t, f.h, http.MethodPost, "/api/admin/bundles", f.admin, `{"slug":"beta","title":"beta"}`).status)
	_, err := f.svc.Console().AddUserAs(t.Context(), "cli", "worker", alicePassword, service.RoleUser, []string{"ops"})
	require.NoError(t, err)
	cookie := signIn(t, f.h, "worker", "127.0.0.2:4000")
	as := func(method, path string, body io.Reader, declared int64) (int, http.Header, string) {
		r := fileRequest(method, path, "", body, declared, "text/plain")
		r.RemoteAddr, r.Host = "127.0.0.1:4000", "127.0.0.1:8116"
		r.Header.Set(headerSecFetchSite, "same-origin")
		return serve(f.h, carrying(r, cookie))
	}
	const content = "# Run book\n\nRestart the worker first.\n"

	status, _, raw := as(http.MethodPut, "/api/admin/bundles/ops/files/run.txt", strings.NewReader(content), int64(len(content)))
	require.Equal(t, http.StatusCreated, status, raw)
	sum := objOf(t, raw)["sha256"].(string)

	status, head, back := as(http.MethodGet, "/api/admin/bundles/ops/files/"+sum, nil, -1)
	require.Equal(t, http.StatusOK, status, back)
	assert.Equal(t, content, back, "the source as it was written")
	assert.Equal(t, "text/plain", head.Get("Content-Type"))

	foreign := &countedBody{data: strings.NewReader(content)}
	status, _, raw = as(http.MethodPut, "/api/admin/bundles/beta/files/run.txt", foreign, int64(len(content)))
	assert.Equal(t, http.StatusNotFound, status, "a bundle outside the member's bases: %s", raw)
	assert.Zero(t, foreign.reads, "no byte of the body was read")
	assert.Equal(t, http.StatusNotFound, call(t, f.h, http.MethodGet, "/api/admin/bundles/beta/concepts/run", f.admin, "").status, "nothing was stored there")
}

// picture is a plain picture a pixel high, as an encoder of the standard library writes it: the bytes, no
// fixture. A blob stands by its hash and under the type of its first write, so a type the table declares
// over a PNG's bytes gets bytes of their own — another width.
func picture(width int, encode func(io.Writer, image.Image) error) []byte {
	var buf bytes.Buffer
	if err := encode(&buf, image.NewRGBA(image.Rect(0, 0, width, 1))); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

var (
	pngOne   = picture(1, png.Encode)
	pngTwo   = picture(2, png.Encode)
	pngThree = picture(3, png.Encode)
	jpegOne  = picture(1, func(w io.Writer, m image.Image) error { return jpeg.Encode(w, m, nil) })
	gifOne   = picture(1, func(w io.Writer, m image.Image) error { return gif.Encode(w, m, nil) })
)

// attach is the disposition of a source the browser saves, named by the hash — the only name of the bytes
// capsa owns.
func attach(sum string) string {
	return `attachment; filename="` + sum + `"`
}

// TestGetFileDisposition: the answer of a stored source is inline by an allow-list alone — the console's
// own: a PDF, a PNG, a JPEG, a GIF, a WebP, a plain text — and every other type is an attachment under the
// hash's name: an HTML, an SVG, an XML, a type whose subtype ends in +xml over an XHTML's bytes, which a
// browser reads as XML and would run the scripts of, and a picture of a type the list does not name. A type
// is the client's claim while its bytes are new, and the door answers under it: the WebP's and the BMP's
// bytes are a PNG's, which the standard library has an encoder of and the picture's reader takes. With
// nosniff on the answer and the body and the type as they were; a refusal of the door carries neither
// header. Both doors, the console's session among them.
func TestGetFileDisposition(t *testing.T) {
	f := newFileFix(t, &service.Config{})
	_, err := f.svc.Console().AddUserAs(t.Context(), "cli", "worker", alicePassword, service.RoleUser, []string{"ops"})
	require.NoError(t, err)
	cookie := signIn(t, f.h, "worker", "127.0.0.2:4000")
	asSession := func(r *http.Request) *http.Request {
		r.RemoteAddr, r.Host = "127.0.0.1:4000", "127.0.0.1:8116"
		r.Header.Set(headerSecFetchSite, "same-origin")
		return carrying(r, cookie)
	}
	inline := func(string) string { return "inline" }
	for _, tc := range []struct {
		name, path, contentType string
		body                    []byte
		want                    func(sum string) string
	}{
		{name: "an html source", path: "page.html", contentType: "text/html",
			body: []byte("<!doctype html><html><body><script>document.title='x'</script></body></html>"), want: attach},
		{name: "an svg source", path: "pic.svg", contentType: "image/svg+xml",
			body: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><text>hi</text></svg>`), want: attach},
		{name: "an xhtml source under a type that ends in +xml", path: "x-page.html", contentType: "image/x-test+xml",
			body: []byte(`<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>Note</title></head><body><script>document.title='x'</script><p>plain words</p></body></html>`),
			want: attach},
		{name: "an xml source", path: "doc.xml", contentType: "text/xml",
			body: []byte(`<?xml version="1.0"?><note>plain</note>`), want: attach},
		{name: "an octet-stream source", path: "raw.bin", contentType: "application/octet-stream",
			body: []byte("words the store holds"), want: attach},
		{name: "a pdf source", path: "spec.pdf", contentType: "application/pdf", body: pdfBytes, want: inline},
		{name: "a png source", path: "pix.png", contentType: "image/png", body: pngOne, want: inline},
		{name: "a picture of a type the list does not name", path: "pix.bmp", contentType: "image/bmp", body: pngTwo, want: attach},
		{name: "a jpeg source", path: "pix.jpg", contentType: "image/jpeg", body: jpegOne, want: inline},
		{name: "a gif source", path: "pix.gif", contentType: "image/gif", body: gifOne, want: inline},
		{name: "a webp source", path: "pix.webp", contentType: "image/webp", body: pngThree, want: inline},
		{name: "a text source", path: "run.txt", contentType: "text/plain",
			body: []byte("# Run book\n\nRestart the worker first.\n"), want: inline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The source goes in by the agent's door: one file, the whole body, its type in Content-Type.
			status, _, raw := serve(f.h, fileRequest(http.MethodPut, V1Prefix+"/bundles/ops/files/"+tc.path, f.write,
				bytes.NewReader(tc.body), int64(len(tc.body)), tc.contentType))
			require.Equal(t, http.StatusCreated, status, raw)
			sum := objOf(t, raw)["sha256"].(string)
			for _, door := range []struct {
				name, prefix, token string
				wrap                func(*http.Request) *http.Request
			}{
				{name: "v1, a bearer", prefix: V1Prefix, token: f.write},
				{name: "admin, a bearer", prefix: "/api/admin", token: f.admin},
				{name: "admin, the console's session", prefix: "/api/admin", wrap: asSession},
			} {
				t.Run(door.name, func(t *testing.T) {
					r := fileRequest(http.MethodGet, door.prefix+"/bundles/ops/files/"+sum, door.token, nil, -1, "")
					if door.wrap != nil {
						r = door.wrap(r)
					}
					got, head, body := serve(f.h, r)
					require.Equal(t, http.StatusOK, got, body)
					assert.Equal(t, string(tc.body), body, "the bytes as they were written, whole")
					assert.Equal(t, tc.contentType, head.Get("Content-Type"), "the type as it came")
					assert.Equal(t, "nosniff", head.Get("X-Content-Type-Options"))
					assert.Equal(t, tc.want(sum), head.Get("Content-Disposition"))
				})
			}
		})
	}
	// A refusal is answered before a header is set: neither stands on it.
	for _, tc := range []struct {
		name, hash string
		want       int
	}{
		{name: "a hash that is not one", hash: "nothex", want: http.StatusBadRequest},
		{name: "a source the store does not hold", hash: strings.Repeat("ab", 32), want: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, head, raw := serve(f.h, fileRequest(http.MethodGet, V1Prefix+"/bundles/ops/files/"+tc.hash, f.write, nil, -1, ""))
			assert.Equal(t, tc.want, status, raw)
			assert.Empty(t, head.Get("Content-Disposition"))
			assert.Empty(t, head.Get("X-Content-Type-Options"))
		})
	}
}

// TestGetFileAnswersTheFourHeaders: a stored source's answer carries the four headers the two doors that
// serve bytes set through one function — its type as it came, nosniff, the disposition by the type, and the
// door of a source's policy, `sandbox; default-src 'none'`: a stored page executes nothing in the origin
// of the console. The policy is the door's, not the type's: it stands on a PDF shown inline as on an HTML
// saved. Both doors, a bearer on each.
func TestGetFileAnswersTheFourHeaders(t *testing.T) {
	f := newFileFix(t, &service.Config{})
	for _, tc := range []struct {
		name, path, contentType string
		body                    []byte
		disposition             func(sum string) string
	}{
		{name: "a stored page, saved", path: "page.html", contentType: "text/html",
			body: []byte("<!doctype html><html><body><script>document.title='x'</script></body></html>"), disposition: attach},
		{name: "a pdf, shown inline", path: "spec.pdf", contentType: "application/pdf", body: pdfBytes,
			disposition: func(string) string { return "inline" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, raw := serve(f.h, fileRequest(http.MethodPut, V1Prefix+"/bundles/ops/files/"+tc.path, f.write,
				bytes.NewReader(tc.body), int64(len(tc.body)), tc.contentType))
			require.Equal(t, http.StatusCreated, status, raw)
			sum := objOf(t, raw)["sha256"].(string)
			for _, door := range []struct {
				name, prefix, token string
			}{
				{name: "v1", prefix: V1Prefix, token: f.write},
				{name: "admin", prefix: "/api/admin", token: f.admin},
			} {
				t.Run(door.name, func(t *testing.T) {
					got, head, body := serve(f.h, fileRequest(http.MethodGet, door.prefix+"/bundles/ops/files/"+sum, door.token, nil, -1, ""))
					require.Equal(t, http.StatusOK, got, body)
					assert.Equal(t, string(tc.body), body, "the bytes as they were written, whole")
					assert.Equal(t, tc.contentType, head.Get("Content-Type"), "the type as it came")
					assert.Equal(t, "nosniff", head.Get("X-Content-Type-Options"))
					assert.Equal(t, tc.disposition(sum), head.Get("Content-Disposition"))
					assert.Equal(t, "sandbox; default-src 'none'", head.Get("Content-Security-Policy"),
						"a stored page executes nothing in the origin of the console")
				})
			}
		})
	}
}
