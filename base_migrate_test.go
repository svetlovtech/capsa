package capsa

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// searchPaths is a search's answer: the path of every hit, in its order.
func searchPaths(t *testing.T, svc *service.Service, tok *store.Token, mode string) []string {
	t.Helper()
	res, err := svc.Search(t.Context(), tok, &service.Query{Text: "canary", Bundle: "older", Mode: mode})
	require.NoError(t, err)
	paths := make([]string, 0, len(res.Hits))
	for i := range res.Hits {
		paths = append(paths, res.Hits[i].Path)
	}
	return paths
}

// An older installation holds two bases in the home. With the setting on one run of MigrateBases moves them both, in
// the registry's order, and a second run moves nothing. The moved base answers as it did — the oracle: a search by
// words and by vector give the same answer before the move and after it, memory_get the same content, the export
// the same bytes, and a Task's lease stands — its holder renews it and another token cannot; memory_changes with a cursor held before the move answers the rows written after it and none
// before, the move's row first.
func TestWithTheSettingOnAMovedBaseAnswersAsItDidInTheHome(t *testing.T) {
	p := doorDatabase(t)
	dropDatabases(t, p, `capsa_template`)
	t.Cleanup(func() {
		dropDatabases(t, p, `b\_%`)
		dropDatabases(t, p, `capsa_template`)
	})
	ctx := t.Context()
	off := doorConfig(p.URL)
	off.EmbeddingsBaseURL, off.EmbeddingsModel = "http://127.0.0.1:1/v1", "fake"
	home, _, _, err := off.NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	on.EmbeddingsBaseURL, on.EmbeddingsModel = off.EmbeddingsBaseURL, off.EmbeddingsModel
	on.EnsureTemplate(ctx, home, slog.Default())
	model := embedtest.NewFake(store.VectorDim)
	older, err := off.NewService(home, model, slog.Default())
	require.NoError(t, err)
	svc, err := on.NewService(home, model, slog.Default())
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	tok := &store.Token{ID: "tok-move", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, slug := range []string{"older", "later"} {
		_, err := older.ImportBundleWith(ctx, "cli:import", "testdata/smoke", slug, service.ImportOptions{})
		require.NoError(t, err)
	}
	_, err = older.IndexPass(ctx, 64)
	require.NoError(t, err)

	// Before the move, in the home: the answers the oracle compares, a Task's lease and a cursor at the head.
	const deploys = "concepts/deploys"
	words := searchPaths(t, svc, tok, service.ModeWord)
	vectors := searchPaths(t, svc, tok, service.ModeVector)
	require.NotEmpty(t, words, "the word search finds a concept of the base")
	require.NotEmpty(t, vectors, "the import embedded the chunks with the fake model")
	got, err := svc.GetConcept(ctx, tok, "older", deploys)
	require.NoError(t, err)
	_, err = svc.TaskCreate(ctx, tok, "older", service.TaskInput{Path: "tasks/one", Title: "One", Description: "The first task"})
	require.NoError(t, err)
	claimed, err := svc.ClaimTask(ctx, tok, "older", "tasks/one", "worker")
	require.NoError(t, err)
	require.Equal(t, "worker", claimed.Holder)
	before := exportedFiles(t, svc, "older")
	baseline, err := svc.Changes(ctx, tok, nil, "older", 100)
	require.NoError(t, err)
	cursor := baseline.Next

	doc, err := svc.MigrateBases(ctx, "cli:migrate-bases", nil, true)
	require.NoError(t, err)
	assert.Equal(t, 2, doc.Moved)
	assert.True(t, doc.Complete)
	require.Len(t, doc.Bases, 2)
	var head int64
	for _, b := range doc.Bases {
		require.Equal(t, "moved", b.State)
		if b.Bundle == "older" {
			head = b.Head
		}
	}
	b, err := home.GetBundle(ctx, "older")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database)

	// After the move, from the base's database: the same answers, the same bytes, the lease standing.
	assert.Equal(t, words, searchPaths(t, svc, tok, service.ModeWord), "the word search")
	assert.Equal(t, vectors, searchPaths(t, svc, tok, service.ModeVector), "the vector search")
	again, err := svc.GetConcept(ctx, tok, "older", deploys)
	require.NoError(t, err)
	assert.Equal(t, got.Content, again.Content)
	assert.Equal(t, got.Version, again.Version)
	assert.Equal(t, before, exportedFiles(t, svc, "older"))
	other := &store.Token{ID: "tok-other", Name: "other", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err = svc.RenewTask(ctx, other, "older", "tasks/one", "")
	require.Error(t, err, "another token's renewal is refused: the lease still names its holder")
	_, err = svc.RenewTask(ctx, tok, "older", "tasks/one", "")
	require.NoError(t, err, "the holder's lease renews in the base's database")

	// A write after the move lands in the base's database, and the feed resumes past the move.
	_, _, err = svc.PutConcept(ctx, tok, "older", "notes/after", "---\ntype: Note\n---\nAfter the move.\n")
	require.NoError(t, err)
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, b.ID), "nothing of it reached the home")
	page, err := svc.Changes(ctx, tok, &cursor, "older", 100)
	require.NoError(t, err)
	require.NotEmpty(t, page.Changes)
	for i := range page.Changes {
		assert.Greater(t, page.Changes[i].Cursor, cursor, "no row from before the move")
	}
	assert.Equal(t, "bundle.migrate", page.Changes[0].Kind)
	assert.Equal(t, head, page.Changes[0].Cursor, "the move's row is the number the document names")

	second, err := svc.MigrateBases(ctx, "cli:migrate-bases", nil, true)
	require.NoError(t, err)
	assert.Zero(t, second.Moved, "a second run moves nothing")
	for _, b := range second.Bases {
		assert.Equal(t, "has_database", b.State)
	}
}

