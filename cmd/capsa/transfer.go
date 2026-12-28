package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/service"
)

// The client of the HTTP API. With a server named — by the first source that names one, the process's
// environment before any file, else an env file (throughDoor) — and no database beside it that counts as a
// second door, `capsa import` and `capsa export` walk through the two operations of /api/v1 that carry a
// bundle: the same flags, the same document, the same exit codes and the same refusals as against a
// database. With no server named anywhere they open the database, as they always did. The archive is the
// route's — a tar archive in gzip of regular files under names relative to the root — read from the
// directory as the scan reads it, and written into the directory through an os.Root.

const (
	databaseEnv = "CAPSA_DATABASE_URL"
	// apiMIME is the body of an import and the answer of an export.
	apiMIME = "application/gzip"
	// apiExportMeta is the first entry of an export's archive: its cursors and what it removed.
	apiExportMeta = ".capsa/export.json"
	// apiIndex is the bundle's root index.md, as the archive carries it.
	apiIndex = "index.md"
	// maxEntry is the most bytes one entry of an export's archive takes: a concept's file is far smaller,
	// and a server that names more is not answered with the memory for it.
	maxEntry = 64 << 20
	// maxSource is the most bytes one source of an export's archive takes: a file's bound is the server's
	// administrator's, and a server that names more is not answered with the disk for it.
	maxSource = 1 << 30
	// maxDetail is the most bytes read of an answer's detail.
	maxDetail = 64 << 10
	// maxTail is the most read past the archive's end: the gzip's trailer and a tar record's padding, never a
	// stream that decompresses without end.
	maxTail = 10 << 10
	// serverIndexing is what an import's document says of who embeds the chunks left pending.
	serverIndexing = "server"
	// archiveMode is every entry's mode; its time is zero.
	archiveMode = 0o644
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

// remote is the client of a capsa server's HTTP API: the base address CAPSA_SERVER_URL names and the token
// that follows the server. The token is sent as the bearer and reaches no error: a server not reached names
// the setting alone.
type remote struct {
	base  string
	token string
}

// apiHeaderWait is how long the client of the API waits for a response's headers: the headers begin or the
// call fails. The reading of a body is not bounded by it — the import's archive is bounded by the API and an
// export's size is the bundle's — so a slow body is the server's to close.
const apiHeaderWait = 30 * time.Second

// apiClient is the shape of the one client the calls of the API go through: the default transport's own
// clone, waiting apiHeaderWait for the headers, and no redirect followed — a 3xx is the answer it is, for a
// redirect would carry the bearer and the request's body to the address the Location names, another host or
// plain http alike. The webhook's client refuses a redirect the same way
// (internal/service/webhook_pass.go). The clone is the client's: a setting changed on it is not seen by
// http.DefaultTransport.
func apiClient() *http.Client {
	t := &http.Transport{}
	if d, ok := http.DefaultTransport.(*http.Transport); ok {
		t = d.Clone()
	}
	t.ResponseHeaderTimeout = apiHeaderWait
	return &http.Client{Transport: t, CheckRedirect: noRedirect}
}

// apiHTTPClient is that client, built once for the process: `capsa import`, `capsa export` and `capsa
// watch` ask every request of it through remote.send.
var apiHTTPClient = apiClient()

// clientOf is the door of the server for a command that walks through it, as `capsa mcp` makes it: the door
// throughDoor read before any file, OneDoor the last check, and the token that follows the server — the
// environment's when the environment named it, else the file's.
func (c *cli) clientOf(plan door) (*remote, error) {
	if err := c.cfg.OneDoor(); err != nil {
		return nil, usagef("%s", err)
	}
	if plan.token == "" {
		return nil, usagef("%s is required against a server: mint a token where the database is "+
			"(`capsa token create --name agent --scopes read,write`) and set it beside the server, where the command reads "+
			"both: the process's environment, or an env file", tokenEnv)
	}
	return &remote{base: strings.TrimRight(c.cfg.ServerURL, "/"), token: plan.token}, nil
}

// send makes one request with the bearer. A server not reached is an error naming CAPSA_SERVER_URL and the
// network's own reason — never the token, which travels in a header. A 3xx is refused where it stands: the
// error names the status and the scheme and host the Location names — its path and query never — and the
// answer's body is closed unread, so the request's body is sent nowhere twice.
func (r *remote) send(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+r.token)
	res, err := apiHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s is not reached: %w", serverEnv, netReason(err))
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		_ = res.Body.Close()
		return nil, redirectRefusal(res)
	}
	return res, nil
}

