package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/fetch"
	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The tests of memory_attach. A URL is never outside: a file comes from a server of the test's own on the
// loopback, and the loopback is refused by default — so a test that fetches names the fixture's address in
// CAPSA_FETCH_ALLOW, as an administrator would.

// attachBytes is a file a reader takes: plain text.
var attachBytes = []byte("The harbour lights are on from the first of November.\n\nThe ferry leaves at six.\n")

// fileServer is a server of the test's own answering the file under its name.
func fileServer(t *testing.T, name string, body []byte) *httptest.Server {
	t.Helper()
	// The type is the name's, as a static server's is: the bytes decide first, and a reader may consult it.
	kind := mime.TypeByExtension(filepath.Ext(name))
	if kind == "" {
		kind = "application/octet-stream"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// hostOf is a server's host alone, as CAPSA_FETCH_ALLOW names an address.
func hostOf(srv *httptest.Server) string {
	host, _, err := net.SplitHostPort(srv.URL[len("http://"):])
	if err != nil {
		return srv.URL[len("http://"):]
	}
	return host
}

// attachServer is the fixture's server with memory_attach's two settings: the addresses it may fetch from
// and the roots it may read from. The seam counts the paths it is asked to open.
func (f *fixture) attachServer(t *testing.T, allowed string, roots ...string) (*Server, *atomic.Int32) {
	t.Helper()
	allow, err := httpx.ParseTrustedProxies(allowed)
	require.NoError(t, err)
	srv := New(f.svc, &Options{Version: testVersion, FetchAllow: allow, FileRoots: roots})
	var opened atomic.Int32
	srv.openFile = func(p string, r []string) (*os.File, string, error) {
		opened.Add(1)
		return fetch.Open(p, r)
	}
	return srv, &opened
}

// fileOf is the `file` of a memory_attach answer.
func fileOf(t *testing.T, got map[string]any) map[string]any {
	t.Helper()
	file, ok := got["file"].(map[string]any)
	require.True(t, ok, "the answer carries file: %v", got)
	return file
}

// takeMs takes the reading's milliseconds out of the figures of a text, after asking that they are there: a
// whole count, not negative. Two readings are never the same, so two are compared by every other figure.
func takeMs(t *testing.T, figures map[string]any) {
	t.Helper()
	ms, ok := figures["ms"].(float64)
	require.True(t, ok, "the figures of a text carry ms: %v", figures)
	require.GreaterOrEqual(t, ms, float64(0), "the figures of a text carry ms: %v", figures)
	require.False(t, ms != math.Trunc(ms), "ms is a whole count: %v", ms)
	delete(figures, "ms")
}

// seed makes the fixture's bundle stand: a file goes into a bundle that stands.
func (f *fixture) seed(t *testing.T) {
	t.Helper()
	f.put(t, testCompany, "seed/one", "---\ntype: Note\n---\nOne")
}

// A Document made by memory_attach by its URL is the door's: the same source under the same two keys, the
// same figures of the text and the same chunks — the tool is no second way to make a Document.
func TestAttachIsTheDoor(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	src := fileServer(t, "harbour.txt", attachBytes)
	srv, _ := f.attachServer(t, hostOf(src))
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}

	got := e.must(toolAttach, `{"bundle":"`+testCompany+`","url":"`+src.URL+`/harbour.txt"}`)
	assert.Equal(t, testCompany, got["bundle"])
	file := fileOf(t, got)
	assert.Equal(t, "harbour", file["path"])
	assert.EqualValues(t, 1, file["version"])
	assert.EqualValues(t, len(attachBytes), file["bytes"])
	sum := sha256.Sum256(attachBytes)
	assert.Equal(t, hex.EncodeToString(sum[:]), file["sha256"])
	assert.EqualValues(t, len(attachBytes), fileOf(t, got)["bytes"])

	// The door: the same bytes under another name.
	door, err := f.svc.PutFile(t.Context(), f.token(t, tokenWriter), testCompany, "harbour-door.txt", "", "text/plain", int64(len(attachBytes)), bytes.NewReader(attachBytes))
	require.NoError(t, err)
	assert.Equal(t, door.SHA256, file["sha256"])
	assert.EqualValues(t, door.Chunks, file["chunks"])
	raw, err := json.Marshal(door.Text)
	require.NoError(t, err)
	var text map[string]any
	require.NoError(t, json.Unmarshal(raw, &text))
	// The figures of a text carry its reading's milliseconds — a clock's, never the same twice: each side is asked
	// for its own, and the door and the tool are compared by every other figure.
	takeMs(t, text)
	figures, ok := file["text"].(map[string]any)
	require.True(t, ok, "the answer carries file.text: %v", file)
	takeMs(t, figures)
	assert.Equal(t, text, file["text"])

	// The concept: a Document with the two keys of its source.
	c, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, "harbour")
	require.NoError(t, err)
	assert.Contains(t, c.Content, okf.SourceSHAKey+": "+door.SHA256)
	assert.Contains(t, c.Content, okf.SourceReaderKey+": "+door.Text.Reader)
	assert.Equal(t, "Document", c.Type)
}

