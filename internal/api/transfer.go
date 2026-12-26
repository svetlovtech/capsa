package api

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// A bundle is carried through the HTTP API as a tar archive in gzip — the standard library's tar and gzip,
// and nothing else. An import unpacks its body into a private temporary directory and runs the import a
// directory on the server's disk gets, under the token's name; an export streams the archive out of the rows
// an export into a directory writes. So a remote import is a local one, and the bytes are the export's.

// The bounds of an import over HTTP: constants of the package and of the document.
const (
	// maxImportBytes is the most an import takes: the body as it came, and what it unpacks to.
	maxImportBytes = 256 << 20
	// maxImportFiles is the most regular files an archive holds.
	maxImportFiles = 100_000
	// maxImportName is the most bytes a name in the archive takes.
	maxImportName = 1024
)

const (
	// mimeGzip is the body of an import and the answer of an export: a tar archive in gzip.
	mimeGzip = "application/gzip"
	// exportMeta is the archive's first entry: the export's cursors and what it removed.
	exportMeta = ".capsa/export.json"
	// dotSlash is what tar -C dir . writes before every entry's name.
	dotSlash = "./"
	// exportMode is every entry's mode; its time is zero.
	exportMode = 0o644
)

// The query of an import is the command's flags; since is an export's.
const (
	keyPrune        = "prune"
	keyWrap         = "wrap"
	keyYes          = "yes"
	keyAllowSecrets = "allow-secrets"
	keyExclude      = "exclude"
	keySince        = "since"
)

// importBodyDoc is what the document says of an import's body: the archive and its bounds.
const importBodyDoc = "A tar archive in gzip of the bundle directory, as capsa export writes it: regular files alone, each under its name " +
	"relative to the root with / — no empty part, no . or .., no leading slash, at most 1,024 bytes — a leading ./ is taken off; a directory entry may be listed and " +
	"is ignored, an entry of any other type is 400 and nothing is stored. At most 256 MiB as it came and 256 MiB unpacked, at most " +
	"100,000 files; over a bound is 413 and nothing is stored. Unpacked under the server's temporary directory for the length of the " +
	"request and removed at its end."

// exportBodyDoc is what the document says of an export's answer.
const exportBodyDoc = "A tar archive in gzip: .capsa/export.json first — since, the cursor asked; cursor, the head of the change feed " +
	"when it was read, where the next export starts; whole, whether the feed showed a change of the whole bundle; removed, the paths of " +
	"the concepts a delete took away — then each concept's <path>.md exactly as capsa export writes it and index.md, in path order, " +
	"and after a Document's file its source under files/<sha256>, once a hash — as large as its files. The vectors sidecar is not carried. A bundle where a concept " +
	"stands under files/<sha256>/ while a Document's source goes to files/<sha256> is refused — 409, before the archive's first byte: one path cannot be a file and a directory."

// importBundle stores the archive in the body as the bundle's import, the query being the command's flags.
// The body is unpacked into a private temporary directory and the import runs there unchanged: the lint and
// its gate, the prune and its yes, the lease rule and the audit row are a local import's. The directory is
// gone on every end. A prune refused above the line is 200: the files are stored, and the stats say what
// would go.
func (h *Handler) importBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	opts := importOptions(r.URL.Query())
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != mimeGzip {
		httpx.WriteError(w, http.StatusUnsupportedMediaType, "the body must be "+mimeGzip+": a tar archive of the bundle directory")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes)
	stats, err := withImportDir(r.Context(), os.TempDir(), func(ctx context.Context, dir string) (*service.ImportStats, error) {
		// The scan reads the exclude patterns before it opens the root: one it cannot read is refused here,
		// before the body is unpacked.
		if _, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: opts.Exclude}); err != nil {
			return nil, &httpx.StatusError{Code: http.StatusBadRequest, Message: err.Error()}
		}
		if err := unpackArchive(r.Body, dir); err != nil {
			return nil, err
		}
		return h.svc.ImportBundleWith(ctx, adminActor(r), dir, slug, opts)
	})
	if err != nil && !errors.Is(err, service.ErrPruneNeedsYes) {
		respond(w, nil, err)
		return
	}
	// Nothing was sent here: the server's worker embeds the chunks, and the object names where they will go.
	httpx.WriteJSON(w, http.StatusOK, importAnswer{ImportStats: *stats, Embeddings: h.svc.EmbeddingsOf(nil, stats.Pending)})
}

// importAnswer is an import's answer over HTTP: the import's counts, and `embeddings` — where the chunks' text
// goes. The worker embeds them, so `sent` and `failed` stand at zero: the object names the endpoint and the model
// the worker will ask, or that none is set, and how many chunks wait — and, in `fallback`, the fallback's host
// where the worker has had it answer in this server.
type importAnswer struct {
	service.ImportStats
	Embeddings service.EmbeddingsReport `json:"embeddings"`
}

