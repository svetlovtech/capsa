package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/filetext"
)

// watchSources is a folder's files of the readers' formats, by the bytes' own formats.
var watchSources = map[string]string{
	"notes/n.txt":    "a note in plain text\n",
	"pages/p.html":   "<!DOCTYPE html>\n<html><body>p</body></html>\n",
	"pics/a.png":     "\x89PNG\r\n\x1a\n\x00\x00",
	"specs/spec.pdf": "%PDF-1.7\n1 0 obj\n",
}

// watchSourcesOf is a watch against the stand, made as the command makes it.
func watchSourcesOf(t *testing.T, st *watchStand) *watch {
	t.Helper()
	w, err := newWatch(st.dir, "kb", &remote{base: st.srv.URL, token: watchToken}, false, watchInterval, "")
	require.NoError(t, err)
	return w
}

// The walk takes a file of every format a reader takes, by the extension the readers' table names on a
// disk — the list is asked of the table, and the test repeats none of it — and nothing else: a file of
// another type is nobody's, a name with .conflict. before its extension is never the watch's, and a link
// is no file of the folder's.
func TestWatchWalkTakesTheReadersFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"specs/spec.pdf": []byte("%PDF-1.7\n1 0 obj\n"),
		"pics/a.png":     []byte("\x89PNG\r\n\x1a\n\x00\x00"),
		"docs/d.docx":    []byte("PK\x03\x04word/document.xml"),
		"notes/n.txt":    []byte("a note in plain text\n"),
		"pages/p.html":   []byte("<!DOCTYPE html>\n<html><body>p</body></html>\n"),
		"pics/a.JPG":     []byte("\xff\xd8\xff\xe0"),
	}
	never := []string{"archive.zip", "docs/d.doc", "specs/spec.conflict.pdf", "link.pdf", ".hidden.pdf"}
	for name, data := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
	}
	for _, name := range never[:2] {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("%PDF-1.7\n"), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".hidden.pdf"), []byte("%PDF-1.7\n"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(dir, "specs", "spec.pdf"), filepath.Join(dir, "link.pdf")))

	s, err := walkFolder(dir, nil)
	require.NoError(t, err)
	assert.Empty(t, s.unread)
	for name, data := range files {
		assert.Equal(t, sourceFile{sum: sumOfBytes(data), size: int64(len(data))}, s.srcs[name], name)
	}
	for _, name := range never {
		assert.Zero(t, s.srcs[name], "%s is not the watch's", name)
	}
	assert.Empty(t, s.sums, "a source is no concept's file")

	// Every extension the readers name is taken: the folder holds one file of each.
	dir = t.TempDir()
	for _, ext := range filetext.Extensions() {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "f."+ext), []byte("x"), 0o600))
	}
	s, err = walkFolder(dir, nil)
	require.NoError(t, err)
	assert.Len(t, s.srcs, len(filetext.Extensions()), "the walk keeps no list of its own")
}

// A source is hashed anew only when its size or its time of modification differs from the last walk's,
// and at the first walk of a run; between, the walk takes the hash it took. A pass comes every interval,
// and a folder of large files would be read whole each time.
//
// The times are the test's. A write leaves the clock's own time on a file, and two writes inside one tick
// of the clock leave one time: the stamps are set by hand, whole seconds apart, and no clock is asked.
func TestWatchHashesASourceOnlyWhenItMoved(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "specs", "spec.pdf")
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
	written := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)
	rewritten := written.Add(2 * time.Second)
	write := func(data string, at time.Time) {
		require.NoError(t, os.WriteFile(name, []byte(data), 0o600))
		require.NoError(t, os.Chtimes(name, at, at))
	}
	write("%PDF-1.7\nfirst\n", written)
	opens := 0
	own := openSource
	openSource = func(rt *os.Root, rel string) (*os.File, error) {
		opens++
		return rt.Open(rel)
	}
	t.Cleanup(func() { openSource = own })

	var cache sourceCache
	first, err := walkFolder(dir, &cache)
	require.NoError(t, err)
	second, err := walkFolder(dir, &cache)
	require.NoError(t, err)
	assert.Equal(t, 1, opens, "a source unchanged between two walks is opened once")
	assert.Equal(t, first.srcs, second.srcs)

	// The same count and a new time: hashed again, and the hash is the new bytes'.
	write("%PDF-1.7\nother\n", rewritten)
	third, err := walkFolder(dir, &cache)
	require.NoError(t, err)
	assert.Equal(t, 2, opens)
	require.Len(t, third.srcs, 1)
	assert.Equal(t, sumOfBytes([]byte("%PDF-1.7\nother\n")), third.srcs["specs/spec.pdf"].sum)

	// Another count is hashed again without a new time: the stamp of the write before is set again on
	// purpose, so the count alone is what moved.
	write("%PDF-1.7\nthird, longer\n", rewritten)
	_, err = walkFolder(dir, &cache)
	require.NoError(t, err)
	assert.Equal(t, 3, opens)

	// The first walk of a run has no cache: every source is read.
	_, err = walkFolder(dir, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, opens)
}

