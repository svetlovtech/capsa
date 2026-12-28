package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// The two commands against a server, with no database: a stand-in for the two operations of /api/v1 on an
// httptest.Server. It records what the client sent — the query, the bearer, the entries of the archive —
// and reads and writes the archive with the standard library alone, as a person would.

// trToken is a token that opens no door: the stand-in reads it and keeps it.
const trToken = "not_a_token_trf2"

// trFiles is a bundle directory: a task, a nested folder, a name with a space and a non-ASCII letter, an asset.
var trFiles = map[string]string{
	"index.md":                "---\nokf_version: \"0.3\"\ntitle: \"One's own\"\ndescription: \"A bundle this test writes.\"\n---\n\n# One's own\n",
	"tasks/ship.md":           "---\ntype: Task\ntitle: Ship\ndescription: Put a release out.\nstatus: open\n---\n## Work\n\nDo it.\n",
	"guides/deploy/harbor.md": "---\ntype: How-to\ntitle: Deploy Harbor\ndescription: The steps.\n---\n\n# Deploy Harbor\n\n1. Start it.\n",
	"notes/Планы на лето.md":  "---\ntype: Note\ntitle: Планы на лето\ndescription: What is wanted.\n---\n\n# Планы на лето\n\nText.\n",
	"assets/logo.txt":         "an asset is a regular file of the directory\n",
}

// trEntry is one entry of an archive as this test reads and writes it.
type trEntry struct {
	name string
	typ  byte
	mode int64
	data []byte
}

func trFile(name, data string) trEntry {
	return trEntry{name: name, typ: tar.TypeReg, mode: 0o644, data: []byte(data)}
}

func trLink(name string) trEntry { return trEntry{name: name, typ: tar.TypeSymlink, mode: 0o777} }

// trDir writes files under a directory of the test's.
func trDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	trWrite(t, dir, files)
	return dir
}

func trWrite(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(data), 0o600))
	}
}

// trRead is a directory's files, by name from its root with /.
func trRead(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	}))
	return files
}

// trArchive is an archive in gzip as the route shapes one: every entry a regular file of mode 0644.
func trArchive(t *testing.T, entries ...trEntry) []byte {
	t.Helper()
	pr, pw := io.Pipe()
	go func() {
		zw := gzip.NewWriter(pw)
		tw := tar.NewWriter(zw)
		for _, e := range entries {
			if err := tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Size: int64(len(e.data))}); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if _, err := tw.Write(e.data); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
		err := tw.Close()
		if err == nil {
			err = zw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	data, err := io.ReadAll(pr)
	require.NoError(t, err)
	return data
}

// trHead is the first entry of an export's archive, as the route writes it.
func trHead(t *testing.T, head service.ExportHead) trEntry {
	t.Helper()
	data, err := json.Marshal(head)
	require.NoError(t, err)
	return trFile(apiExportMeta, string(data))
}

// trReadArchive reads an archive's entries; an archive that is not one is its error.
func trReadArchive(r io.Reader) ([]trEntry, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	var out []trEntry
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return out, err
		}
		out = append(out, trEntry{name: hdr.Name, typ: hdr.Typeflag, mode: hdr.Mode, data: data})
	}
}

// trServer is the stand-in. answer is what it answers with; nil answers each operation as the route does
// for a bundle that is there: the import's stats of what it received, and an export's archive — set by
// setExport. What the client sent is read back through seen.
type trServer struct {
	*httptest.Server
	mu     sync.Mutex
	answer func(w http.ResponseWriter, s *trServer)
	export []byte
	sent   trSent
}

// trSent is what the stand-in received: the request's line, the bearer, and the entries of an import's archive.
type trSent struct {
	requests    int
	method      string
	path        string
	query       url.Values
	bearer      string
	contentType string
	entries     []trEntry
	readErr     error
}

// seen is what the stand-in received so far.
func (s *trServer) seen() trSent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent
}

// setExport is the archive the stand-in answers an export with.
func (s *trServer) setExport(t *testing.T, entries ...trEntry) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.export = trArchive(t, entries...)
}

func newTRServer(t *testing.T, answer func(w http.ResponseWriter, s *trServer)) *trServer {
	t.Helper()
	s := &trServer{answer: answer}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.sent.requests++
		s.sent.method, s.sent.path, s.sent.query = r.Method, r.URL.Path, r.URL.Query()
		s.sent.bearer = r.Header.Get("Authorization")
		s.sent.contentType = r.Header.Get("Content-Type")
		if r.Method == http.MethodPost {
			s.sent.entries, s.sent.readErr = trReadArchive(r.Body)
		}
		if s.answer != nil {
			s.answer(w, s)
			return
		}
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			n := len(s.sent.entries)
			_ = json.NewEncoder(w).Encode(service.ImportStats{Concepts: n, Created: n, Complete: true})
			return
		}
		w.Header().Set("Content-Type", apiMIME)
		_, _ = w.Write(s.export)
	}))
	t.Cleanup(s.Close)
	return s
}

