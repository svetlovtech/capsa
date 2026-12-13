package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// A Document's source comes to the folder under the Document's own name, the extension by the bytes: the
// four rules, in order — a file of the folder that holds the bytes is the source; a hash among the gone is
// not brought back; a file of other bytes is the person's; else the file is written, and the state holds it.

var (
	pdfBytes  = "%PDF-1.7 the file a Document's text was read from\n"
	pngBytes  = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR a picture no larger than its head\n"
	textBytes = "plain text, read as it stands\n"
	htmlBytes = "<!doctype html>\n<html><body><p>A page.</p></body></html>\n"
)

// aDocument is a concept's file of a Document naming a source's hash.
func aDocument(name, sum string) string {
	return "---\ntype: Document\nx-capsa-source-sha256: " + sum + "\n---\n# " + name + "\n\nRead from a file.\n"
}

// once is a pass of the stand's watch.
func (st *watchStand) once(t *testing.T, args ...string) string {
	t.Helper()
	code, out := runArgs(t, append([]string{"watch", "--dir", st.dir, "--slug", "kb", "--once"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	return out.stderr
}

// conflictFiles names what stands in the folder under a conflict's name, beside the one the fixture holds.
func (st *watchStand) conflictFiles(t *testing.T) []string {
	t.Helper()
	var found []string
	require.NoError(t, filepath.WalkDir(st.dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(p, watchConflict) && filepath.Base(p) != "d.conflict.md" {
			found = append(found, filepath.ToSlash(strings.TrimPrefix(p, st.dir)))
		}
		return nil
	}))
	return found
}

func TestWatchNamesADocumentsSourceUnderItsOwnName(t *testing.T) {
	sums := map[string]string{}
	for _, data := range []string{pdfBytes, pngBytes, textBytes, htmlBytes} {
		sums[data] = sumOfBytes([]byte(data))
	}
	t.Run("the first sync brings every Document as its text beside its source", func(t *testing.T) {
		st := syncSetup(t)
		require.NoError(t, os.Remove(st.statePath()), "a state lost: the store's side whole")
		st.door.hold(t, map[string]string{
			"specs/a.md": aDocument("specs/a", sums[pdfBytes]), service.SourceName(sums[pdfBytes]): pdfBytes,
			"b.md": aDocument("b", sums[pngBytes]), service.SourceName(sums[pngBytes]): pngBytes,
			"c.md": aDocument("c", sums[textBytes]), service.SourceName(sums[textBytes]): textBytes,
			"d.md": aDocument("d", sums[htmlBytes]), service.SourceName(sums[htmlBytes]): htmlBytes,
		}, nil)
		out := st.once(t)
		assert.Contains(t, out, "from the store 8 written, 0 conflicts, 0 left, 0 taken to .trash/")
		for file, want := range map[string]string{
			"specs/a.pdf": pdfBytes, "b.png": pngBytes, "c.txt": textBytes, "d.html": htmlBytes,
		} {
			got, there := st.textOf(t, file)
			require.True(t, there, file)
			assert.Equal(t, want, got, "the extension is by the bytes")
		}
		_, there := st.textOf(t, service.SourceName(sums[pdfBytes]))
		assert.False(t, there, "a source is never written as an export names one")
		// The sources are the state's: the next pass sends nothing.
		st.door.mu.Lock()
		st.door.files = nil
		st.door.mu.Unlock()
		out = st.once(t)
		assert.Contains(t, out, "watch kb: 0 sent, 10 unchanged, 0 failed, ")
		st.close()
		assert.Empty(t, st.door.filesOf(), "what came from the store is not sent back")
	})
	t.Run("a file of the folder that holds the bytes is the source, whatever its name", func(t *testing.T) {
		st := syncSetup(t)
		sum := sums[pdfBytes]
		st.put(t, map[string]string{service.SourceName(sum): pdfBytes}) // a folder that came from an export
		st.door.hold(t, map[string]string{"d.md": aDocument("d", sum), service.SourceName(sum): pdfBytes}, nil)
		out := st.once(t)
		assert.Contains(t, out, "from the store 1 written, 0 conflicts, 0 left")
		_, there := st.textOf(t, "d.md")
		assert.True(t, there)
		_, there = st.textOf(t, "d.pdf")
		assert.False(t, there, "nothing is written beside: the folder's file is the source")
		got, there := st.textOf(t, service.SourceName(sum))
		require.True(t, there)
		assert.Equal(t, pdfBytes, got)
		st.close()
	})
	t.Run("a file of other bytes under the name is the person's: left, and sent by the door", func(t *testing.T) {
		st := syncSetup(t)
		sum := sums[pdfBytes]
		st.put(t, map[string]string{"d.pdf": "%PDF-1.7 a person's own file\n"})
		st.door.hold(t, map[string]string{"d.md": aDocument("d", sum), service.SourceName(sum): pdfBytes}, nil)
		out := st.once(t)
		assert.Contains(t, out, "from the store 1 written, 0 conflicts, 1 left")
		got, there := st.textOf(t, "d.pdf")
		require.True(t, there)
		assert.Equal(t, "%PDF-1.7 a person's own file\n", got, "never over a file of other bytes")
		assert.Empty(t, st.conflictFiles(t), "no conflict file for a source")
		st.close()
		files := st.door.filesOf()
		require.Len(t, files, 1, "it goes to the store by the file's door in this pass")
		assert.Equal(t, "d.pdf", files[0].name)
		assert.Equal(t, "%PDF-1.7 a person's own file\n", files[0].data)
	})
	t.Run("a hash among the gone is not brought back", func(t *testing.T) {
		st := syncSetup(t)
		sum := sums[pdfBytes]
		st.door.hold(t, map[string]string{"d.md": aDocument("d", sum), service.SourceName(sum): pdfBytes}, nil)
		st.once(t)
		st.put(t, map[string]string{"d.md": "", "d.pdf": ""}) // the person lets both go
		st.once(t)
		changed := "---\ntype: Document\nx-capsa-source-sha256: " + sum + "\n---\n# D\n\nChanged by an agent.\n"
		st.door.hold(t, map[string]string{"d.md": changed}, nil)
		st.once(t)
		got, there := st.textOf(t, "d.md")
		require.True(t, there, "the text comes back: it is a concept's file, as any other's")
		assert.Equal(t, changed, got)
		_, there = st.textOf(t, "d.pdf")
		assert.False(t, there, "the source the person let go is not brought back")
		st.close()
	})
	t.Run("a Document whose source the store does not hold writes its text and nothing beside", func(t *testing.T) {
		st := syncSetup(t)
		st.door.hold(t, map[string]string{"d.md": aDocument("d", sums[pdfBytes])}, nil)
		out := st.once(t)
		assert.Contains(t, out, "from the store 1 written, 0 conflicts, 0 left")
		_, there := st.textOf(t, "d.md")
		assert.True(t, there)
		_, there = st.textOf(t, "d.pdf")
		assert.False(t, there)
		st.close()
	})
	t.Run("two Documents naming one hash have a source each", func(t *testing.T) {
		st := syncSetup(t)
		sum := sums[pdfBytes]
		st.door.hold(t, map[string]string{
			"x.md": aDocument("x", sum), "y.md": aDocument("y", sum), service.SourceName(sum): pdfBytes,
		}, nil)
		out := st.once(t)
		assert.Contains(t, out, "from the store 4 written, 0 conflicts, 0 left")
		for _, file := range []string{"x.pdf", "y.pdf"} {
			got, there := st.textOf(t, file)
			require.True(t, there, file)
			assert.Equal(t, pdfBytes, got)
		}
		st.close()
	})
	t.Run("under --prune a removed concept's text goes to the trash and its source stays", func(t *testing.T) {
		st := syncSetup(t)
		sum := sums[pdfBytes]
		st.door.hold(t, map[string]string{"d.md": aDocument("d", sum), service.SourceName(sum): pdfBytes}, nil)
		st.once(t)
		st.door.hold(t, nil, []string{"d"})
		out := st.once(t, "--prune")
		assert.Contains(t, out, "from the store 0 written, 0 conflicts, 0 left, 1 taken to .trash/")
		_, there := st.textOf(t, "d.md")
		assert.False(t, there)
		_, there = st.textOf(t, ".trash/d.md")
		assert.True(t, there)
		got, there := st.textOf(t, "d.pdf")
		require.True(t, there, "the source is the person's file")
		assert.Equal(t, pdfBytes, got)
		st.close()
	})
	t.Run("the Obsidian way: written when the vault lacks it, never over a person's file", func(t *testing.T) {
		st := watchSetup(t)
		st.once(t, "--from", "obsidian")
		st.door.hold(t, map[string]string{
			"d.md": aDocument("d", sums[pdfBytes]), service.SourceName(sums[pdfBytes]): pdfBytes,
			"e.md": aDocument("e", sums[pngBytes]), service.SourceName(sums[pngBytes]): pngBytes,
		}, nil)
		st.put(t, map[string]string{"e.png": "\x89PNG\r\n\x1a\n the person's picture\n"})
		out := st.once(t, "--from", "obsidian")
		assert.Contains(t, out, "from the store 3 written, 0 conflicts, 1 left")
		got, there := st.textOf(t, "d.pdf")
		require.True(t, there)
		assert.Equal(t, pdfBytes, got)
		got, there = st.textOf(t, "e.png")
		require.True(t, there)
		assert.Equal(t, "\x89PNG\r\n\x1a\n the person's picture\n", got)
		st.close()
	})
}

// documentSource names a source's hash for a Document's file alone: a key that is not a hash — short,
// upper-case, not hex — a file that does not parse and a concept of another type name none.
func TestWatchDocumentSource(t *testing.T) {
	sum := sumOfBytes([]byte(pdfBytes))
	for _, tc := range []struct {
		name string
		file string
		data string
		want string
	}{
		{name: "a Document", file: "d.md", data: aDocument("d", sum), want: sum},
		{name: "a Document in a folder", file: "specs/d.md", data: aDocument("specs/d", sum), want: sum},
		{name: "a file that is not Markdown", file: service.SourceName(sum), data: pdfBytes},
		{name: "a file that does not parse", file: "d.md", data: "---\ntype: [Document\n---\n"},
		{name: "another type with the key", file: "d.md", data: "---\ntype: Note\nx-capsa-source-sha256: " + sum + "\n---\n"},
		{name: "no key", file: "d.md", data: "---\ntype: Document\n---\n"},
		{name: "a short hash", file: "d.md", data: aDocument("d", sum[1:])},
		{name: "an upper-case hash", file: "d.md", data: aDocument("d", strings.ToUpper(sum))},
		{name: "a key that is not hex", file: "d.md", data: aDocument("d", strings.Repeat("z", 64))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := documentSource(tc.file, []byte(tc.data))
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.want != "", ok)
		})
	}
}