// importOptions reads an import's query: the command's flags. A boolean is true as true or 1, false
// otherwise, as the door's routes read one; exclude repeats.
func importOptions(q url.Values) service.ImportOptions {
	return service.ImportOptions{
		Prune: queryFlag(q, keyPrune), Wrap: queryFlag(q, keyWrap), Yes: queryFlag(q, keyYes),
		AllowSecrets: queryFlag(q, keyAllowSecrets), Exclude: q[keyExclude], HideDir: true,
	}
}

// querySince reads since — the cursor of an earlier export — absent for a whole one. Anything but a whole
// number of 0 or more is 400.
func querySince(q url.Values) (*int64, error) {
	if !q.Has(keySince) {
		return nil, nil
	}
	n, err := strconv.ParseInt(q.Get(keySince), 10, 64)
	if err != nil || n < 0 {
		return nil, &httpx.StatusError{Code: http.StatusBadRequest, Message: "since is the cursor of an earlier export: a whole number, 0 or more"}
	}
	return &n, nil
}

// queryFlag reads a boolean of the query: true as true or 1, false otherwise.
func queryFlag(q url.Values, key string) bool {
	v := q.Get(key)
	return v == "true" || v == "1"
}

// withImportDir runs an import in a private temporary directory under tmp — made by the server's own user,
// mode 0700 — and takes the directory away on every end: a refusal, an error, a panic. An error of the run
// answers with the directory's name out of its text.
func withImportDir(ctx context.Context, tmp string, run func(ctx context.Context, dir string) (*service.ImportStats, error)) (*service.ImportStats, error) {
	dir, err := os.MkdirTemp(tmp, "capsa-import-")
	if err != nil {
		return nil, fmt.Errorf("import bundle: make the temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	stats, err := run(ctx, dir)
	if err != nil {
		return stats, &unnamedDirError{dir: dir, err: err}
	}
	return stats, nil
}

// unnamedDirError is an error of an import over HTTP with the temporary directory's name out of its text: the
// directory is the server's own and is gone when the request ends. The error it stands for is kept whole.
type unnamedDirError struct {
	dir string
	err error
}

func (e *unnamedDirError) Error() string {
	return strings.ReplaceAll(e.err.Error(), e.dir, "<temporary directory>")
}

func (e *unnamedDirError) Unwrap() error { return e.err }

// errArchive is an archive the import refuses: 400, and nothing is stored. what is the standard library's
// own text or this package's — never an entry's name.
func errArchive(what string) error {
	return &httpx.StatusError{Code: http.StatusBadRequest, Message: "the archive is refused: " + what}
}

// errImportBound is a bound of the import gone over: 413, and nothing is stored.
func errImportBound(what string) error {
	return &httpx.StatusError{Code: http.StatusRequestEntityTooLarge, Message: "the import is over a bound: " + what}
}

// unpackArchive unpacks the tar archive in gzip into dir: regular files alone, each written through the root
// of dir under its name — plainName's — 0600. A directory entry is skipped. Any other entry, a name that is not a
// plain relative path, an archive that is not one and a bound gone over end the unpack with its error: the
// directory goes with what was unpacked into it, and nothing is stored.
func unpackArchive(body io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("import bundle: open the temporary directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	zr, err := gzip.NewReader(body)
	if err != nil {
		return readerError(err)
	}
	var (
		tr    = tar.NewReader(zr)
		files int
		total int64
	)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return readerError(err)
		}
		if hdr.Typeflag == tar.TypeDir {
			continue // listed and ignored: a file's name makes its directories
		}
		if err := checkEntry(hdr, files, total); err != nil {
			return err
		}
		name, _ := plainName(hdr.Name)
		if err := writeArchived(root, name, tr); err != nil {
			return err
		}
		files++
		total += hdr.Size
	}
}

// checkEntry says whether an entry may be written: a regular file under a plain name, within the bounds.
// A name over its bound is a bound gone over — 413 — as the count of files and the size are.
func checkEntry(hdr *tar.Header, files int, total int64) error {
	_, plain := plainName(hdr.Name)
	switch {
	case hdr.Typeflag != tar.TypeReg:
		return errArchive("an entry that is not a regular file or a directory")
	case len(hdr.Name) > maxImportName:
		return errImportBound("a name over " + strconv.Itoa(maxImportName) + " bytes")
	case !plain:
		return errArchive("a name that is not a plain relative path")
	case files == maxImportFiles:
		return errImportBound(strconv.Itoa(maxImportFiles) + " files")
	case hdr.Size > maxImportBytes-total:
		return errImportBound("more than " + strconv.Itoa(maxImportBytes>>20) + " MiB unpacked")
	}
	return nil
}

// plainName is the name an entry is written under when it is a plain relative path under the archive's
// root — / between its parts, no empty part, no . or .., and no leading slash — and false otherwise. A
// leading ./ is not part of the name: tar -C dir . writes it before every entry. The name as it came is
// what checkEntry measures against its bound.
func plainName(name string) (string, bool) {
	name = strings.TrimPrefix(name, dotSlash)
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "/") ||
		strings.HasPrefix(name, "../") || path.Clean(name) != name {
		return "", false
	}
	return name, true
}