// trAnswers is a stand-in that answers one thing to every request.
func trAnswers(status int, contentType, body string) func(w http.ResponseWriter, _ *trServer) {
	return func(w http.ResponseWriter, _ *trServer) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// trBody is a stand-in that answers an export with these bytes under the content type: an archive, or what
// is left of one.
func trBody(contentType string, body []byte) func(w http.ResponseWriter, _ *trServer) {
	return func(w http.ResponseWriter, _ *trServer) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}

// trClient points the CLI at the stand-in with a token.
func trClient(t *testing.T, s *trServer) {
	t.Helper()
	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(serverEnv, s.URL)
	t.Setenv(tokenEnv, trToken)
}

// trDoc is the document a command printed on stdout.
func trDoc(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(stdout), &doc), stdout)
	return doc
}

// trNames is the names of an archive's entries, in its order.
func trNames(entries []trEntry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	return names
}

// An import against a server sends the directory as the scan reads it — no dot-path, the walk's order, a
// regular file an entry — with the flags in the query and the bearer from CAPSA_TOKEN, and prints the route's
// document saying who indexes.
func TestTransferImportSendsTheScan(t *testing.T) {
	dir := trDir(t, trFiles)
	trWrite(t, dir, map[string]string{".git/config": "out of the bundle", ".capsa/vectors.jsonl.gz": "the sidecar", ".env": "CAPSA_TOKEN=never-read"})
	s := newTRServer(t, nil)
	trClient(t, s)
	code, out := runArgs(t, "import", "--dir", dir, "--slug", "own", "--prune", "--yes", "--wrap", "--exclude", "assets", "--exclude", "drafts/old.md")
	assert.Equal(t, exitOK, code, out.stderr)
	sent := s.seen()
	assert.Equal(t, 1, sent.requests)
	assert.Equal(t, "POST /api/v1/bundles/own/import", sent.method+" "+sent.path)
	assert.Equal(t, url.Values{"prune": {"true"}, "wrap": {"true"}, "yes": {"true"}, "exclude": {"assets", "drafts/old.md"}}, sent.query)
	assert.Equal(t, "Bearer "+trToken, sent.bearer)
	assert.Equal(t, apiMIME, sent.contentType)
	require.NoError(t, sent.readErr)
	assert.Equal(t, slices.Sorted(maps.Keys(trFiles)), trNames(sent.entries), "every file of the bundle, in the walk's order; no dot-path")
	for _, e := range sent.entries {
		assert.Equal(t, byte(tar.TypeReg), e.typ, e.name)
		assert.Equal(t, int64(archiveMode), e.mode, e.name)
		assert.Equal(t, trFiles[e.name], string(e.data), e.name)
	}
	assert.Contains(t, out.stderr, service.VectorsFile+" is not carried over HTTP")
	doc := trDoc(t, out.stdout)
	assert.Equal(t, "server", doc["indexing"])
	assert.EqualValues(t, len(trFiles), doc["created"])
	assert.NotContains(t, doc, "error")
	assert.NotContains(t, out.stderr, trToken)
}

// The server's `embeddings` object is the document's: the endpoint and the model its worker will ask, or that
// none is set, and how many chunks wait. A server whose answer carries no object — one of an earlier version —
// gets the note: the chunks are its worker's, and the endpoint is the server's.
func TestTransferImportPrintsTheServersEmbeddings(t *testing.T) {
	dir := trDir(t, trFiles)
	s := newTRServer(t, trAnswers(http.StatusOK, "application/json",
		`{"created": 2, "pending_chunks": 9, "complete": true, "embeddings": {"endpoint": "https://***@api.example.com", "model": "m", "sent": 0, "failed": 0, "pending": 9}}`))
	trClient(t, s)
	code, out := runArgs(t, "import", "--dir", dir, "--slug", "own")
	require.Equal(t, exitOK, code, out.stderr)
	doc := trDoc(t, out.stdout)
	assert.Equal(t, "server", doc["indexing"])
	assert.Equal(t, map[string]any{"endpoint": "https://***@api.example.com", "model": "m", "sent": float64(0), "failed": float64(0),
		"pending": float64(9)}, doc["embeddings"], "the server's object, as it answered it")

	s = newTRServer(t, nil) // the stand-in's answer: the counts alone, no `embeddings`
	trClient(t, s)
	code, out = runArgs(t, "import", "--dir", dir, "--slug", "own")
	require.Equal(t, exitOK, code, out.stderr)
	doc = trDoc(t, out.stdout)
	emb, ok := doc["embeddings"].(map[string]any)
	require.True(t, ok, "the document carries the object: %v", doc)
	assert.Equal(t, embeddingsServerNote, emb["note"], "an answer without the object keeps the note")
	assert.NotContains(t, emb, "sent")
}

