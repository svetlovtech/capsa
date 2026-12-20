package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	jwt, _, err := svc.CreateToken(t.Context(), nameTest, "writer", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	tok, err := svc.Authenticate(t.Context(), jwt)
	require.NoError(t, err)
	content := []byte("The harbour lights are on from the first of November.\n")
	sum := sha256.Sum256(content)

	// No store set: refused by name, and nothing is written.
	ct, body := uploadBody(t, "harbour.txt", "text/plain", content)
	r := postFile(t, mux, jwt, nameTest, ct, body, "")
	assert.Equal(t, http.StatusServiceUnavailable, r.status, r.raw)
	assert.Contains(t, r.raw, "CAPSA_FILES_DIR")
	_, err = svc.GetConcept(t.Context(), tok, nameTest, "harbour")
	assert.ErrorIs(t, err, store.ErrNotFound)

	svc.SetFileDir(t.TempDir())
	ct, body = uploadBody(t, "harbour.txt", "text/plain", content)
	r = postFile(t, mux, jwt, nameTest, ct, body, "The harbour")
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	assert.Contains(t, r.raw, `"path":"harbour"`)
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
	assert.ErrorIs(t, err, store.ErrNotFound)

	// Over the bound, the envelope with the bytes: 413, and nothing is stored.
	small := service.New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{FileMaxBytes: 8})
	small.SetFileDir(t.TempDir())
	h := NewHandler(small)
	smallMux := http.NewServeMux()
	h.Register(smallMux)
	ct, body = uploadBody(t, "big.txt", "text/plain", bytes.Repeat([]byte("a"), 64))
	r = postFile(t, smallMux, jwt, nameTest, ct, body, "")
	assert.Equal(t, http.StatusRequestEntityTooLarge, r.status, r.raw)
	_, err = svc.GetConcept(t.Context(), tok, nameTest, "big")
	assert.ErrorIs(t, err, store.ErrNotFound)
}