// A source goes to the store through the file's door: one request a file, in the walk's order, the bytes
// as the whole body, the type by the extension, and the concept's path is the file's without its
// extension. The text the door read comes back beside the source at the next pass, and the pass after
// sends nothing: the source is held by the state as a Markdown file is. A dry run counts the sources
// among what would be sent and sends nothing.
func TestWatchSendsASourceByTheFilesDoor(t *testing.T) {
	st := watchSetup(t)
	st.put(t, watchSources)
	statePath := st.statePath()

	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 6 sent, 0 unchanged, 0 failed, ")

	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 6 sent, 0 unchanged, 0 failed, ")
	files := st.door.filesOf()
	require.Len(t, files, 4, "one request a file")
	want := []struct{ name, ctype, data string }{
		{"notes/n.txt", "text/plain", "a note in plain text\n"},
		{"pages/p.html", "text/html", "<!DOCTYPE html>\n<html><body>p</body></html>\n"},
		{"pics/a.png", "image/png", "\x89PNG\r\n\x1a\n\x00\x00"},
		{"specs/spec.pdf", "application/pdf", "%PDF-1.7\n1 0 obj\n"},
	}
	for i, w := range want {
		assert.Equal(t, w.name, files[i].name, "in the walk's order")
		assert.Equal(t, w.data, files[i].data, "the bytes as the whole body")
		assert.True(t, strings.HasPrefix(files[i].ctype, w.ctype), "%s came as %q", w.name, files[i].ctype)
	}
	state, ok := stateOf(t, statePath)
	require.True(t, ok)
	for name := range watchSources {
		assert.Equal(t, st.sumOf(t, name), state.Files[name], "the state holds a source as a Markdown file")
	}

	// The text the door read comes back beside its source; then nothing goes either way.
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: from the store 4 written, ")
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 10 unchanged, 0 failed, ")
	for name := range watchSources {
		text, err := os.ReadFile(filepath.Join(st.dir, filepath.FromSlash(strings.TrimSuffix(name, filepath.Ext(name))+".md")))
		require.NoError(t, err, "the concept's file is beside the source, under the name without its extension")
		assert.Contains(t, string(text), "# Read from "+name)
	}
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: 0 sent, 10 unchanged, 0 failed, ")
	st.close()
	assert.Len(t, st.door.filesOf(), 4, "a source the state holds is not sent again")
}

// A source that moved between the walk and the send sends nothing: the file is the next pass's.
func TestWatchSendsNothingOfASourceThatMoved(t *testing.T) {
	st := watchSetup(t)
	st.put(t, watchSources)
	w := watchSourcesOf(t, st)
	w.afterWalk = func() { st.put(t, map[string]string{"specs/spec.pdf": "%PDF-1.7\nsaved in flight\n"}) }
	_, err := w.pass(context.Background(), false)
	require.True(t, errors.Is(err, errSourceMoved), "%v", err)
	st.close()
	assert.Len(t, st.door.filesOf(), 3, "the sources before it went; the one that moved did not")
	_, ok := stateOf(t, st.statePath())
	assert.False(t, ok, "a pass a source moved under writes no state")
}