// A symbolic link refuses the import before any request: over HTTP an import carries files alone. A link
// under a dot-path is not the bundle's.
func TestTransferImportRefusesALinkFirst(t *testing.T) {
	dir := trDir(t, trFiles)
	require.NoError(t, os.Symlink(filepath.Join(dir, "index.md"), filepath.Join(dir, "tasks", "link.md")))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o750))
	require.NoError(t, os.Symlink(filepath.Join(dir, "index.md"), filepath.Join(dir, ".git", "HEAD")))
	s := newTRServer(t, nil)
	trClient(t, s)
	code, out := runArgs(t, "import", "--dir", dir, "--slug", "own")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "over HTTP an import carries files alone: import it where the database is, or remove the link")
	assert.Contains(t, out.stderr, "the directory holds 1")
	assert.Equal(t, 0, s.seen().requests, "nothing was sent")
	assert.Empty(t, out.stdout)
}

// The refusals of an import against a server are the local ones': the route's text as the error, a body that
// is not the door's saying nothing, and a document that is not a success ending in exit 1.
func TestTransferImportRefusals(t *testing.T) {
	table := []struct {
		name        string
		status      int
		contentType string
		body        string
		want        string
	}{
		{"an unknown bundle", http.StatusNotFound, "application/json", `{"detail":"capsa: bundle not found"}`, "import: capsa: bundle not found"},
		{"a scope the token lacks", http.StatusForbidden, "application/json", `{"detail":"write: the token's scopes do not hold it"}`, "import: write: the token's scopes do not hold it"},
		{"the secret gate", http.StatusBadRequest, "application/json", `{"detail":"the directory holds what looks like a secret: 1 line(s), the first at notes/a.md:3 (api_key); move it out of the bundle"}`,
			"import: the directory holds what looks like a secret: 1 line(s), the first at notes/a.md:3 (api_key)"},
		{"an archive refused", http.StatusBadRequest, "application/json", `{"detail":"the archive is refused: unexpected EOF"}`, "import: the archive is refused: unexpected EOF"},
		{"over a bound", http.StatusRequestEntityTooLarge, "application/json", `{"detail":"the import is over a bound: 100000 files"}`, "import: the import is over a bound: 100000 files"},
		{"a refused token", http.StatusUnauthorized, "application/json", `{"detail":"unknown or inactive token"}`, "import: unknown or inactive token"},
		{"a body that is not the door's", http.StatusBadGateway, "text/html", "<html>upstream is down</html>", "import: the server answers 502 Bad Gateway"},
	}
	for _, row := range table {
		t.Run(row.name, func(t *testing.T) {
			s := newTRServer(t, trAnswers(row.status, row.contentType, row.body))
			trClient(t, s)
			code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own")
			assert.Equal(t, exitFail, code)
			assert.Contains(t, out.stderr, row.want)
			assert.NotContains(t, out.stderr, "upstream is down")
			assert.Empty(t, out.stdout, "a refused import prints no document")
		})
	}
}

// A prune refused above the line is exit 1 with the document whole; a run that did not finish says to import
// again; an import that changed a concept says the statistics were not refreshed.
func TestTransferImportDocuments(t *testing.T) {
	t.Run("a prune refused above the line", func(t *testing.T) {
		s := newTRServer(t, trAnswers(http.StatusOK, "application/json", `{"created":3,"complete":true,"prune":{"of":12,"deleted":0,"needs_yes":true,"would_delete":5}}`))
		trClient(t, s)
		code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own", "--prune")
		assert.Equal(t, exitFail, code)
		assert.Contains(t, out.stderr, "prune would delete 5 of 12 concepts (more than a tenth): rerun with --yes to delete them")
		assert.EqualValues(t, 3, trDoc(t, out.stdout)["created"], "the document is whole before the refusal")
	})
	t.Run("a run that did not finish", func(t *testing.T) {
		s := newTRServer(t, trAnswers(http.StatusOK, "application/json", `{"created":1,"complete":false}`))
		trClient(t, s)
		code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own")
		assert.Equal(t, exitFail, code)
		assert.Contains(t, out.stderr, "import again to finish")
	})
	t.Run("the statistics are not the client's", func(t *testing.T) {
		s := newTRServer(t, nil)
		trClient(t, s)
		code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own", "--index=false")
		assert.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stderr, "the search statistics were not refreshed")
		assert.Equal(t, "server", trDoc(t, out.stdout)["indexing"], "--index=false embeds nothing here, as the default does")
	})
}

