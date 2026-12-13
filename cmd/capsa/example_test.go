package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/okf"
)

// exampleHome points the default home at an empty directory of the test's, so
// no env file of this machine names a door.
func exampleHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	previous := capsa.SetHomeLookup(func() (string, error) { return home, nil })
	t.Cleanup(func() { capsa.SetHomeLookup(previous) })
}

// exampleRun runs `capsa example --dir DIR` with no setting and an empty home.
func exampleRun(t *testing.T, dir string) (int, captured) {
	t.Helper()
	clearSettings(t)
	exampleHome(t)
	return runArgs(t, "example", "--dir", dir)
}

// filesOf is every file of a directory with its bytes, by its slash-separated path.
func filesOf(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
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
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, files)
	return files
}

// The command writes the starter bundle, file by file and byte for byte, into
// a directory that was not there, and the bundle lints to no finding.
func TestExampleWritesTheStarterBundle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kb")
	// Read before the command runs: it runs in another working directory.
	want := filesOf(t, fixtureSmokeDir)

	code, out := exampleRun(t, dir)

	require.Equal(t, exitOK, code, out.stderr)
	assert.Empty(t, out.stderr)
	var doc exampleDoc
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &doc))
	assert.Equal(t, exampleDoc{Dir: dir, Files: len(want), Next: "capsa init --docker --bundle " + shQuote(dir) + " --slug kb", Embeddings: exampleNoEmbeddings}, doc) // quoted as a shell reads it: a runner's temp path holds a ~
	require.Equal(t, want, filesOf(t, dir), "what was written is testdata/smoke")

	bundle, err := okf.ScanBundle(dir)
	require.NoError(t, err)
	report, err := okf.LintBundle(bundle, okf.LintOptions{})
	require.NoError(t, err)
	assert.Empty(t, report.Findings, "no error, no warning, no info")
	assert.Equal(t, len(want), report.Files)
}

// A directory that holds anything is refused — exit 1, the message names
// --dir — and what stood stands as it was; so is a path that is a file.
func TestExampleRefusesWhatStands(t *testing.T) {
	tests := []struct {
		name string
		hold func(path string) error
	}{
		{"a file", func(path string) error {
			return os.WriteFile(filepath.Join(path, "notes.md"), []byte("mine"), 0o644)
		}},
		{"a hidden file", func(path string) error {
			return os.WriteFile(filepath.Join(path, ".DS_Store"), nil, 0o644)
		}},
		{"an empty directory", func(path string) error {
			return os.Mkdir(filepath.Join(path, "sub"), 0o755)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "kb")
			require.NoError(t, os.Mkdir(dir, 0o755))
			require.NoError(t, tt.hold(dir))
			before := heldNames(t, dir)

			code, out := exampleRun(t, dir)

			require.Equal(t, exitFail, code)
			assert.Empty(t, out.stdout, "no document answers a refused write")
			assert.Contains(t, out.stderr, "error: --dir "+dir+" holds")
			assert.Contains(t, out.stderr, "never over a file")
			assert.Equal(t, before, heldNames(t, dir), "nothing was written")
		})
	}
	t.Run("a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "kb")
		require.NoError(t, os.WriteFile(path, []byte("mine"), 0o644))

		code, out := exampleRun(t, path)

		require.Equal(t, exitFail, code)
		assert.Empty(t, out.stdout)
		assert.Contains(t, out.stderr, "error: --dir "+path+" is a file")
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "mine", string(raw), "the file stands as it was")
	})
}

// heldNames is what a directory holds, by name.
func heldNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Without --dir the command is a usage error: exit 2, before anything is read.
func TestExampleNeedsDir(t *testing.T) {
	clearSettings(t)
	exampleHome(t)

	code, out := runArgs(t, "example")

	require.Equal(t, exitUsage, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "error: example needs --dir")
}

// The next command is named by the door the settings name, as every command
// reads them: a database — in the environment, in the default home's env file,
// or beside a server, since a command that opens the database answers as with
// no server named — takes an import; a server alone takes the same command,
// with where it runs; no door takes the setup, quietly: a configuration that
// is not there yet is what a first run meets.
func TestExampleNamesTheNextCommand(t *testing.T) {
	const (
		aDatabase = "postgres://nobody@127.0.0.1:1/capsa"
		aServer   = "https://capsa.example.com"
		setup     = "capsa init --docker --bundle %s --slug kb"
		anImport  = "capsa import --dir %s --slug kb"
	)
	tests := []struct {
		name string
		// env is set before the command runs.
		env [][2]string
		// homeFile says the default home's env file names the database, as `capsa init` leaves it.
		homeFile bool
		next     string
		// embeddings is the line about the embeddings: said where no endpoint is named, empty where one is.
		embeddings string
	}{
		{"a database named by the environment", [][2]string{{envDatabaseURL, aDatabase}}, false, anImport, exampleNoEmbeddings},
		{"a server alone", [][2]string{{serverEnv, aServer}}, false, anImport, exampleNoEmbeddings},
		{"a database named by the default home's env file", nil, true, anImport, exampleNoEmbeddings},
		{"a database beside a server", [][2]string{{envDatabaseURL, aDatabase}, {serverEnv, aServer}}, false, anImport, exampleNoEmbeddings},
		{"no door, as on a machine that has no capsa yet", nil, false, setup, exampleNoEmbeddings},
		{"an embeddings endpoint named by the environment", [][2]string{{initKeyEmbedURL, "http://127.0.0.1:1/v1"}}, false, setup, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "a directory with spaces")
			clearSettings(t)
			exampleHome(t)
			for _, kv := range tt.env {
				t.Setenv(kv[0], kv[1])
			}
			if tt.homeFile {
				home, err := capsa.DefaultHome()
				require.NoError(t, err)
				require.NoError(t, os.MkdirAll(home, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(home, ".env"), []byte("CAPSA_DATABASE_URL="+aDatabase+"\n"), 0o600))
			}

			code, out := runArgs(t, "example", "--dir", dir)

			require.Equal(t, exitOK, code, out.stderr)
			assert.Empty(t, out.stderr)
			var doc exampleDoc
			require.NoError(t, json.Unmarshal([]byte(out.stdout), &doc))
			assert.Equal(t, dir, doc.Dir)
			assert.Equal(t, 4, doc.Files)
			assert.Equal(t, fmt.Sprintf(tt.next, shQuote(dir)), doc.Next)
			assert.Equal(t, tt.embeddings, doc.Embeddings, "the way to an endpoint is said where none is named, in one line")
			assert.DirExists(t, dir, "the bundle is written whatever the settings say")
		})
	}
}
