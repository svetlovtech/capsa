package main

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/api"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

var trRankLine = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(okf.RankKey) + `: -?\d+\n`)

// trUnranked is a directory's files without a task's rank line — the moment of its import, which the
// source does not carry and an export adds.
func trUnranked(files map[string]string) map[string]string {
	out := make(map[string]string, len(files))
	for name, data := range files {
		out[name] = trRankLine.ReplaceAllString(data, "")
	}
	return out
}

// trWithout is a directory's files without index.md, which an export makes again.
func trWithout(files map[string]string, name string) map[string]string {
	rest := map[string]string{}
	for n, data := range files {
		if n != name {
			rest[n] = data
		}
	}
	return rest
}

// trCursor is the cursor an export's document printed.
func trCursor(t *testing.T, stdout string) string {
	t.Helper()
	cursor, ok := trDoc(t, stdout)["cursor"].(float64)
	require.True(t, ok, stdout)
	return strconv.FormatInt(int64(cursor), 10)
}

// The commands against the database's own door, with the test server: a bundle imported and exported by the
// service, and its copy imported and exported by the commands through the real handlers under the bearer.
// The two exported directories are equal file for file, and each concept's file equals the directory that was
// imported. A directory that is not empty, and a directory with a link, are refused before any request.
//
// The door is read as `capsa mcp` reads it: the commands first walk through the environment's two values, then
// through a file's — the server and the token in an env file alone — and the round trip is the same bytes by
// both. What the commands store and give did not move when their door was made the bridge's.
func TestTransferCommandsAgainstTheDoor(t *testing.T) {
	st := teststore.Store(t) // skips without a server
	svc := service.New(st, nil, slog.New(slog.DiscardHandler), service.Config{})
	h := api.NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	plain, _, err := svc.Tokens().CreateToken(t.Context(), "test", "cli", []string{"read", "write"}, nil)
	require.NoError(t, err)
	for _, slug := range []string{"local", "remote"} {
		_, err := svc.CreateBundle(t.Context(), "test", slug, "", "")
		require.NoError(t, err)
	}
	dir := trDir(t, trFiles)
	_, err = svc.ImportBundleWith(t.Context(), "test:local", dir, "local", service.ImportOptions{})
	require.NoError(t, err)
	local := filepath.Join(t.TempDir(), "out")
	_, err = svc.ExportBundle(t.Context(), "local", local, false)
	require.NoError(t, err)

	clearSettings(t)
	t.Setenv("ENV_FILE", t.TempDir()+"/none.env")
	t.Setenv(serverEnv, srv.URL)
	t.Setenv(tokenEnv, plain)
	remote := filepath.Join(t.TempDir(), "out")
	code, out := runArgs(t, "import", "--dir", dir, "--slug", "remote")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "server", trDoc(t, out.stdout)["indexing"])
	code, out = runArgs(t, "export", "--slug", "remote", "--dir", remote)
	require.Equal(t, exitOK, code, out.stderr)
	exported := trRead(t, remote)
	assert.Equal(t, trUnranked(trRead(t, local)), trUnranked(exported), "the two exported directories are equal file for file")
	source := map[string]string{}
	for _, name := range []string{"tasks/ship.md", "guides/deploy/harbor.md", "notes/Планы на лето.md"} {
		source[name] = trFiles[name]
	}
	assert.Equal(t, source, trUnranked(trWithout(exported, "index.md")), "each concept's file equals the directory that was imported")
	since := trCursor(t, out.stdout)

	// The door read from a file: the server and the token in an env file alone, the environment naming
	// neither. What stands goes on through it — the same round trip, the same bytes.
	named := filepath.Join(t.TempDir(), "client.env")
	require.NoError(t, os.WriteFile(named, []byte("CAPSA_SERVER_URL="+srv.URL+"\nCAPSA_TOKEN="+plain+"\n"), 0o600))
	t.Setenv("ENV_FILE", named)
	t.Setenv(serverEnv, "")
	t.Setenv(tokenEnv, "")
	byFile := filepath.Join(t.TempDir(), "out")
	code, out = runArgs(t, "export", "--slug", "remote", "--dir", byFile)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, trUnranked(trRead(t, remote)), trUnranked(trRead(t, byFile)), "a file's door gives the bytes the environment's did")
	code, out = runArgs(t, "import", "--dir", dir, "--slug", "remote")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, float64(0), trDoc(t, out.stdout)["created"], "and stores nothing more over what stands")

	// --since after one concept changed by a write: that file alone is written again.
	changed := trFiles["guides/deploy/harbor.md"] + "\n2. Stop it.\n"
	put := func(t *testing.T) {
		t.Helper()
		body := fmt.Sprintf(`{"content":%q}`, changed)
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/bundles/remote/concepts/guides/deploy/harbor", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/json")
		// The client carries a Timeout: a handler that never answers fails the test inside the minute,
		// by name, where the suite's timeout would end the binary naming no test.
		res, err := (&http.Client{Timeout: time.Minute}).Do(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		assert.Contains(t, []int{http.StatusOK, http.StatusCreated}, res.StatusCode, "the concept stored")
	}
	put(t)
	code, out = runArgs(t, "export", "--slug", "remote", "--dir", remote, "--since", since, "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	doc := trDoc(t, out.stdout)
	assert.Equal(t, map[string]any{"written": float64(1), "removed": float64(0), "changed": float64(1), "whole_bundle": false},
		map[string]any{"written": doc["written"], "removed": doc["removed"], "changed": doc["changed"], "whole_bundle": doc["whole_bundle"]})
	assert.Equal(t, changed, trRead(t, remote)["guides/deploy/harbor.md"])
	since = trCursor(t, out.stdout)

	// --since after an import pruned a concept: every concept compared, the file gone, index.md made again.
	require.NoError(t, os.Remove(filepath.Join(dir, "tasks", "ship.md")))
	code, out = runArgs(t, "import", "--dir", dir, "--slug", "remote", "--prune", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, "export", "--slug", "remote", "--dir", remote, "--since", since, "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	doc = trDoc(t, out.stdout)
	assert.Equal(t, map[string]any{"removed": float64(1), "whole_bundle": true}, map[string]any{"removed": doc["removed"], "whole_bundle": doc["whole_bundle"]})
	_, err = os.Stat(filepath.Join(remote, "tasks", "ship.md"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "the removed concept's file is gone")
	whole := filepath.Join(t.TempDir(), "out")
	code, out = runArgs(t, "export", "--slug", "remote", "--dir", whole)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, trRead(t, whole)["index.md"], trRead(t, remote)["index.md"], "index.md is made again, as a whole export writes it")
	assert.Equal(t, trWithout(trRead(t, whole), "index.md"), trWithout(trRead(t, remote), "index.md"), "the directory ends as a whole export writes it")

	// A directory that is not empty, and a directory with a link: refused before any request.
	before := requests.Load()
	code, out = runArgs(t, "export", "--slug", "remote", "--dir", remote)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "rerun with --yes to write into it")
	linked := trDir(t, trFiles)
	require.NoError(t, os.Symlink(filepath.Join(linked, "index.md"), filepath.Join(linked, "tasks", "link.md")))
	code, out = runArgs(t, "import", "--dir", linked, "--slug", "remote")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "over HTTP an import carries files alone")
	assert.Equal(t, before, requests.Load(), "no request was made")
}