// The door: a token is required, both doors are refused, and a server not reached names CAPSA_SERVER_URL
// and never the token. The door is read as `capsa mcp` reads it, so the third block is the environment
// naming both a server and a database — refused as it is for the bridge. A server a file names beside a
// database is refused the same way, and a file's database beside the environment's server is no door:
// the table below holds the rule whole. It used to refuse that last one for these two commands alone.
func TestTransferDoor(t *testing.T) {
	s := newTRServer(t, nil)
	for _, command := range [][]string{{"import", "--dir", trDir(t, trFiles), "--slug", "own"}, {"export", "--dir", "d", "--slug", "own"}} {
		t.Run(command[0], func(t *testing.T) {
			trClient(t, s)
			t.Setenv(tokenEnv, "")
			code, out := runArgs(t, command...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, "CAPSA_TOKEN is required")
			assert.Equal(t, 0, s.seen().requests)

			t.Setenv(tokenEnv, trToken)
			t.Setenv(serverEnv, "http://"+closedPort(t))
			code, out = runArgs(t, command...)
			assert.Equal(t, exitFail, code)
			assert.Contains(t, out.stderr, "CAPSA_SERVER_URL is not reached")
			assert.NotContains(t, out.stderr, trToken)

			t.Setenv(serverEnv, s.URL)
			t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa") // never opened: the door is refused first
			code, out = runArgs(t, command...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, "both set")
			assert.Empty(t, out.stdout)
		})
	}
}

// The rule of the two commands' configuration, beside the bridge's (TestMCPCmdTheRuleOfItsConfiguration):
// the door is decided by the first source that names a server — the process's environment, else the env
// file the load reads — and the token follows the server. The first two rows are the turn: a database an
// env file names beside the environment's server was one door too many for these two commands alone, and
// is no door since the three read the door by one function. With no server anywhere the two stay the
// database's commands.
func TestTransferTheRuleOfItsConfiguration(t *testing.T) {
	const (
		dsn     = "postgres://nobody@127.0.0.1:1/capsa" // reached only where no door refuses it first
		inAFile = "mem_not_a_token"                     // a token a file names; the stand-in reads it and keeps it
	)
	own := "CAPSA_TOKEN=" + inAFile + "\n"
	s := newTRServer(t, nil)
	s.setExport(t, trExportEntries(t, service.ExportHead{Cursor: 1, Removed: []string{}}, trFiles,
		"guides/deploy/harbor.md", "notes/Планы на лето.md", "tasks/ship.md")...)
	for _, command := range [][]string{{"import", "--dir", trDir(t, trFiles), "--slug", "own"}, {"export", "--dir", "out", "--slug", "own"}} {
		t.Run(command[0], func(t *testing.T) {
			for _, tt := range []struct {
				name string
				// env is the process's environment before any file; home and named are the two env files.
				env           map[string]string
				home, named   string
				wantExit      int
				want, notWant string
				requests      int
				bearer        string
			}{
				{
					name:     "the environment's server beside a file ENV_FILE names naming the database: the server's client, with the environment's token",
					env:      map[string]string{serverEnv: s.URL, tokenEnv: trToken},
					named:    "CAPSA_DATABASE_URL=" + dsn + "\n" + own,
					wantExit: exitOK, notWant: "both set", requests: 1, bearer: trToken,
				},
				{
					name:     "the environment's server beside the home's file naming the database: the server's client, with the environment's token",
					env:      map[string]string{serverEnv: s.URL, tokenEnv: trToken},
					home:     "CAPSA_DATABASE_URL=" + dsn + "\n",
					wantExit: exitOK, notWant: "both set", requests: 1, bearer: trToken,
				},
				{
					name:     "the server and the token in a file ENV_FILE names alone: the server's client with the file's two",
					named:    "CAPSA_SERVER_URL=" + s.URL + "\n" + own,
					wantExit: exitOK, requests: 1, bearer: inAFile,
				},
				{
					name:     "the server and the token in the home's file alone: the server's client with the home's two",
					home:     "CAPSA_SERVER_URL=" + s.URL + "\n" + own,
					wantExit: exitOK, requests: 1, bearer: inAFile,
				},
				{
					name:     "a file alone names the server, and the same file the database: refused",
					named:    "CAPSA_SERVER_URL=" + s.URL + "\n" + own + "CAPSA_DATABASE_URL=" + dsn + "\n",
					wantExit: exitUsage, want: "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set",
				},
				{
					name:     "a file alone names the server, and the environment the database: refused",
					env:      map[string]string{envDatabaseURL: dsn},
					named:    "CAPSA_SERVER_URL=" + s.URL + "\n" + own,
					wantExit: exitUsage, want: "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set",
				},
				{
					name:     "the home's file names the server and the database: refused",
					home:     "CAPSA_SERVER_URL=" + s.URL + "\n" + own + "CAPSA_DATABASE_URL=" + dsn + "\n",
					wantExit: exitUsage, want: "CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set",
				},
				{
					name:     "no server anywhere and nothing named: the database's command, as before — the configuration's own refusal",
					wantExit: exitFail, want: "CAPSA_DATABASE_URL is required", notWant: "CAPSA_SERVER_URL is required",
				},
				{
					name:     "no server anywhere and a database named: the database's command, as before",
					env:      map[string]string{envDatabaseURL: dsn},
					wantExit: exitFail, want: "open the database", notWant: "CAPSA_SERVER_URL",
				},
				{
					name:     "the environment's server and its token, a file naming another server and another token: the environment's are the command's",
					env:      map[string]string{serverEnv: s.URL, tokenEnv: trToken},
					named:    "CAPSA_SERVER_URL=http://" + closedPort(t) + "\n" + own,
					wantExit: exitOK, requests: 1, bearer: trToken,
				},
				{
					name:     "the environment's server and no token, a file naming the token alone: the token follows the server",
					env:      map[string]string{serverEnv: s.URL},
					named:    own,
					wantExit: exitUsage, want: "CAPSA_TOKEN is required",
				},
			} {
				t.Run(tt.name, func(t *testing.T) {
					clearSettings(t)
					if tt.named == "" {
						t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
					} else {
						path := filepath.Join(t.TempDir(), "client.env")
						require.NoError(t, os.WriteFile(path, []byte(tt.named), 0o600))
						t.Setenv("ENV_FILE", path)
					}
					homeWithEnvFile(t, tt.home)
					for k, v := range tt.env {
						t.Setenv(k, v)
					}
					before := s.seen().requests
					code, out := runArgs(t, command...)
					assert.Equal(t, tt.wantExit, code, out.stderr)
					assert.Contains(t, out.stderr, tt.want)
					if tt.notWant != "" {
						assert.NotContains(t, out.stderr, tt.notWant)
					}
					assert.Equal(t, tt.requests, s.seen().requests-before, "the requests made")
					if tt.requests > 0 {
						assert.Equal(t, "Bearer "+tt.bearer, s.seen().bearer, "the token the command went as")
					}
				})
			}
		})
	}
}