// `url` and `path` together, and none of the three, are invalid: the schema could not refuse them; bytes
// under no name are too — the path is the file's name under the bundle.
func TestAttachOneSourceAlone(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	srv, opened := f.attachServer(t, "", t.TempDir())
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
	root := t.TempDir()
	encoded := base64.StdEncoding.EncodeToString(attachBytes)

	for args, want := range map[string]string{
		`{"bundle":"` + testCompany + `","url":"https://example.com/a.txt","path":"` + filepath.Join(root, "a.txt") + `"}`: "url and path together: a file comes in by one of the three",
		`{"bundle":"` + testCompany + `","url":"https://example.com/a.txt","content_base64":"` + encoded + `"}`:            "url and content_base64 together: a file comes in by one of the three",
		`{"bundle":"` + testCompany + `"}`:                                    "neither url, path nor content_base64: a file comes in by one of the three",
		`{"bundle":"` + testCompany + `","content_base64":"` + encoded + `"}`: "content_base64 without path: the file's name under the bundle is required",
	} {
		text := e.fails(toolAttach, args)
		assert.Contains(t, text, "Error: "+toolAttach+": "+want, args)
	}
	assert.EqualValues(t, 0, opened.Load(), "no path is resolved on an invalid call")
	// Nothing was stored.
	_, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, "a")
	assert.ErrorIs(t, err, service.ErrNotFound)
}

// Bytes are an asset, by the service's one way: the same figures under `file`, the asset's row beside them,
// the concept of the type Asset with the file's facts in its frontmatter. With bytes the path is the file's
// name under the bundle: no file is opened under a root. A body that is not base64 is invalid, no store set
// refuses by name, and a token restricted to another bundle writes nothing — nothing is stored on either.
func TestAttachBytesAreAnAsset(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	f.svc.SetFileDir(t.TempDir())
	srv, opened := f.attachServer(t, "", t.TempDir())
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
	encoded := base64.StdEncoding.EncodeToString(attachBytes)
	sum := sha256.Sum256(attachBytes)
	hash := hex.EncodeToString(sum[:])

	got := e.must(toolAttach, `{"bundle":"`+testCompany+`","path":"harbour/notes.txt","content_base64":"`+encoded+`","mime_type":"text/plain","title":"The notes"}`)
	file := fileOf(t, got)
	assert.Equal(t, "harbour/notes", file["path"])
	assert.EqualValues(t, 1, file["version"])
	assert.Nil(t, file["sha256"], "the hash of a source is a Document's alone: %v", file)
	row, ok := file["asset"].(map[string]any)
	require.True(t, ok, "the answer carries the asset's row: %v", file)
	assert.Equal(t, hash, row["sha256"])
	assert.Equal(t, store.AssetRead, row["state"])
	assert.Equal(t, store.AssetUpload, row["kind"])
	assert.EqualValues(t, len(attachBytes), row["size"])
	assert.EqualValues(t, 0, opened.Load(), "the path of bytes is their name: no file is opened under a root")
	c, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, "harbour/notes")
	require.NoError(t, err)
	assert.Equal(t, okf.AssetType, c.Type)
	assert.Equal(t, "The notes", c.Title)
	assert.Contains(t, c.Content, okf.AssetSHAKey+": "+hash)

	text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","path":"odd.txt","content_base64":"%%% not base64"}`)
	assert.Contains(t, text, "Error: "+toolAttach+": content_base64 is not base64")

	bare := service.New(f.repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	none := &endpoint{t: t, url: served(t, New(bare, &Options{Version: testVersion})), token: f.plain[tokenWriter]}
	text = none.fails(toolAttach, `{"bundle":"`+testCompany+`","path":"bare.txt","content_base64":"`+encoded+`"}`)
	assert.Contains(t, text, "Error: "+toolAttach+": "+filestore.ErrNoStore.Error())

	f.put(t, opsBundle, "ops/one", "---\ntype: Note\n---\nOne")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead, store.ScopeWrite}, []string{opsBundle})
	require.NoError(t, err)
	foreign := &endpoint{t: t, url: served(t, srv), token: restricted}
	text = foreign.fails(toolAttach, `{"bundle":"`+testCompany+`","path":"odd.txt","content_base64":"`+encoded+`"}`)
	assert.Contains(t, text, "memory_whoami lists the bundles")
	for _, p := range []string{"odd", "bare"} {
		_, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, p)
		assert.ErrorIs(t, err, service.ErrNotFound, "nothing of a refused call is stored: %s", p)
	}
}

