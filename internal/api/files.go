package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A file goes into a bundle through one door: its bytes as the whole body of a PUT, stored as written under
// their SHA-256, their text read without a model and stored as a Document (service.PutFile); the source
// comes back by its hash. Nothing is parsed and nothing is multipart: one file has one bound to count, and
// the bytes — not the name — say which reader takes them.

const (
	// headerTitle carries a file's title; absent, the file's name is the Document's.
	headerTitle = "X-Capsa-Title"
	// mimeOctetStream is how the document names a file's bytes: whichever the blob's own type is.
	mimeOctetStream = "application/octet-stream"
)

const fileBodyDoc = "The file's bytes as they are: one file, the whole body — never multipart, which is 415. The format is read from the bytes' " +
	"first eight bytes before a reader is chosen; Content-Type and the name only choose between two readers the bytes leave open, and a " +
	"PDF named .txt is read as a PDF. The size from Content-Length, and without it counted as the bytes stream. At most CAPSA_FILE_MAX_MB " +
	"(50 MiB by default): over it by Content-Length is 413 before a byte is read, and a stream is cut at nothing — over it is refused whole. " +
	"A stream that ends before the length it declared is 400, and nothing is stored."

const fileAnswerDoc = "The stored file's bytes as they were written, under the type it came with; Content-Length is its size. " +
	"X-Content-Type-Options: nosniff stands on the answer, and Content-Disposition goes by the type: inline for " +
	"application/pdf, image/png, image/jpeg, image/gif, image/webp and text/plain alone — a PDF, a PNG, a JPEG, a GIF, " +
	"a WebP and a plain text, the console's own list of the types a browser may be handed to show; attachment, named by " +
	"the sha256, for every other type — an HTML, an SVG, any type whose subtype ends in +xml, and a picture of a type " +
	"the list does not name, a BMP, an AVIF or a TIFF — so a browser navigated to such a source saves it and runs none " +
	"of it under capsa's origin. Content-Security-Policy: sandbox; default-src 'none' stands on the answer too: a stored " +
	"page executes nothing in the origin of the console, whatever its type or its disposition. " +
	"The body and the type are as they were."

