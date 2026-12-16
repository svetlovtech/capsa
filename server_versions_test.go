package capsa

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// versionsOf answers the numbers of a concept's versions, the newest first, as the reader lists them.
func versionsOf(t *testing.T, srv *Server, tok *store.Token, path string) []int {
	t.Helper()
	page, err := srv.svc.ConceptVersions(t.Context(), tok, "kb", path, 0, 0)
	require.NoError(t, err)
	out := make([]int, 0, len(page.Versions))
	for _, v := range page.Versions {
		out = append(out, v.Version)
	}
	return out
}

// fiveFiles are five contents a concept is written with, one version each.
var fiveFiles = []string{
	"---\ntype: Note\n---\n# First\n\nThe first text.\n",
	"---\ntype: Note\n---\n# Second\n\nThe second text.\n",
	"---\ntype: Note\n---\n# Third\n\nThe third text.\n",
	"---\ntype: Note\n---\n# Fourth\n\nThe fourth text.\n",
	"---\ntype: Note\n---\n# Fifth\n\nThe fifth text.\n",
}

// serverForWrites is a server on a store with no interval — one pass of the worker, then it returns — and a concept
// written five times. It answers the server, its log and the token that wrote.
func serverForWrites(t *testing.T, cfg *Config) (*Server, *bytes.Buffer, *store.Token) {
	t.Helper()
	st, _, _ := teststore.StoreOnDB(t)
	srv := NewServer(cfg, nil)
	logs := &bytes.Buffer{}
	require.NoError(t, srv.Start(context.Background(), st, slog.New(slog.NewTextHandler(logs, nil))))
	t.Cleanup(func() { _ = srv.CloseBaseStores() })
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, content := range fiveFiles {
		_, _, err := srv.svc.PutConcept(t.Context(), tok, "kb", "notes/a", content)
		require.NoError(t, err)
	}
	require.Equal(t, []int{5, 4, 3, 2, 1}, versionsOf(t, srv, tok, "notes/a"), "five writes, five versions")
	return srv, logs, tok
}

// A pass with the setting unset is never run: the worker keeps every version and says nothing of the versions.
func TestWithTheSettingUnsetTheWorkerKeepsEveryVersion(t *testing.T) {
	srv, logs, tok := serverForWrites(t, &Config{DatabaseURL: urlLocalDatabase})

	require.NoError(t, srv.RunWorker(t.Context()))
	assert.Equal(t, []int{5, 4, 3, 2, 1}, versionsOf(t, srv, tok, "notes/a"), "no row is deleted")
	assert.NotContains(t, logs.String(), "versions pruned")
	assert.True(t, srv.prunedVersionsAt.IsZero(), "the pass did not run")
}

// With the setting naming a number the worker's pass keeps the newest N of every concept at its first pass, and
// the count removed is logged with the base's slug. Then no pass runs for an hour; the hour over, it runs again.
func TestTheWorkersPassKeepsTheVersionsTheSettingNames(t *testing.T) {
	srv, logs, tok := serverForWrites(t, &Config{DatabaseURL: urlLocalDatabase, VersionsKeep: 3})

	require.NoError(t, srv.RunWorker(t.Context()))
	assert.Equal(t, []int{5, 4, 3}, versionsOf(t, srv, tok, "notes/a"), "the newest three, the current one among them")
	assert.Contains(t, logs.String(), "versions pruned")
	assert.Contains(t, logs.String(), "count=2")
	assert.Contains(t, logs.String(), "base=kb")
	at := srv.prunedVersionsAt
	require.False(t, at.IsZero(), "the pass ran")

	// The hour's wait: a concept written past the line since stands as it is, and the pass keeps its instant.
	for _, content := range fiveFiles {
		_, _, err := srv.svc.PutConcept(t.Context(), tok, "kb", "notes/b", content)
		require.NoError(t, err)
	}
	srv.pruneVersions(t.Context())
	assert.Equal(t, []int{5, 4, 3, 2, 1}, versionsOf(t, srv, tok, "notes/b"), "not more often than once an hour")
	assert.Equal(t, at, srv.prunedVersionsAt, "the pass did not run")

	// The hour over, the pass runs again and takes what stands under the line since.
	srv.prunedVersionsAt = at.Add(-queryLogPruneInterval)
	logs.Reset()
	srv.pruneVersions(t.Context())
	assert.Equal(t, []int{5, 4, 3}, versionsOf(t, srv, tok, "notes/b"))
	assert.Contains(t, logs.String(), "count=2")
	assert.False(t, srv.prunedVersionsAt.IsZero())
}
