package capsa

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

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

// workerOnce is a server with a concept written five times, its worker run through its first pass and stopped at a
// log line of that pass — the sync point instead of a sleep. It answers the server and what the worker logged.
func workerOnce(t *testing.T, cfg *Config, line string) (srv *Server, said string) {
	t.Helper()
	st, _, _ := teststore.StoreOnDB(t)
	cfg.IndexInterval = 40 * time.Millisecond
	srv = NewServer(cfg, nil)
	logs := logSignal(make(chan string, 64))
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
	t.Cleanup(func() { _ = srv.CloseBaseStores() })
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, content := range fiveFiles {
		_, _, err := srv.svc.PutConcept(t.Context(), tok, "kb", "notes/a", content)
		require.NoError(t, err)
	}
	require.Equal(t, []int{5, 4, 3, 2, 1}, versionsOf(t, srv, tok, "notes/a"), "five writes, five versions")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	var lines strings.Builder
	deadline := time.After(10 * time.Second)
	for {
		var msg string
		select {
		case msg = <-logs:
		case <-deadline:
			t.Fatalf("no log line %q from the worker", line)
		}
		lines.WriteString(msg + "\n")
		if strings.Contains(msg, line) {
			break
		}
	}
	cancel()
	<-done
	for {
		select {
		case msg := <-logs:
			lines.WriteString(msg + "\n")
		default:
			return srv, lines.String()
		}
	}
}

// A pass with the setting unset is never run: the worker keeps every version and says nothing of the versions. The
// worker's first pass ends with its line about the console's first user: the sync point after the pass would have run.
func TestWithTheSettingUnsetTheWorkerKeepsEveryVersion(t *testing.T) {
	srv, said := workerOnce(t, &Config{DatabaseURL: urlLocalDatabase}, "no user can sign in")

	assert.NotContains(t, said, "versions pruned")
	assert.True(t, srv.stamps.versions.IsZero(), "the pass did not run")
	tok := &store.Token{Scopes: []string{store.ScopeRead}}
	assert.Equal(t, []int{5, 4, 3, 2, 1}, versionsOf(t, srv, tok, "notes/a"), "no row is deleted")
}

// With the setting naming a number the worker's pass keeps the newest N of every concept at its first pass, and
// the count removed is logged with the base's slug. Then no pass runs for an hour; the hour over, it runs again.
func TestTheWorkersPassKeepsTheVersionsTheSettingNames(t *testing.T) {
	srv, said := workerOnce(t, &Config{DatabaseURL: urlLocalDatabase, VersionsKeep: 3}, "versions pruned")

	assert.Contains(t, said, "count=2")
	assert.Contains(t, said, "base=home", "the home's database: the base lives there with the setting off")
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	assert.Equal(t, []int{5, 4, 3}, versionsOf(t, srv, tok, "notes/a"), "the newest three, the current one among them")
	at := srv.stamps.versions
	require.False(t, at.IsZero(), "the pass ran")
	versions := passNamed(t, srv.allPasses(false), "prune-versions")

	// The hour's wait: a concept written past the line since stands as it is, and the pass keeps its instant.
	for _, content := range fiveFiles {
		_, _, err := srv.svc.PutConcept(t.Context(), tok, "kb", "notes/b", content)
		require.NoError(t, err)
	}
	srv.runPass(t.Context(), versions)
	assert.Equal(t, []int{5, 4, 3, 2, 1}, versionsOf(t, srv, tok, "notes/b"), "not more often than once an hour")
	assert.Equal(t, at, srv.stamps.versions, "the pass did not run")

	// The hour over, the pass runs again and takes what stands under the line since.
	srv.stamps.versions = at.Add(-queryLogPruneInterval)
	srv.runPass(t.Context(), versions)
	assert.Equal(t, []int{5, 4, 3}, versionsOf(t, srv, tok, "notes/b"))
	assert.False(t, srv.stamps.versions.IsZero())
}