// trExportEntries is an export's archive of a directory: the export's entry first, index.md last, the
// concepts in path order between.
func trExportEntries(t *testing.T, head service.ExportHead, files map[string]string, names ...string) []trEntry {
	t.Helper()
	entries := []trEntry{trHead(t, head)}
	for _, name := range names {
		entries = append(entries, trFile(name, files[name]))
	}
	return append(entries, trFile("index.md", files["index.md"]))
}

// An export against a server writes the archive as an export into a directory does: every concept's file and
// index.md, the export's entry consumed and never written; the document is the local command's.
func TestTransferExportWritesTheArchive(t *testing.T) {
	s := newTRServer(t, nil)
	s.setExport(t, trExportEntries(t, service.ExportHead{Cursor: 42, Removed: []string{}}, trFiles,
		"guides/deploy/harbor.md", "notes/Планы на лето.md", "tasks/ship.md")...)
	trClient(t, s)
	dir := filepath.Join(t.TempDir(), "out")
	code, out := runArgs(t, "export", "--slug", "own", "--dir", dir)
	assert.Equal(t, exitOK, code, out.stderr)
	sent := s.seen()
	assert.Equal(t, 1, sent.requests)
	assert.Equal(t, "GET /api/v1/bundles/own/export", sent.method+" "+sent.path)
	assert.Equal(t, "Bearer "+trToken, sent.bearer)
	want := maps.Clone(trFiles)
	delete(want, "assets/logo.txt") // an asset is no file of an export's archive
	assert.Equal(t, want, trRead(t, dir), "every file equal, none extra")
	_, err := os.Stat(filepath.Join(dir, ".capsa"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "the export's entry is never written")
	doc := trDoc(t, out.stdout)
	assert.Equal(t, map[string]any{"slug": "own", "concepts": float64(3), "cursor": float64(42), "dir": dir, "vectors": map[string]any{"written": float64(0)}}, doc)
}

// --since brings an earlier export in step with what the archive carries: a file with the same bytes is left
// alone, a removed concept's file goes with the directory it empties, index.md is made again, and the numbers
// are the client's own.
func TestTransferExportSince(t *testing.T) {
	s := newTRServer(t, nil)
	trClient(t, s)
	dir := filepath.Join(t.TempDir(), "out")
	s.setExport(t, trExportEntries(t, service.ExportHead{Cursor: 42, Removed: []string{}}, trFiles,
		"guides/deploy/harbor.md", "notes/Планы на лето.md", "tasks/ship.md")...)
	code, out := runArgs(t, "export", "--slug", "own", "--dir", dir)
	require.Equal(t, exitOK, code, out.stderr)
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for name := range trRead(t, dir) {
		require.NoError(t, os.Chtimes(filepath.Join(dir, filepath.FromSlash(name)), old, old))
	}

	changed := "guides/deploy/harbor.md"
	s.setExport(t, trHead(t, service.ExportHead{Since: 42, Cursor: 77, Removed: []string{"assets", "tasks/ship"}}),
		trFile(changed, trFiles[changed]+"\n2. Stop it.\n"),
		trFile("notes/Планы на лето.md", trFiles["notes/Планы на лето.md"]),
		trFile("index.md", trFiles["index.md"]+"- [Ship](tasks/ship.md)\n"))
	code, out = runArgs(t, "export", "--slug", "own", "--dir", dir, "--since", "42", "--yes") // the directory is not empty: the local rule
	assert.Equal(t, exitOK, code, out.stderr)
	sent := s.seen()
	assert.Equal(t, "/api/v1/bundles/own/export", sent.path)
	assert.Equal(t, url.Values{"since": {"42"}}, sent.query, "--since is the query")
	want := map[string]string{"index.md": trFiles["index.md"] + "- [Ship](tasks/ship.md)\n",
		changed: trFiles[changed] + "\n2. Stop it.\n", "notes/Планы на лето.md": trFiles["notes/Планы на лето.md"]}
	assert.Equal(t, want, trRead(t, dir), "a removed concept's file is gone, a path the archive does not carry is not looked at")
	_, err := os.Stat(filepath.Join(dir, "tasks"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "the directory the removal left empty goes")
	for name := range map[string]bool{"notes/Планы на лето.md": true} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		require.NoError(t, err)
		assert.True(t, info.ModTime().Equal(old), "%s: a file whose bytes did not change is not written again", name)
	}
	doc := trDoc(t, out.stdout)
	assert.Equal(t, map[string]any{"slug": "own", "since": float64(42), "cursor": float64(77), "changed": float64(4), "written": float64(2),
		"removed": float64(1), "whole_bundle": false, "dir": dir, "vectors": map[string]any{"written": float64(0)}}, doc)
}

// The directory rule runs before the request — a directory that is not empty is refused with nothing written
// — and --vectors, which the route does not carry, is refused before it too.
func TestTransferExportRefusesBeforeTheRequest(t *testing.T) {
	s := newTRServer(t, nil)
	trClient(t, s)
	dir := trDir(t, map[string]string{"mine.txt": "a file of the person's"})
	code, out := runArgs(t, "export", "--slug", "own", "--dir", dir)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "capsa: directory is not empty")
	assert.Contains(t, out.stderr, "rerun with --yes to write into it")
	assert.Equal(t, 0, s.seen().requests, "refused before any request")

	code, out = runArgs(t, "export", "--slug", "own", "--dir", dir, "--vectors")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "--vectors needs the database")
	assert.Equal(t, 0, s.seen().requests)
	assert.Equal(t, map[string]string{"mine.txt": "a file of the person's"}, trRead(t, dir), "nothing was written")

	s.setExport(t, trExportEntries(t, service.ExportHead{Cursor: 1, Removed: []string{}}, trFiles, "tasks/ship.md")...)
	code, out = runArgs(t, "export", "--slug", "own", "--dir", dir, "--yes")
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, 1, s.seen().requests)
	assert.Equal(t, "a file of the person's", trRead(t, dir)["mine.txt"], "--yes replaces the files of the same name and touches nothing else")
}