// readerError is what a reader of the archive answered: the body over its bound is 413; the rest — a body
// that is not gzip, not a tar archive, or one that ends early — 400.
func readerError(err error) error {
	if _, over := errors.AsType[*http.MaxBytesError](err); over {
		return errImportBound("the body is over " + strconv.Itoa(maxImportBytes>>20) + " MiB")
	}
	return errArchive(err.Error())
}

// writeArchived writes one regular file of the archive through the root, 0600, through the directories its
// name needs. A copy that fails on the archive's side ends the import: the entry was shorter than it said.
func writeArchived(root *os.Root, name string, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return writeError(err)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return writeError(err)
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return readerError(err)
	}
	return writeError(f.Close())
}

// writeError is the status of a failed write of an entry: the archive's fault when a file is named twice or
// lies under a path another entry made a file; the server's otherwise.
func writeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.ENOTDIR) {
		return errArchive("a file is named twice, or lies under one that is a file")
	}
	return fmt.Errorf("import bundle: write a file of the archive: %w", err)
}

// exportBundle streams the bundle as a tar archive in gzip — every concept and index.md, or with since what
// an export in step with the change feed writes. No file is written and none is made: the rows are walked
// once, each handed to the archive as it is read. The first entry names the cursor of the next export.
func (h *Handler) exportBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	// The door's read stays: ExportBundleTo takes no token — the CLI's export shares it — so on this route the
	// restriction is asked here, and before the cursor is read: an unknown base answers 404 whatever the
	// cursor says.
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	since, err := querySince(r.URL.Query())
	if err != nil {
		respond(w, nil, err)
		return
	}
	a := &archiveSink{w: w, slug: slug}
	err = h.svc.ExportBundleTo(r.Context(), slug, since, a)
	if err == nil {
		err = a.close()
	}
	if err == nil {
		return
	}
	if !a.begun {
		respond(w, nil, err)
		return
	}
	// The answer has begun: there is no status to give now, and an archive that ends early must not read as
	// a whole one — the connection ends with it.
	slog.Warn("capsa: an export over HTTP was cut", "bundle", slug, "error", err)
	panic(http.ErrAbortHandler)
}

// archiveSink is the export's ExportSink over a response: Begin answers the headers and writes the first
// entry, .capsa/export.json; Put writes one entry — mode 0644, no time — as it comes.
type archiveSink struct {
	w     http.ResponseWriter
	slug  string
	zw    *gzip.Writer
	tw    *tar.Writer
	begun bool
}

func (a *archiveSink) Begin(h service.ExportHead) error {
	data, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("export bundle: the export's entry: %w", err)
	}
	a.w.Header().Set("Content-Type", mimeGzip)
	a.w.Header().Set("Content-Disposition", `attachment; filename="`+a.slug+`.tar.gz"`)
	a.begun = true
	a.zw = gzip.NewWriter(a.w)
	a.tw = tar.NewWriter(a.zw)
	return a.Put(exportMeta, data)
}

func (a *archiveSink) Put(name string, data []byte) error {
	if err := a.tw.WriteHeader(&tar.Header{Name: name, Mode: exportMode, Size: int64(len(data))}); err != nil {
		return archiveWrite(err)
	}
	if _, err := a.tw.Write(data); err != nil {
		return archiveWrite(err)
	}
	return nil
}

// PutFile writes one entry from a stream — a Document's source, as large as a file: the header says its
// size, and the bytes are copied as they come, held whole by nobody.
func (a *archiveSink) PutFile(name string, size int64, r io.Reader) error {
	if err := a.tw.WriteHeader(&tar.Header{Name: name, Mode: exportMode, Size: size}); err != nil {
		return archiveWrite(err)
	}
	if _, err := io.Copy(a.tw, r); err != nil {
		return archiveWrite(err)
	}
	return nil
}

// close ends the archive — its last blocks and the checksum of its gzip — and flushes what it held.
func (a *archiveSink) close() error {
	if err := a.tw.Close(); err != nil {
		return archiveWrite(err)
	}
	if err := a.zw.Close(); err != nil {
		return archiveWrite(err)
	}
	return nil
}

// archiveWrite is an error of the archive's writers: the standard library's text under the export's name.
func archiveWrite(err error) error {
	return fmt.Errorf("export bundle: write the archive: %w", err)
}