// The rights are asked before a path is resolved: a read-scoped token is refused and the path is never
// opened — the seam counts —, and a write-scoped token with no root named is refused by name.
func TestAttachRightsBeforeThePath(t *testing.T) {
	f := newFixture(t)
	root := t.TempDir()
	file := filepath.Join(root, "notes.txt")
	require.NoError(t, os.WriteFile(file, attachBytes, 0o600))
	srv, opened := f.attachServer(t, "", root)
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenReader]}

	text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","path":"`+file+`"}`)
	assert.Contains(t, text, `no "write" scope`)
	assert.EqualValues(t, 0, opened.Load(), "the path is never resolved before the rights")

	// No root named: the refusal names the setting, and nothing is read.
	bare, _ := f.attachServer(t, "")
	e2 := &endpoint{t: t, url: served(t, bare), token: f.plain[tokenWriter]}
	text = e2.fails(toolAttach, `{"bundle":"`+testCompany+`","path":"`+file+`"}`)
	assert.Contains(t, text, fetch.EnvRoots)
}

// A path under a root is stored, with the title asked for; a traversal out and a link out are refused.
func TestAttachPathUnderARoot(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	root := t.TempDir()
	inner := filepath.Join(root, "notes")
	require.NoError(t, os.Mkdir(inner, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(inner, "notes.txt"), attachBytes, 0o600))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outside, attachBytes, 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "link.txt")))
	srv, _ := f.attachServer(t, "", root)
	e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}

	got := e.must(toolAttach, `{"bundle":"`+testCompany+`","path":"`+filepath.Join(inner, "notes.txt")+`","title":"The notes"}`)
	file := fileOf(t, got)
	assert.Equal(t, "notes/notes", file["path"])
	sum := sha256.Sum256(attachBytes)
	assert.Equal(t, hex.EncodeToString(sum[:]), file["sha256"])
	c, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, "notes/notes")
	require.NoError(t, err)
	assert.Equal(t, "The notes", c.Title)

	for name, p := range map[string]string{
		"a traversal": filepath.Join(root, "..", filepath.Base(outside), "..", filepath.Base(outside)),
		"a link out":  filepath.Join(root, "link.txt"),
	} {
		text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","path":"`+p+`"}`)
		assert.Contains(t, text, "Error: "+toolAttach+": the file by its path: capsa: the path is not a file under a root", name)
	}
}

// The refusals of a fetch are carried with what to do next: a loopback not allowed names CAPSA_FETCH_ALLOW;
// a format no reader takes names the readers; a size past the bound names CAPSA_FILE_MAX_MB. Nothing is stored.
func TestAttachRefusalsAreCarried(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	src := fileServer(t, "harbour.txt", attachBytes)

	t.Run("loopback", func(t *testing.T) {
		srv, _ := f.attachServer(t, "")
		e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
		// `localhost` stands for the fixture's loopback address, so the refusal's text is asked to name the host
		// and the rule alone: the address the server's resolver answered never reaches the answer — it is read
		// in the transcript, where the text that named the host reads too.
		_, port, err := net.SplitHostPort(src.URL[len("http://"):])
		require.NoError(t, err)
		text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","url":"http://localhost:`+port+`/harbour.txt"}`)
		assert.Contains(t, text, "Error: "+toolAttach+": the file by its URL: localhost resolves to an address that is loopback and is refused; "+fetch.EnvAllow)
		assert.NotContains(t, text, "127.0.0.1", "the resolved address is not in the answer")
		assert.NotContains(t, text, "::1", "the resolved address is not in the answer")
	})
	t.Run("no reader", func(t *testing.T) {
		odd := fileServer(t, "odd.rar", []byte("Rar!\x1a\x07\x00 rest"))
		srv, _ := f.attachServer(t, hostOf(odd))
		e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
		text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","url":"`+odd.URL+`/odd.rar"}`)
		assert.Contains(t, text, service.ErrUnsupportedFile.Error())
		assert.Contains(t, text, "taken are")
	})
	t.Run("over the bound", func(t *testing.T) {
		big := fileServer(t, "big.txt", bytes.Repeat([]byte("a"), 2048))
		svc := service.New(f.repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{FileMaxBytes: 1024})
		allow, err := httpx.ParseTrustedProxies(hostOf(big))
		require.NoError(t, err)
		srv := New(svc, &Options{Version: testVersion, FetchAllow: allow})
		e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
		text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","url":"`+big.URL+`/big.txt"}`)
		assert.Contains(t, text, "CAPSA_FILE_MAX_MB is the bound")
	})
	_, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, "harbour")
	assert.True(t, errors.Is(err, service.ErrNotFound), "nothing of a refused call is stored: %v", err)
}