// putFile stores the file in the body as written and its text as a Document. The bundle is asked before a
// byte is read — the token's restriction as on every write into a bundle —, then the shape: multipart is
// refused as a shape with its type named. A length declared over the bound is refused before a byte is read,
// 413 with the size and the limit; a stream that declared none is counted under http.MaxBytesReader.
func (h *Handler) putFile(w http.ResponseWriter, r *http.Request) {
	slug, name := r.PathValue("slug"), strings.TrimPrefix(r.PathValue("path"), "/")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && strings.HasPrefix(mt, "multipart/") {
		httpx.WriteError(w, http.StatusUnsupportedMediaType, "one file as the whole body: "+mt+" is not taken")
		return
	}
	limit := h.svc.FileMaxBytes()
	if r.ContentLength > limit {
		respond(w, nil, &store.BlobTooLargeError{Size: r.ContentLength, Max: limit})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	file, err := h.svc.PutFile(r.Context(), adminToken(r), slug, name, r.Header.Get(headerTitle), r.Header.Get("Content-Type"), r.ContentLength, r.Body)
	if err != nil {
		respond(w, nil, fileError(err, limit))
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, file)
}

// getFile streams a stored file's bytes as they were written, by its SHA-256: the same rights to read as
// every read of the bundle. The answer carries nosniff, and its Content-Disposition is inline by an
// allow-list alone — the console's own: a PDF, a PNG, a JPEG, a GIF, a WebP, a plain text; every other type
// is an attachment named by the hash, so a browser navigated to the source saves it and runs none of it
// under capsa's origin — and under the answer's sandbox (fileHeaders) a browser executes nothing of a
// source it is shown. An error before the first byte is answered in its status; one after it ends the
// answer — a file cut short must not read as a whole one.
func (h *Handler) getFile(w http.ResponseWriter, r *http.Request) {
	slug, sum := r.PathValue("slug"), r.PathValue("sha256")
	// No read of the door before the service's: GetFile takes the token and asks the restriction itself
	// (visible), so the bundle is read once, there — an unknown base and a foreign one 404 alike.
	meta, rc, err := h.svc.GetFile(r.Context(), adminToken(r), slug, sum)
	if err != nil {
		respond(w, nil, fileError(err, 0))
		return
	}
	defer rc.Close()
	fileHeaders(w.Header(), meta.MediaType, sum, "sandbox; default-src 'none'")
	w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
	if _, err := io.Copy(w, rc); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// fileHeaders sets the four headers of an answer that serves a stored file's bytes, and the two doors that
// serve bytes answer through it alone — so none of the four stands on one answer and is missing from the
// other: the type as it was stored, nosniff, the disposition of fileDisposition, and the policy the door
// names. The door of a source passes a sandbox: a source is anybody's bytes, and under it a browser
// executes nothing of the page in the origin of the console, whatever the type or the disposition. The
// door of the assets passes the console's own policy.
func fileHeaders(h http.Header, mediaType, sum, policy string) {
	h.Set("Content-Type", mediaType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", fileDisposition(mediaType, sum))
	h.Set("Content-Security-Policy", policy)
}

// fileDisposition is the Content-Disposition of a stored source's answer. Inline is an allow-list's alone:
// a source is anybody's bytes, and a browser navigated to one it runs — HTML, XHTML, SVG — would run its
// scripts on the origin whose session cookie the admin API reads. The attachment's name is the hash: a
// name from the network is nobody's.
func fileDisposition(mediaType, sum string) string {
	if fileShown(mediaType) {
		return "inline"
	}
	return `attachment; filename="` + sum + `"`
}

// fileShown says whether a source's type is one a browser may be handed to show — the console's own list,
// SHOWN of its reader: a PDF, a PNG, a JPEG, a GIF, a WebP and a plain text, and no other. The parameter of
// a type is parsed away before the list is asked. The list is closed because a type is the client's claim
// and a browser believes it: an SVG and every type whose subtype ends in +xml are XML to a browser, which
// runs an XHTML's scripts on this origin, and a picture of a type the list does not name — a BMP, an AVIF,
// a TIFF — is nobody's to show. Every other type, and one that does not parse, is an attachment.
func fileShown(mediaType string) bool {
	mt, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return false
	}
	switch mt {
	case "application/pdf", "text/plain", "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// fileError is what the door answers of a file's refusal, in the status the contract names: over the bound
// 413 with the size and the limit; a stream short of its length, or bytes not what their hash names, 400;
// multipart and a format no reader takes 415, the format named; a reader that failed or answered past its
// bound 422, naming the reader. The rest keeps the status respond gives it.
func fileError(err error, limit int64) error {
	var over *store.BlobTooLargeError
	switch {
	case errors.As(err, &over):
		return err
	case errors.Is(err, service.ErrBlobHash), errors.Is(err, io.ErrUnexpectedEOF):
		return &httpx.StatusError{Code: http.StatusBadRequest, Message: "the stream ended before the length it declared, or gave other bytes than its hash names; nothing was stored"}
	case errors.Is(err, service.ErrBlobInvalid):
		return &httpx.StatusError{Code: http.StatusBadRequest, Message: err.Error()}
	case errors.Is(err, service.ErrUnsupportedFile):
		return &httpx.StatusError{Code: http.StatusUnsupportedMediaType, Message: err.Error()}
	case errors.Is(err, service.ErrFileReader):
		return &httpx.StatusError{Code: http.StatusUnprocessableEntity, Message: err.Error()}
	case limit > 0:
		if _, cut := errors.AsType[*http.MaxBytesError](err); cut {
			return &store.BlobTooLargeError{Size: limit + 1, Max: limit}
		}
	}
	return err
}