// An archive that is not what the route answers is refused with nothing more written, and a name of the
// archive directs no write outside the directory.
func TestTransferExportRefusesNotTheRoute(t *testing.T) {
	head := trHead(t, service.ExportHead{Cursor: 1, Removed: []string{}})
	for _, row := range []struct {
		name     string
		entries  []trEntry
		standing []string // what was written before the refusal
	}{
		{"a link entry", []trEntry{head, trFile("a.md", "A"), trLink("b.md")}, []string{"a.md"}},
		{"a directory entry", []trEntry{head, {name: "notes/", typ: tar.TypeDir}}, nil},
		{"a name outside the directory", []trEntry{head, trFile("a.md", "A"), trFile("../escape.md", "out")}, []string{"a.md"}},
		{"an absolute name", []trEntry{head, trFile("/escape.md", "out")}, nil},
		{"a name with a part that goes up", []trEntry{head, trFile("notes/../../escape.md", "out")}, nil},
		{"no entry of its own first", []trEntry{trFile("index.md", "x")}, nil},
		{"the export's entry again", []trEntry{head, trFile(apiExportMeta, "{}")}, nil},
		{"a file that is not a concept's", []trEntry{head, trFile("assets/logo.txt", "x")}, nil},
		{"index.md missing", []trEntry{head, trFile("a.md", "A")}, []string{"a.md"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			s := newTRServer(t, nil)
			s.setExport(t, row.entries...)
			trClient(t, s)
			parent := t.TempDir()
			code, out := runArgs(t, "export", "--slug", "own", "--dir", filepath.Join(parent, "out"))
			assert.Equal(t, exitFail, code, out.stdout)
			assert.Contains(t, out.stderr, "export: the archive is not an export's")
			assert.Empty(t, out.stdout, "no document")
			standing := map[string]string{}
			for _, name := range row.standing {
				standing[name] = "A"
			}
			assert.Equal(t, standing, trRead(t, filepath.Join(parent, "out")))
			assert.Empty(t, trRead(t, parent)["escape.md"], "nothing outside the directory")
		})
	}
}