// A token restricted to another bundle writes nothing, as on every write: the bundle answers as unknown.
func TestAttachBundleRestriction(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	f.put(t, opsBundle, "ops/one", "---\ntype: Note\n---\nOne")
	src := fileServer(t, "harbour.txt", attachBytes)
	srv, _ := f.attachServer(t, hostOf(src))
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead, store.ScopeWrite}, []string{opsBundle})
	require.NoError(t, err)
	e := &endpoint{t: t, url: served(t, srv), token: restricted}
	text := e.fails(toolAttach, `{"bundle":"`+testCompany+`","url":"`+src.URL+`/harbour.txt"}`)
	assert.Contains(t, text, "memory_whoami lists the bundles")
}

// documentWithoutSource makes slug hold a Document without its source: the file stored through the door in
// another bundle, and that Document's file — as the store holds it — imported from a directory without
// files/<sha256>. It is the state the import's line tells a person to mend through the door.
func documentWithoutSource(t *testing.T, f *fixture, slug, name string) {
	t.Helper()
	tok := f.token(t, tokenWriter)
	_, err := f.svc.CreateBundle(t.Context(), "test", opsBundle, "Ops", "")
	require.NoError(t, err)
	_, err = f.svc.PutFile(t.Context(), tok, opsBundle, name, "", "text/plain", int64(len(attachBytes)), bytes.NewReader(attachBytes))
	require.NoError(t, err)
	v, err := f.svc.GetConcept(t.Context(), tok, opsBundle, strings.TrimSuffix(name, path.Ext(name)))
	require.NoError(t, err)
	dir := t.TempDir()
	file := filepath.Join(dir, strings.TrimSuffix(name, path.Ext(name))+".md")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(v.Content), 0o600))
	st, err := f.svc.ImportBundle(t.Context(), "import", dir, slug, false, false)
	require.NoError(t, err)
	require.Equal(t, 1, st.SourcesMissing, "the Document stands without its source")
}

// The same file attached again over a Document that stands without its source is a change: the answer names
// the new version and the feed names the write by the Document's path. Over a Document that holds its source
// it is no change, as it was.
func TestAttachAgainOverADocumentWithoutItsSourceIsAChange(t *testing.T) {
	for _, tc := range []struct {
		name    string
		held    bool
		version float64
		fed     int
	}{
		{name: "a Document holding its source", held: true, version: 1},
		{name: "a Document whose source the store does not hold", version: 2, fed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.seed(t)
			root := t.TempDir()
			file := filepath.Join(root, "notes.txt")
			require.NoError(t, os.WriteFile(file, attachBytes, 0o600))
			srv, _ := f.attachServer(t, "", root)
			e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
			args := `{"bundle":"` + testCompany + `","path":"` + file + `"}`
			if tc.held {
				e.must(toolAttach, args)
			} else {
				documentWithoutSource(t, f, testCompany, "notes.txt")
			}
			cursor, err := f.svc.FeedHead(t.Context(), testCompany)
			require.NoError(t, err)

			stored := fileOf(t, e.must(toolAttach, args))
			assert.Equal(t, "notes", stored["path"])
			assert.EqualValues(t, tc.version, stored["version"], "the version the answer names")

			fed := e.must("memory_changes", `{"bundle":"`+testCompany+`","since":`+strconv.FormatInt(cursor, 10)+`}`)
			changes, _ := fed["changes"].([]any)
			require.Len(t, changes, tc.fed, "the feed since the cursor: %v", fed)
			if tc.fed > 0 {
				row, _ := changes[0].(map[string]any)
				assert.Equal(t, store.ActionConceptPut, row["kind"])
				assert.Equal(t, "notes", row["path"])
			}
		})
	}
}