// redirectRefusal is a 3xx the server answered, as the error the caller reads: the status and the scheme
// and host of the address the Location names — its path and query never.
func redirectRefusal(res *http.Response) error {
	answer := "the server answers " + strconv.Itoa(res.StatusCode) + " " + http.StatusText(res.StatusCode)
	if u, err := url.Parse(res.Header.Get("Location")); err == nil && u.Host != "" {
		where := u.Host
		if u.Scheme != "" {
			where = u.Scheme + "://" + u.Host
		}
		return fmt.Errorf("%s and names %s: a redirect is not followed", answer, where)
	}
	return fmt.Errorf("%s: a redirect is not followed", answer)
}

// netReason is why a request did not arrive: the network's text, without the address the library repeats.
func netReason(err error) error {
	if u, ok := errors.AsType[*url.Error](err); ok {
		return u.Err
	}
	return err
}

// refusal is what the server answered with a status that is not success: the detail of the door's own body
// ({"detail": …}) when there is one, else the status alone. The import's refusals over HTTP are the local
// import's texts — the secret gate's among them — and a 404 or a 403 is the door's.
type refusal struct {
	status int
	detail string
}

func (a refusal) Error() string {
	if a.detail != "" {
		return a.detail
	}
	return "the server answers " + strconv.Itoa(a.status) + " " + http.StatusText(a.status)
}

