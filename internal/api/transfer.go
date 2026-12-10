package api

// The import and the export of a whole bundle over /api/v1: a door for a script, and never an MCP tool —
// a tool of the catalog is offered to a model on every turn, and an import is not a thing to be picked
// on one. Neither route is in the console.

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// maxImportBody is the most an import's body may carry: a bundle of Markdown is megabytes, and the
// bound keeps one request from taking the host's memory. Over it the import answers 413.
const maxImportBody = 64 << 20

// errBody names a failure of a request's body, so that the route answers it as a body that is over the
// cap, cut or malformed, and never as a failure of the import.
var errBody = errors.New("the body could not be read")

// importBundle stores what the body carried as the import of a directory: a multipart form whose file's
// part is a file of the bundle, named by the part's name. The import is the CLI's with no option — the
// service's own rules, the audit under the token's name — and its counts are the answer. The bundle
// must exist: the route creates none.
func (h *Handler) importBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBody)
	st, err := h.svc.ImportRequest(r.Context(), adminActor(r), slug, importParts(r))
	respond(w, st, importAnswer(slug, err))
}

// importParts is the body of an import as the service takes it: a multipart form, one file's part at a
// time — only a file's part is taken, and its name is its path in the bundle. The body is decoded here
// and nothing of it is written here. A body that is not a multipart form, or one that ends in an error
// of the reader — an empty body, no boundary line, a file cut short — is errBody. The reader answers
// io.EOF itself at the closing boundary; errors.Is would take the wrapped io.EOF of a body that ended
// without it for a form that ended.
func importParts(r *http.Request) service.ImportParts {
	return func(yield func(path string, r io.Reader) error) error {
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != mimeForm || params["boundary"] == "" {
			return fmt.Errorf("%w: not a %s", errBody, mimeForm)
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return fmt.Errorf("%w: %w", errBody, err)
			}
			if p.FileName() == "" {
				continue // a field of the form, not a file
			}
			if err := yield(p.FormName(), bodyPart{p}); err != nil {
				return err
			}
		}
	}
}

// bodyPart is a file's part of the body as the import reads it: a failure of the stream is the body's.
type bodyPart struct{ io.Reader }

func (b bodyPart) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == nil {
		return n, nil
	}
	if errors.Is(err, io.EOF) {
		return n, io.EOF
	}
	return n, fmt.Errorf("%w: %w", errBody, err)
}

// importAnswer is the import's error as the route answers it: a body over the cap (413) or cut and
// malformed (422); a line that looks like a secret (422: the bundle, the count and the rule, never the
// file); any other as the service said it. No answer carries a file's content.
func importAnswer(slug string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errBody):
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return &httpx.StatusError{Code: http.StatusRequestEntityTooLarge, Message: httpx.ErrBodyTooLarge.Error()}
		}
		return &httpx.StatusError{Code: http.StatusUnprocessableEntity, Message: "invalid body: not a " + mimeForm + ", or cut before its end"}
	case errors.Is(err, service.ErrSecrets):
		findings := 0
		if se, ok := errors.AsType[*service.SecretsError](err); ok {
			findings = len(se.Findings)
		}
		return &httpx.StatusError{Code: http.StatusUnprocessableEntity,
			Message: fmt.Sprintf("import into %s: %d line(s) look like a secret (%s); nothing was stored", slug, findings, okf.RuleSecret)}
	}
	return err
}

// exportBundle answers a bundle's files as one archive (service.ExportArchive). An export that fails
// after its first byte has its status sent: the cut stream is what the client sees.
func (h *Handler) exportBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	aw := &archiveWriter{w: w, slug: slug}
	if _, err := h.svc.ExportArchive(r.Context(), adminToken(r), slug, aw); err != nil && !aw.began {
		respond(w, nil, err)
	}
}

// archiveWriter is an export's answer: the headers go with its first byte, so an export that fails
// before them still answers the error. The archive is named after the bundle.
type archiveWriter struct {
	w     http.ResponseWriter
	slug  string
	began bool
}

func (a *archiveWriter) Write(p []byte) (int, error) {
	if !a.began {
		a.began = true
		a.w.Header().Set("Content-Type", mimeGZIP)
		a.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.slug + ".tar.gz"}))
		a.w.WriteHeader(http.StatusOK)
	}
	n, err := a.w.Write(p)
	if err != nil {
		return n, fmt.Errorf("write the archive: %w", err)
	}
	return n, nil
}
