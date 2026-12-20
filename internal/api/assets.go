package api

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A file goes into a bundle as an asset through one door: multipart, one part — the first that names a
// file — its bytes counted under the one bound as they flow, stored by their SHA-256 in the file store,
// their text a concept of the type Asset (service.PutAsset). The Document's door refuses multipart; this
// one takes nothing else. The read door — the facts and the bytes — is not built: the answer names the
// asset's row, and memory_get reads its concept.

// mimeMultipart is how the document names an upload's body: one part, the file.
const mimeMultipart = "multipart/form-data"

const assetBodyDoc = "multipart/form-data: the first part that names a file is the file — its filename the file's name under the bundle, its " +
	"Content-Type the media type (absent: application/octet-stream) — and the parts after it are not read. The whole body is under CAPSA_FILE_MAX_MB " +
	"(50 MiB by default), the envelope with the bytes: over it is 413, refused whole, and nothing stays in the store. X-Capsa-Title names the " +
	"asset's title; absent, the file's name is. The format is read from the bytes before a reader is chosen."

// postFile is the upload of a bundle's file as an asset. The bundle is asked before a byte is read — the
// token's restriction as on every write into a bundle —, then the shape: multipart alone. The body is
// under the one bound, read through http.MaxBytesReader: a body over it is refused whole, 413, and
// nothing stays in the store. No store set refuses the upload by name: the administrator's to set.
func (h *Handler) postFile(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mt, "multipart/") || params["boundary"] == "" {
		httpx.WriteError(w, http.StatusUnsupportedMediaType, mimeMultipart+" alone: one part, the file")
		return
	}
	limit := h.svc.FileMaxBytes()
	if r.ContentLength > limit {
		respond(w, nil, &store.BlobTooLargeError{Size: r.ContentLength, Max: limit})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	mr := multipart.NewReader(r.Body, params["boundary"])
	var part *multipart.Part
	for {
		part, err = mr.NextPart()
		if err != nil {
			respond(w, nil, assetError(err, limit))
			return
		}
		if part.FileName() != "" {
			break
		}
	}
	defer func() { _ = part.Close() }()
	a, err := h.svc.PutAsset(r.Context(), adminToken(r), slug, part.FileName(), r.Header.Get(headerTitle), part.Header.Get("Content-Type"), -1, part)
	if err != nil {
		respond(w, nil, assetError(err, limit))
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, a)
}

// assetError is what the door answers of an upload's refusal, in the status the contract names: over the
// bound 413 with the size and the limit — the body cut under the one bound; a body that is not a whole
// multipart, or names no file, 400; no store set 503, naming the setting. The rest is a file door's:
// a reader that failed 422, and the unknown keep the status respond gives them.
func assetError(err error, limit int64) error {
	if _, cut := errors.AsType[*http.MaxBytesError](err); cut {
		return &store.BlobTooLargeError{Size: limit + 1, Max: limit}
	}
	if errors.Is(err, filestore.ErrNoStore) {
		return &httpx.StatusError{Code: http.StatusServiceUnavailable, Message: err.Error()}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &httpx.StatusError{Code: http.StatusBadRequest, Message: "the body is not a whole multipart naming a file; nothing was stored"}
	}
	if errors.Is(err, service.ErrInvalidPath) {
		return &httpx.StatusError{Code: http.StatusBadRequest, Message: err.Error()}
	}
	return fileError(err, 0)
}