// A refusal by name is said once with its status and is not a stop: the state remembers the hash as
// refused, the pass goes on, and the file is sent again when its bytes change.
func TestWatchSaysASourcesRefusalOnce(t *testing.T) {
	for _, status := range []int{http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity, http.StatusBadRequest} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			st := watchSetup(t)
			st.put(t, watchSources)
			st.door.refuseFile("specs/spec.pdf", status)
			code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitOK, code, out.stderr)
			assert.Contains(t, out.stderr, "watch kb: 6 sent, 0 unchanged, 0 failed, 1 refused, ")
			assert.Contains(t, out.stderr, "watch kb: specs/spec.pdf: the file's door answers "+strconv.Itoa(status)+", ")
			state, ok := stateOf(t, st.statePath())
			require.True(t, ok, "the pass goes on: its state is written")
			assert.Equal(t, st.sumOf(t, "specs/spec.pdf"), state.Refused["specs/spec.pdf"])
			assert.NotContains(t, state.Files, "specs/spec.pdf")

			// Not sent again while the bytes stand, and not said again.
			code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitOK, code, out.stderr)
			assert.Contains(t, out.stderr, "watch kb: 0 sent, 9 unchanged, 0 failed, ")
			assert.NotContains(t, out.stderr, "the file's door answers")

			// The bytes changed: sent again — and refused again, by name.
			st.put(t, map[string]string{"specs/spec.pdf": "%PDF-1.7\n1 0 obj\n2 0 obj\n"})
			code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitOK, code, out.stderr)
			assert.Contains(t, out.stderr, "1 sent, 8 unchanged, 0 failed, 1 refused, ")
			files := st.door.filesOf()
			require.Len(t, files, 5, "the other sources once, this one as often as its bytes changed")
			assert.Equal(t, "%PDF-1.7\n1 0 obj\n2 0 obj\n", files[4].data)
			state, _ = stateOf(t, st.statePath())
			assert.Equal(t, st.sumOf(t, "specs/spec.pdf"), state.Refused["specs/spec.pdf"], "refused round-trips: %v", state.Refused)
			st.close()
		})
	}
}

// A source the file's door fails to store — the server's own failure — is not marked sent: the next pass
// sends it again, the same bytes. A refused one is not (the test above).
func TestWatchSendsAFailedSourceAgain(t *testing.T) {
	st := watchSetup(t)
	st.put(t, watchSources)
	st.door.refuseFile("specs/spec.pdf", http.StatusServiceUnavailable)
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "the file's door refuses specs/spec.pdf with 503")
	_, ok := stateOf(t, st.statePath())
	assert.False(t, ok, "a failed source writes no state")

	st.door.refuseFile("specs/spec.pdf", http.StatusCreated)
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	files := st.door.filesOf()
	require.Len(t, files, 8, "every source of the failed pass went twice: nothing of it was marked")
	assert.Equal(t, files[:4], files[4:], "the same bytes again, in the same order")
	st.close()
}

// A state file written before sources were held loads as it did — `refused` absent is whole — and the
// pass writes it back: the version stands, and a refused hash is written only when there is one.
func TestWatchLoadsAnOlderStateFile(t *testing.T) {
	st := syncSetup(t)
	older := `{"version":` + strconv.Itoa(watchStateVersion) + `,"cursor":1,"files":{"a.md":` + strconv.Quote(st.sumOf(t, "a.md")) +
		`,"specs/spec.pdf":` + strconv.Quote(sumOfBytes([]byte(watchSources["specs/spec.pdf"]))) + `},"remote":{}}`
	require.NoError(t, os.WriteFile(st.statePath(), []byte(older), 0o600))
	st.put(t, watchSources)
	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
	require.Equal(t, exitOK, code, out.stderr)
	// notes/b.md the export brought since the cursor, as the folder holds it: it is the store's own.
	assert.Contains(t, out.stderr, "watch kb: 3 sent, 3 unchanged, 0 failed, ", "what the state holds is not sent again")
	state, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, watchStateVersion, state.Version)
	assert.Empty(t, state.Refused)
	written, err := os.ReadFile(st.statePath())
	require.NoError(t, err)
	assert.NotContains(t, string(written), `"refused"`, "an empty map is written as nothing: an older file writes back whole")
	st.close()
}