// What is not an export's archive at all — another content type, a status that is not success, a stream that
// was cut — is refused the same way, and a body that is not the door's says nothing.
func TestTransferExportRefusesOtherAnswers(t *testing.T) {
	whole := trArchive(t, trHead(t, service.ExportHead{Cursor: 1, Removed: []string{}}), trFile("index.md", "x"))
	for _, row := range []struct {
		name   string
		answer func(w http.ResponseWriter, _ *trServer)
		want   string
	}{
		{"a stream that was cut", trBody(apiMIME, whole[:len(whole)-9]), "the archive is not an export's"},
		{"another content type", trAnswers(http.StatusOK, "application/json", `{"detail":"not here"}`), "not an export's archive"},
		{"an unknown bundle", trAnswers(http.StatusNotFound, "application/json", `{"detail":"capsa: bundle not found"}`), "export: capsa: bundle not found"},
		{"a body that is not the door's", trAnswers(http.StatusInternalServerError, "text/plain", "boom"), "the server answers 500 Internal Server Error"},
	} {
		t.Run(row.name, func(t *testing.T) {
			s := newTRServer(t, row.answer)
			trClient(t, s)
			dir := filepath.Join(t.TempDir(), "out")
			code, out := runArgs(t, "export", "--slug", "own", "--dir", dir)
			assert.Equal(t, exitFail, code, out.stdout)
			assert.Contains(t, out.stderr, row.want)
			assert.NotContains(t, out.stderr, "boom")
			assert.Empty(t, out.stdout)
		})
	}
}

// A refusal of the export's entry — a removed path that is not a concept's — ends the export before anything
// is removed.
func TestTransferExportRefusesTheEntry(t *testing.T) {
	s := newTRServer(t, nil)
	s.setExport(t, trHead(t, service.ExportHead{Cursor: 1, Removed: []string{"../../outside"}}), trFile("index.md", "x"))
	trClient(t, s)
	code, out := runArgs(t, "export", "--slug", "own", "--dir", filepath.Join(t.TempDir(), "out"), "--since", "0")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "names a path that is not a concept's")
	assert.Empty(t, out.stdout)
}

// trCloser is the directory of an export's files as the tests of its close need it: answering what the test gives.
type trCloser struct{ err error }

func (c trCloser) Close() error { return c.err }

// errTRArchive stands for an export's own error and errTRRoot for a directory's that does not close.
var (
	errTRArchive = errors.New("the archive is not an export's")
	errTRRoot    = errors.New("the directory did not close")
)

// The close of the directory ends an export over HTTP: a root that closes leaves what the export answered, and a
// root that does not close fails it — `export:` before the close's error, alone after a good export and beside
// the export's own after one that failed already, both found in the answer.
func TestTransferExportFailsWhenTheDirectoryDoesNotClose(t *testing.T) {
	for _, row := range []struct {
		name  string
		own   error  // what the export answered before the close
		root  error  // what the root's close answers
		want  string // the export's answer; empty is success
		holds []error
	}{
		{"a root that closes, a good export", nil, nil, "", nil},
		{"a root that closes, an export that failed", errTRArchive, nil, errTRArchive.Error(), []error{errTRArchive}},
		{"a root that does not close, a good export", nil, errTRRoot, "export: " + errTRRoot.Error(), []error{errTRRoot}},
		{"a root that does not close, an export that failed", errTRArchive, errTRRoot,
			errTRArchive.Error() + "\nexport: " + errTRRoot.Error(), []error{errTRArchive, errTRRoot}},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := closeExport(row.own, trCloser{err: row.root})
			if row.want == "" {
				assert.NoError(t, got)
				return
			}
			require.Error(t, got)
			assert.Equal(t, row.want, got.Error())
			for _, want := range row.holds {
				assert.ErrorIs(t, got, want)
			}
		})
	}
}