// readRefusal reads a status that is not success. A body that is not the door's own says nothing: its text
// is not shown.
func readRefusal(res *http.Response) error {
	defer func() { _ = res.Body.Close() }()
	a := refusal{status: res.StatusCode}
	if mt, _, err := mime.ParseMediaType(res.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return a
	}
	var body struct {
		Detail string `json:"detail"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxDetail)).Decode(&body); err != nil {
		return a
	}
	a.detail = body.Detail
	return a
}

// importRemote is `capsa import` against a server: the directory as the scan reads it — every regular file
// under the root whose path has no segment beginning with a dot — streamed as the route's archive with the
// flags in the query, from no temporary file. The route's document is on stdout as the local command prints
// its own; the pending chunks are the server's worker's, and nothing is embedded here. The door is the
// plan throughDoor read before any file.
func importRemote(cmd *cobra.Command, c *cli, plan door, dir, slug string, opts service.ImportOptions) error {
	cl, err := c.clientOf(plan)
	if err != nil {
		return err
	}
	// The sidecar's vectors are not carried by the route: said, and the import goes on without them.
	if _, err := os.Lstat(filepath.Join(dir, service.VectorsFile)); err == nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "vectors: %s is not carried over HTTP: the chunks whose vectors it holds "+
			"are embedded by the server — import the directory where the database is to store them\n", service.VectorsFile)
	}
	links, err := linksUnder(dir)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	if links > 0 {
		return fmt.Errorf("import: over HTTP an import carries files alone: import it where the database is, "+
			"or remove the link — the directory holds %d", links)
	}
	st, err := cl.postArchive(cmd, slug, importQuery(opts), dir)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	// The server's `embeddings` object is the document's. A server whose answer carries none keeps the note:
	// the chunks are its worker's, and the endpoint is the server's.
	emb := service.EmbeddingsReport{Note: embeddingsServerNote}
	if st.Embeddings != nil {
		emb = *st.Embeddings
	}
	printJSON(importReport{ImportStats: st.ImportStats, Indexing: serverIndexing, Embeddings: emb})
	noteLint(cmd.ErrOrStderr(), st.Lint)
	// A prune refused above the line is no failed import: the files are stored, the document is whole and the
	// refusal is the command's error. The route's document carries the count, never a path.
	if st.Prune != nil && st.Prune.NeedsYes {
		return fmt.Errorf("import: %w", &service.PruneNeedsYesError{WouldDelete: st.Prune.WouldDelete, Of: st.Prune.Of})
	}
	if !st.Complete {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "the import did not finish: import again to finish")
		return errors.New("import: the run stopped after it changed something")
	}
	if st.Created+st.Updated > 0 {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "the search statistics were not refreshed: over HTTP that is the server's, not this command's")
	}
	return nil
}

// importQuery is the query of an import: the command's flags, a true flag alone — false is the route's default.
func importQuery(opts service.ImportOptions) url.Values {
	q := url.Values{}
	for key, on := range map[string]bool{keyPrune: opts.Prune, keyWrap: opts.Wrap, keyYes: opts.Yes, keyAllowSecrets: opts.AllowSecrets} {
		if on {
			q.Set(key, "true")
		}
	}
	for _, pattern := range opts.Exclude {
		q.Add(keyExclude, pattern)
	}
	return q
}

// routeImport is the route's document as the client reads it: the import's counts and — from a server that
// answers it — `embeddings`, where the chunks' text will go. A pointer: an older server's answer has no such key.
type routeImport struct {
	service.ImportStats
	Embeddings *service.EmbeddingsReport `json:"embeddings"`
}

// postArchive sends the directory as the archive of an import and reads the route's document. The body is
// the walk itself: the directory is packed as it is read, in a goroutine of its own, and the request's end
// closes it. A walk that fails is the error, whoever answered first.
func (r *remote) postArchive(cmd *cobra.Command, slug string, q url.Values, dir string) (routeImport, error) {
	var st routeImport
	pr, pw := io.Pipe()
	packed := make(chan error, 1)
	go func() { packed <- packDir(pw, dir) }()
	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodPost, r.bundleURL(slug, "import", q), pr)
	if err != nil {
		_ = pr.Close()
		// The walk ends with the closed pipe; an error of its own is the answer.
		if walkErr := <-packed; walkErr != nil && !errors.Is(walkErr, io.ErrClosedPipe) {
			return st, walkErr
		}
		return st, fmt.Errorf("the request could not be made: %w", err)
	}
	req.Header.Set("Content-Type", apiMIME)
	res, err := r.send(req)
	_ = pr.Close() // the walk ends when the request does
	walkErr := <-packed
	if err != nil {
		if walkErr != nil && !errors.Is(walkErr, io.ErrClosedPipe) {
			return st, walkErr
		}
		return st, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return st, readRefusal(res)
	}
	if walkErr != nil {
		return st, walkErr
	}
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		return st, fmt.Errorf("the server's answer is not the import's document: %w", err)
	}
	return st, nil
}

// bundleURL is the address of one of the two operations that carry a bundle.
func (r *remote) bundleURL(slug, operation string, q url.Values) string {
	u := r.base + "/api/v1/bundles/" + url.PathEscape(slug) + "/" + operation
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// packDir writes the directory as the route's archive to w — one regular file an entry under its name
// relative to the root, `/` between its parts, in the walk's order — and closes w with the walk's error
// when there is one. A file is copied as it is read: nothing is held but a buffer, and no temporary file.
func packDir(w *io.PipeWriter, dir string) error {
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	err := walkFiles(dir, func(rt *os.Root, rel string, d fs.DirEntry) error {
		return putFile(tw, rt, rel, d)
	})
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = zw.Close()
	}
	_ = w.CloseWithError(err)
	if err != nil {
		return fmt.Errorf("the directory was not packed: %w", err)
	}
	return nil
}

// walkFiles walks the directory as the scan reads it and calls visit for every file under the root: a
// dot-path is not part of the bundle (§3.1), the root itself is the bundle however it was named. Every
// read goes through an os.Root, as the scan's do: a link swapped in under the walk cannot lead outside it.
func walkFiles(dir string, visit func(rt *os.Root, rel string, d fs.DirEntry) error) error {
	root := filepath.Clean(dir)
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical // the root may itself be a link: it is the directory the person named
	}
	rt, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("opening %s: %w", root, err)
	}
	defer func() { _ = rt.Close() }()
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return fmt.Errorf("%s against %s: %w", p, root, err)
		}
		return visit(rt, filepath.ToSlash(rel), d)
	}); err != nil {
		return fmt.Errorf("walking %s: %w", root, err)
	}
	return nil
}

// linksUnder counts the symbolic links under the directory that the scan would skip; a dot-path's are not
// part of the bundle. It is asked before anything is sent: an import over HTTP carries files alone.
func linksUnder(dir string) (int, error) {
	links := 0
	err := walkFiles(dir, func(_ *os.Root, _ string, d fs.DirEntry) error {
		if d.Type()&fs.ModeSymlink != 0 {
			links++
		}
		return nil
	})
	return links, err
}

// putFile is one file of the archive: its header — a regular file, 0644, no time — then its bytes as the
// root gives them. A link met here was swapped in after the walk that refused the directory's; it is not read.
func putFile(tw *tar.Writer, rt *os.Root, rel string, d fs.DirEntry) error {
	if !d.Type().IsRegular() {
		return fmt.Errorf("%s is not a regular file: over HTTP an import carries files alone", rel)
	}
	info, err := d.Info()
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	f, err := rt.Open(rel)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	defer func() { _ = f.Close() }()
	if err := tw.WriteHeader(&tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: archiveMode, Size: info.Size()}); err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	n, err := io.Copy(tw, f)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	if n != info.Size() {
		return fmt.Errorf("%s changed while it was read", rel)
	}
	return nil
}

// exportRemote is `capsa export` against a server: the directory rule is asked before the request, the
// archive is unpacked through an os.Root and written as an export into a directory writes it, and the
// document is the local command's — the numbers the client's own, what it wrote and removed. The door is
// the plan throughDoor read before any file.
func exportRemote(cmd *cobra.Command, c *cli, plan door, slug, dir string, from int64, withSince, yes, vectors bool) (err error) {
	if vectors {
		return usagef("--vectors needs the database: the route carries files alone — run the export where the database is "+
			"(unset %s, name %s)", serverEnv, databaseEnv)
	}
	cl, err := c.clientOf(plan)
	if err != nil {
		return err
	}
	if err := service.CheckExportDir(dir, yes); err != nil {
		return exportDirError(err)
	}
	files, err := service.OpenExportFiles(dir)
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	// The root closes on every way out, and a close that fails is the export's error beside the export's own.
	// The way that succeeded closes before the document is printed — an export that answers an error prints
	// none — and the deferred close stands for the other ways.
	closed := false
	defer func() {
		if !closed {
			err = closeExport(err, files)
		}
	}()
	q := url.Values{}
	if withSince {
		q.Set(keySince, strconv.FormatInt(from, 10))
	}
	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, cl.bundleURL(slug, "export", q), http.NoBody)
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	res, err := cl.send(req)
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("export: %w", readRefusal(res))
	}
	if mt, _, err := mime.ParseMediaType(res.Header.Get("Content-Type")); err != nil || mt != apiMIME {
		return fmt.Errorf("export: the server answers %q, not an export's archive (%s)", res.Header.Get("Content-Type"), apiMIME)
	}
	n, err := unpackExport(res.Body, files)
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	closed = true
	if err := closeExport(nil, files); err != nil {
		return err
	}
	printJSON(exportDocument(slug, dir, n, withSince))
	return nil
}

// closeExport is the close an export over HTTP ends with: a close that fails is the export's error — `export:`
// before it, beside err when the export has one of its own — and a close that holds leaves err as it is.
func closeExport(err error, files io.Closer) error {
	if cerr := files.Close(); cerr != nil {
		return errors.Join(err, fmt.Errorf("export: %w", cerr))
	}
	return err
}

// exportDirError is the directory rule's refusal, worded as the local command words it.
func exportDirError(err error) error {
	if errors.Is(err, service.ErrDirNotEmpty) {
		return fmt.Errorf("export: %w; rerun with --yes to write into it", err)
	}
	return fmt.Errorf("export: %w", err)
}

// exportDocument is what `capsa export` prints against a server: the local command's document — the count
// for a whole export, ExportDelta's numbers for one with --since.
func exportDocument(slug, dir string, n *exportNumbers, withSince bool) map[string]any {
	doc := map[string]any{"slug": slug, cursorKey: n.cursor, "dir": dir, "vectors": exportVectorsDoc{}}
	if withSince {
		doc["since"], doc["changed"] = n.since, n.changed
		doc["written"], doc["removed"], doc["whole_bundle"] = n.written, n.removed, n.whole
	} else {
		doc["concepts"] = n.files
	}
	return doc
}

// exportNumbers is what the client counted writing an export's archive: the cursors of the export's entry,
// the concept files it received, and what it wrote and removed.
type exportNumbers struct {
	since   int64
	cursor  int64
	whole   bool
	files   int
	written int
	removed int
	// changed is the concept files the archive carried and the removed paths it named.
	changed int
}

// errNotRoute is an archive that is not what the route answers.
func errNotRoute(what string) error {
	return fmt.Errorf("the archive is not an export's: %s", what)
}

// unpackExport writes the archive of an export into the directory as an export into a directory writes it.
// The first entry, .capsa/export.json, is read and never written; the files of the removed concepts go
// first, the empty directories too; then each concept's file — left alone when the one there has the same
// bytes — and index.md as the archive has it. An archive that is not what the route answers — no entry of
// its own first, a name that is neither a plain relative path of a .md file nor a source's files/<sha256>,
// an entry that is not a regular file, a cut stream — ends the export with nothing more written.
func unpackExport(body io.Reader, files *service.Files) (*exportNumbers, error) {
	zr, err := gzip.NewReader(body)
	if err != nil {
		return nil, errNotRoute("not in gzip")
	}
	tr := tar.NewReader(zr)
	n := &exportNumbers{}
	head, err := exportHead(tr)
	if err != nil {
		return nil, err
	}
	n.since, n.cursor, n.whole = head.Since, head.Cursor, head.Whole
	if err := removeGone(files, head.Removed, n); err != nil {
		return nil, err
	}
	sawIndex, err := writeEntries(tr, files, n)
	if err != nil {
		return nil, err
	}
	if !sawIndex {
		return nil, errNotRoute(apiIndex + " is missing")
	}
	// The gzip is read to its end: a stream that was cut does not read as a whole archive.
	if _, err := io.Copy(io.Discard, io.LimitReader(zr, maxTail)); err != nil {
		return nil, errNotRoute("it ends early")
	}
	n.changed = n.files + len(head.Removed)
	return n, nil
}

// exportHead reads the archive's first entry, .capsa/export.json: the export's cursors and what it removed.
func exportHead(tr *tar.Reader) (service.ExportHead, error) {
	var head service.ExportHead
	hdr, err := tr.Next()
	if err != nil || hdr.Typeflag != tar.TypeReg || hdr.Name != apiExportMeta {
		return head, errNotRoute("its first entry is not " + apiExportMeta)
	}
	if hdr.Size > maxDetail {
		return head, errNotRoute(apiExportMeta + " is over its size")
	}
	if err := json.NewDecoder(io.LimitReader(tr, maxDetail)).Decode(&head); err != nil {
		return head, errNotRoute(apiExportMeta + " is not the export's entry")
	}
	return head, nil
}

// removeGone takes the files of the removed concepts away, and counts the ones that were there. A path that
// is not a plain concept's path is refused before anything is removed.
func removeGone(files *service.Files, removed []string, n *exportNumbers) error {
	for _, p := range removed {
		if !plainPath(p) {
			return errNotRoute(apiExportMeta + " names a path that is not a concept's")
		}
		gone, err := files.Remove(p)
		if err != nil {
			return fmt.Errorf("taking %s away: %w", p, err)
		}
		if gone {
			n.removed++
		}
	}
	return nil
}

// writeEntries writes every entry after the first: a regular file under a plain relative name of a .md file,
// or a Document's source under files/<sha256> — streamed into the directory as it is read, held whole by
// nobody, and left alone when the one there has the hash's bytes; a source is no concept's file and counts
// among the written alone. It says whether index.md was among the entries.
func writeEntries(tr *tar.Reader, files *service.Files, n *exportNumbers) (bool, error) {
	sawIndex := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return sawIndex, nil
		}
		if err != nil {
			return false, errNotRoute("it ends early")
		}
		if _, source := service.SourceOf(hdr.Name); source {
			if hdr.Typeflag != tar.TypeReg || hdr.Size > maxSource {
				return false, errNotRoute("a source that is not one of the route's")
			}
			wrote, err := files.PutSource(hdr.Name, hdr.Size, tr)
			if err != nil {
				return false, fmt.Errorf("%s: %w", hdr.Name, err)
			}
			if wrote {
				n.written++
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg || !entryName(hdr.Name) || hdr.Size > maxEntry {
			return false, errNotRoute("an entry that is not one of the route's")
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxEntry+1))
		if err != nil || len(data) > maxEntry {
			return false, errNotRoute("an entry that could not be read to its end")
		}
		wrote, err := files.Put(hdr.Name, data)
		if err != nil {
			return false, fmt.Errorf("%s: %w", hdr.Name, err)
		}
		sawIndex = sawIndex || hdr.Name == apiIndex
		if hdr.Name != apiIndex {
			n.files++
		}
		if wrote {
			n.written++
		}
	}
}

// entryName says whether name is a file the route puts in an export's archive: index.md or a concept's
// <path>.md, a plain relative path — / between its parts, no empty part, no . or .., no leading slash.
func entryName(name string) bool {
	return name != apiExportMeta && strings.HasSuffix(name, ".md") && plainPath(strings.TrimSuffix(name, ".md"))
}

// plainPath says whether p is a plain relative path: / between its parts, no empty part, no . or .., no
// leading slash, no backslash.
func plainPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || path.Clean(p) != p {
		return false
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
