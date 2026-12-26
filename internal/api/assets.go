package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/adminui"
	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A file goes into a bundle as an asset through one door: multipart, one part — the first that names a
// file — its bytes counted under the one bound as they flow, stored by their SHA-256 in the file store,
// their text a concept of the type Asset (service.PutAsset). The Document's door refuses multipart; this
// one takes nothing else. An asset comes back by its concept's path through the read door below: the row of
// the assets, or its bytes.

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

const assetBytesDoc = "With content=1 the asset's bytes as the file store holds them, under the mime type the row names; Content-Length is " +
	"absent — the size is the row's. X-Content-Type-Options: nosniff stands on the answer, the console's own Content-Security-Policy, and " +
	"Content-Disposition goes by the rule of a Document's source: inline for a PDF, a PNG, a JPEG, a GIF, a WebP and a plain text alone, " +
	"an attachment named by the sha256 for every other type — an HTML and an SVG always. An asset of a connection whose bytes were never fetched is fetched from the source on " +
	"that ask — counted under the connection's bound and CAPSA_FILE_MAX_MB, stored by its hash, its sha256 written, the audit row file.fetch — and answered; a source that refuses is 503, a file it has no longer 404, a file over the bound 413. " +
	"A row with no hash otherwise, or a blob the store holds not, is 404 naming it; no file store set is 503 naming CAPSA_FILES_DIR."

// getAsset is the read of an asset by its concept's path: the row of the assets, or — with ?content=1 —
// its bytes, streamed from the file store under the row's hash: nothing of the request reaches a path. The
// bundle is asked first, the token's restriction as on every read: a foreign bundle is as unknown. The
// disposition is a Document's own (fileDisposition): a type a browser may be shown is inline, every other
// an attachment — HTML and SVG always. An error before the first byte is answered in its status; one
// after it ends the answer.
func (h *Handler) getAsset(w http.ResponseWriter, r *http.Request) {
	slug, path := r.PathValue("slug"), strings.TrimPrefix(r.PathValue("path"), "/")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	switch r.URL.Query().Get("content") {
	case "":
		a, err := h.svc.GetAsset(r.Context(), adminToken(r), slug, path)
		respond(w, a, assetReadError(err))
	case "1":
		a, rc, err := h.svc.OpenAsset(r.Context(), adminToken(r), slug, path)
		if err != nil {
			respond(w, nil, assetReadError(err))
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", a.MediaType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", adminui.CSP)
		w.Header().Set("Content-Disposition", fileDisposition(a.MediaType, a.SHA256))
		if _, err := io.Copy(w, rc); err != nil {
			panic(http.ErrAbortHandler)
		}
	default:
		httpx.WriteError(w, http.StatusBadRequest, "content: 1 alone names the bytes; absent, the asset's row")
	}
}

// assetListView is the listing's answer: a page of the base's assets, each beside its concept's path, and,
// where a page stands after this one, the cursor that continues it.
type assetListView struct {
	Assets     []store.AssetListed `json:"assets"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

// assetListCursor is the cursor as the route makes it: the store's row under a name of this route's own,
// bound to the base it was made for.
type assetListCursor struct {
	Slug string `json:"slug"`
	store.AssetListCursor
}

// listAssets lists a base's assets — the admin API's alone — the newest row first by the id: the page of the
// console's page of a base's files (docs/files.md §6). The bundle is asked first, the token's restriction as on
// every read: a foreign bundle is as unknown. A limit cuts the page (a hundred by default) and next_cursor
// continues it; a cursor of another base, one without the id of a row, or one this route did not make, is 400.
// The state is one of the five
// the table keeps — any other is 400 — and the connection a row's id. The rows alone: no byte of a file is read.
func (h *Handler) listAssets(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var c assetListCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		// The start of a listing needs no cursor; one given must be this base's own and carry the id of a row —
		// the route makes a cursor only where a page stands after one, so one without it was never made.
		decoded, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(decoded, &c) != nil || c.Slug != slug || c.ID < 1 {
			respond(w, nil, &httpx.StatusError{Code: http.StatusBadRequest, Message: "the cursor is not one this route made for this base; start again without it"})
			return
		}
	}
	state := r.URL.Query().Get("state")
	if state != "" && !store.KnownAssetState(state) {
		httpx.WriteError(w, http.StatusBadRequest, "state: one of pending, read, embedded, failed, gone; absent, every asset")
		return
	}
	var connectionID int64
	if connection := r.URL.Query().Get("connection"); connection != "" {
		id, err := strconv.ParseInt(connection, 10, 64)
		if err != nil || id < 1 {
			httpx.WriteError(w, http.StatusBadRequest, "connection: the id of a row; absent, every connection")
			return
		}
		connectionID = id
	}
	page, err := h.svc.ListAssets(r.Context(), adminToken(r), slug,
		store.AssetListQuery{State: state, ConnectionID: connectionID}, c.AssetListCursor, httpx.QueryInt(r, "limit", 0))
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := assetListView{Assets: page.Assets}
	if page.Next.ID > 0 {
		encoded, _ := json.Marshal(assetListCursor{Slug: slug, AssetListCursor: page.Next}) //nolint:errchkjson // a slug and a number
		view.NextCursor = base64.RawURLEncoding.EncodeToString(encoded)
	}
	respond(w, view, nil)
}

// assetReadError is what the read door answers of an asset's refusal: no store set 503, naming the setting.
// A path that is no asset — unknown, in the trash, a concept of another type — and bytes the store holds
// not are a service.ErrNotFound: 404, named, as respond gives it.
func assetReadError(err error) error {
	if errors.Is(err, filestore.ErrNoStore) {
		return &httpx.StatusError{Code: http.StatusServiceUnavailable, Message: err.Error()}
	}
	return err
}