// A pass of the worker in flight while a base moved wrote its share into the home and lost it there; the pass after
// the move closes the loss in the base's database. The chunks are pending in the copy, as an installation without an
// embeddings endpoint imported them — a vector the window lost is the same — and a lease the janitor did not release
// is set by hand: the indexer embeds the chunks in the base's database and the janitor releases the lease there, and
// the home holds none of it.
func TestWithTheSettingOnThePassAfterAMoveClosesWhatItsWindowLost(t *testing.T) {
	p := doorDatabase(t)
	dropDatabases(t, p, `capsa_template`)
	t.Cleanup(func() {
		dropDatabases(t, p, `b\_%`)
		dropDatabases(t, p, `capsa_template`)
	})
	ctx := t.Context()
	off := doorConfig(p.URL)
	off.EmbeddingsBaseURL, off.EmbeddingsModel = "http://127.0.0.1:1/v1", "fake"
	home, _, _, err := off.NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	on.EmbeddingsBaseURL, on.EmbeddingsModel = off.EmbeddingsBaseURL, off.EmbeddingsModel
	on.EnsureTemplate(ctx, home, slog.Default())
	model := embedtest.NewFake(store.VectorDim)
	older, err := off.NewService(home, model, slog.Default())
	require.NoError(t, err)
	svc, err := on.NewService(home, model, slog.Default())
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	tok := &store.Token{ID: "tok-pass", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err = older.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "older", service.ImportOptions{})
	require.NoError(t, err)
	_, err = svc.TaskCreate(ctx, tok, "older", service.TaskInput{Path: "tasks/one", Title: "One", Description: "The first task"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(ctx, tok, "older", "tasks/one", "worker")
	require.NoError(t, err)
	_, err = svc.MigrateBases(ctx, "cli:migrate-bases", nil, true)
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "older")
	require.NoError(t, err)
	own := ownDatabase(t, p, b)

	const (
		unembedded = `SELECT count(*) FROM chunks WHERE embedding IS NULL`
		ranOut     = `UPDATE concepts SET lease_until = now() - interval '1 hour' WHERE key = 'older/tasks/one'`
		standing   = `SELECT count(*) FROM concepts WHERE key = 'older/tasks/one' AND lease_until IS NULL`
	)
	require.Positive(t, rowsOf(ctx, t, own, unembedded), "the chunks are pending in the copy")
	_, err = own.ExecContext(ctx, ranOut)
	require.NoError(t, err)
	require.Zero(t, rowsOf(ctx, t, own, standing), "the lease still names its holder")

	_, err = svc.IndexPass(ctx, 64)
	require.NoError(t, err)
	assert.Zero(t, rowsOf(ctx, t, own, unembedded), "the chunks are embedded in the base's database")
	_, err = svc.ReleaseExpiredTasks(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, rowsOf(ctx, t, own, standing), "the lease is released in the base's database")
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM chunks`), "and the home holds no chunk of the base: nothing was embedded into it")
}