// The client of the API follows no redirect: a 307 or a 308 from the server is the error, naming the status
// and the scheme and host the Location names — its path and query never — and the listener named receives
// nothing, so the request's body is sent nowhere twice. The bearer reaches no error.
func TestRemoteFollowsNoRedirect(t *testing.T) {
	next := newTRServer(t, nil) // the address the Location names: it must receive nothing
	location := next.URL + "/elsewhere/own/import?prune=true"
	for _, row := range []struct {
		name   string
		status int
	}{
		{"an import is redirected with a 307", http.StatusTemporaryRedirect},
		{"an import is redirected with a 308", http.StatusPermanentRedirect},
	} {
		t.Run(row.name, func(t *testing.T) {
			s := newTRServer(t, func(w http.ResponseWriter, _ *trServer) {
				w.Header().Set("Location", location)
				w.WriteHeader(row.status)
			})
			trClient(t, s)
			code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own")
			assert.Equal(t, exitFail, code)
			assert.Contains(t, out.stderr, "the server answers "+strconv.Itoa(row.status)+" "+http.StatusText(row.status))
			assert.Contains(t, out.stderr, "a redirect is not followed")
			assert.Contains(t, out.stderr, next.URL, "the scheme and host the Location names")
			assert.NotContains(t, out.stderr, "/elsewhere", "the path and the query are never named")
			assert.NotContains(t, out.stderr, "prune=true")
			assert.NotContains(t, out.stderr, trToken)
			assert.Equal(t, 1, s.seen().requests, "the server answered alone")
			assert.Equal(t, 0, next.seen().requests, "the listener named receives nothing: the body is sent nowhere twice")
			assert.Empty(t, out.stdout, "a refusal prints no document")
		})
	}
	t.Run("an export is redirected with a 307", func(t *testing.T) {
		s := newTRServer(t, func(w http.ResponseWriter, _ *trServer) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusTemporaryRedirect)
		})
		trClient(t, s)
		code, out := runArgs(t, "export", "--slug", "own", "--dir", filepath.Join(t.TempDir(), "out"))
		assert.Equal(t, exitFail, code)
		assert.Contains(t, out.stderr, "export: the server answers 307 Temporary Redirect and names "+next.URL)
		assert.Equal(t, 0, next.seen().requests)
		assert.Empty(t, out.stdout)
	})
}

// The wait for the response's headers is the client's own: a server that writes none is left by the wait,
// and the error names it. This test runs for the client's whole thirty seconds — the bound is the code's
// own, not a knob — and is idle otherwise; the assert is a lower bound, so a slow machine cannot break it.
func TestRemoteBoundsTheHeaderWait(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-release // the stand-in holds the request, writing no headers, until the test ends: the client leaves at its header wait alone
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	clearSettings(t)
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	t.Setenv(serverEnv, srv.URL)
	t.Setenv(tokenEnv, trToken)
	started := time.Now()
	code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL is not reached")
	assert.Contains(t, out.stderr, "timeout awaiting response headers")
	assert.NotContains(t, out.stderr, trToken)
	assert.Empty(t, out.stdout, "a refusal prints no document")
	assert.GreaterOrEqual(t, time.Since(started), apiHeaderWait, "the call ended before the header wait")
}

// A success is the answer it was: the client that refuses a redirect reads the route's documents as before.
func TestRemoteReadsASuccessAsBefore(t *testing.T) {
	s := newTRServer(t, nil)
	s.setExport(t, trExportEntries(t, service.ExportHead{Cursor: 7, Removed: []string{}}, trFiles, "tasks/ship.md")...)
	trClient(t, s)
	code, out := runArgs(t, "import", "--dir", trDir(t, trFiles), "--slug", "own")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, len(trFiles), trDoc(t, out.stdout)["created"])
	dir := filepath.Join(t.TempDir(), "out")
	code, out = runArgs(t, "export", "--slug", "own", "--dir", dir)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, map[string]string{"tasks/ship.md": trFiles["tasks/ship.md"], "index.md": trFiles["index.md"]}, trRead(t, dir))
	assert.EqualValues(t, 7, trDoc(t, out.stdout)["cursor"])
}