// The sources go before the archive of Markdown, so X.md beside X.<ext> has the last word on the
// concept's text: through the import's door, and through the concept's door when the import's kept the
// file — a concept the file's door wrote in the pass is no change of the store's own, and no conflict.
func TestWatchAMarkdownBesideASourceHasTheLastWord(t *testing.T) {
	source := "%PDF-1.7\na spec\n"
	mine := "---\ntype: Document\n---\n# Spec\n\nThe person's text beside the source.\n"
	for _, kept := range []bool{false, true} {
		t.Run(strconv.FormatBool(kept), func(t *testing.T) {
			st := syncSetup(t)
			st.put(t, map[string]string{"specs/spec.pdf": source, "specs/spec.md": mine})
			if kept {
				st.door.document(func(int) string {
					return `{"concepts":2,"created":0,"kept":1,"complete":true}`
				})
			}
			code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitOK, code, out.stderr)
			st.door.mu.Lock()
			got := st.door.store["specs/spec.md"]
			st.door.mu.Unlock()
			assert.Equal(t, mine, got, "the text the store holds after the pass is the Markdown's")
			_, there := st.textOf(t, "specs/spec.conflict.md")
			assert.False(t, there, "the Markdown beside the source is the person's word on the text")
			st.close()
		})
	}
}

// Under --prune the hold for a file the walk could not read comes before anything else of the pass: a
// source changed beside it goes nowhere and the feed is not read — no request reaches the door. The
// sources went first on the assumption that the archive follows them; held, they would leave the text
// the door read in the concept's place of its X.md for as long as the file cannot be read. Readable
// again, the source goes by the file's door and the archive follows it.
func TestWatchUnderPruneAnUnreadableFileHoldsTheSourcesToo(t *testing.T) {
	st := syncSetup(t)
	st.put(t, map[string]string{"specs/spec.pdf": "%PDF-1.7\na spec\n", "notes/b.md": "---\ntype: Document\n---\n# B\n\nSaved beside a note that could not be read.\n"})
	st.unreadable(t, "a.md")
	before, ok := stateOf(t, st.statePath())
	require.True(t, ok)

	code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--prune")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "watch kb: a.md: was not read", "the file is named, with what was held")
	assert.Equal(t, 0, st.door.asksOf(), "no request reached the door: neither the feed, nor the file's door, nor the archive's")
	assert.Empty(t, st.door.filesOf(), "the source beside the unreadable file was not sent")
	after, ok := stateOf(t, st.statePath())
	require.True(t, ok)
	assert.Equal(t, before, after, "the state stands: the pass is taken again")

	// Readable again: the source goes by the file's door, and the archive follows it.
	st.readable(t, "a.md")
	code, out = runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once", "--prune")
	require.Equal(t, exitOK, code, out.stderr)
	files := st.door.filesOf()
	require.Len(t, files, 1, "one request for the source, once the file reads")
	assert.Equal(t, "specs/spec.pdf", files[0].name)
	hits, archives, queries := st.door.kept()
	assert.Equal(t, 1, hits, "and one archive, after it")
	assert.Equal(t, "prune=true", queries[len(queries)-1], "the archive is the door's to prune by")
	assert.Contains(t, archives[len(archives)-1], "a.md", "readable again, the file is in it")
}

// A token the file's door refuses ends the watch, as on every door: 401 and 403 stop it, 404 is the
// bundle's, and the state stands as it was.
func TestWatchStopsOnTheFileDoorsRefusal(t *testing.T) {
	for status, said := range map[int]string{
		http.StatusUnauthorized: "the server answers 401 for the token",
		http.StatusForbidden:    "the server answers 403 for the token",
		http.StatusNotFound:     "the store holds no bundle kb for this token",
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			st := syncSetup(t)
			before, _ := stateOf(t, st.statePath())
			st.put(t, watchSources)
			st.door.refuseFile("notes/n.txt", status)
			code, out := runArgs(t, "watch", "--dir", st.dir, "--slug", "kb", "--once")
			require.Equal(t, exitFail, code, out.stderr)
			assert.Contains(t, out.stderr, said)
			after, ok := stateOf(t, st.statePath())
			require.True(t, ok)
			assert.Equal(t, before, after, "the state is kept: the pass is taken again")
			assert.NotContains(t, out.stderr, "not sent again until its bytes change", "it is no refusal by name")
			st.close()
		})
	}
}
