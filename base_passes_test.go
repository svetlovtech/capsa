package capsa

import (
	"bytes"
	"database/sql"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// ownDatabase opens the database of a base in its own, as a test reads what stands there and nowhere else.
func ownDatabase(t *testing.T, p *testdb.PG, b *store.Bundle) *sql.DB {
	t.Helper()
	dsn, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	db, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// With the setting on, the worker's passes and the counts of what waits reach every database: a concept written in
// each of two bases in two databases — with no embeddings endpoint and the normalised words off, as a server that
// had neither leaves them — is embedded by the indexer's pass where it waits, gets its near edges there, its words
// made there, and a lease that ran out there is released and its task written there. The counts sum before and
// after. A page of the near pass moves the cursor of its database alone, and a database dropped by hand is named —
// identifiers alone — while the passes and the counts go on.
func TestWithTheSettingOnThePassesReachEveryBase(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	bs, dbs := make([]*store.Bundle, 0, 2), make([]*sql.DB, 0, 2)
	for _, slug := range []string{"own-a", "own-b"} {
		_, err := svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", slug, service.ImportOptions{})
		require.NoError(t, err)
		b, err := home.GetBundle(ctx, slug)
		require.NoError(t, err)
		require.NotEmpty(t, b.Database, "a base in a database of its own")
		bs, dbs = append(bs, b), append(dbs, ownDatabase(t, p, b))
	}
	require.NoError(t, svc.CloseBaseStores())

	// The server as it stands with an embeddings endpoint and the normalised words on: its worker runs the passes.
	// The provider is injected; the endpoint's address is never asked.
	logs := &bytes.Buffer{}
	on := doorConfig(p.URL)
	on.DatabasePerBase, on.FTSNorm = true, true
	on.EmbeddingsBaseURL, on.EmbeddingsModel = "http://127.0.0.1:1/v1", "fake"
	again, _, _, err := on.NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = again.Close() })
	with, err := on.NewService(again, embed.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(logs, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = with.CloseBaseStores() })

	const (
		unembedded = `SELECT count(*) FROM chunks WHERE embedding IS NULL`
		homeHolds  = `SELECT count(*) FROM concepts WHERE bundle_id = $1`
	)
	counts := func() (pending, stale int, indexed, total int64) {
		t.Helper()
		var err error
		if pending, err = with.PendingChunks(ctx); err != nil {
			require.NoError(t, err)
		}
		if stale, err = with.StaleEmbeddings(ctx); err != nil {
			require.NoError(t, err)
		}
		if indexed, total, err = with.IndexingTotals(ctx); err != nil {
			require.NoError(t, err)
		}
		return pending, stale, indexed, total
	}

	t.Run("the counts of what waits sum, a read a database", func(t *testing.T) {
		var each, chunks int64
		for i, db := range dbs {
			n := rowsOf(ctx, t, db, unembedded)
			require.Positive(t, n, "the chunks wait in the database of the base")
			each += int64(n)
			chunks += int64(rowsOf(ctx, t, db, `SELECT count(*) FROM chunks`))
			assert.Zero(t, rowsOf(ctx, t, p.DB(t), homeHolds, bs[i].ID), "and the home holds none of them")
		}
		pending, stale, indexed, total := counts()
		assert.Equal(t, each, int64(pending))
		assert.Zero(t, stale, "no vector of another model")
		assert.Equal(t, chunks, total)
		assert.Zero(t, indexed)
		rows, err := with.IndexingRows(ctx)
		require.NoError(t, err)
		require.Len(t, rows, 2)
		assert.Equal(t, "own-a", rows[0].Slug)
		assert.Equal(t, "own-b", rows[1].Slug)
	})

	t.Run("the indexer's pass embeds in both, and nothing waits after", func(t *testing.T) {
		before, _, _, _ := counts()
		require.Positive(t, before)
		pass, err := with.IndexPass(ctx, 128)
		require.NoError(t, err)
		assert.Equal(t, before, pass.Embedded)
		assert.Zero(t, pass.Failed)
		for _, db := range dbs {
			assert.Zero(t, rowsOf(ctx, t, db, unembedded), "stored in the database the chunks waited in")
		}
		pending, stale, indexed, total := counts()
		assert.Zero(t, pending)
		assert.Zero(t, stale)
		assert.Equal(t, total, indexed, "every chunk has its vector")
	})

	t.Run("the near pass makes the edges of both, and a page moves the cursor of its database alone", func(t *testing.T) {
		// Five concepts in the first base and three in the second: a page of four is full in one and short in the other.
		v, err := with.GetConcept(ctx, tok, "own-a", "concepts/deploys")
		require.NoError(t, err)
		for _, path := range []string{"copies/one", "copies/two"} {
			_, _, err = with.PutConcept(ctx, tok, "own-a", path, v.Content)
			require.NoError(t, err)
		}
		waiting, err := with.NearWaiting(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(8), waiting, "five and three: one count a database, and the sum")
		cursors := service.NearCursors{}
		made, err := with.NearPassEvery(ctx, cursors, 4)
		require.NoError(t, err)
		assert.Equal(t, 7, made, "four of the first base, three of the second: one page a database")
		assert.NotEmpty(t, cursors[bs[0].Database], "a full page: the first base's cursor moved")
		assert.Empty(t, cursors[bs[1].Database], "a short page: the second's starts again from the beginning")
		assert.Empty(t, cursors[""], "and the home's is its own")
		made, err = with.NearPassEvery(ctx, cursors, 4)
		require.NoError(t, err)
		assert.Equal(t, 1, made, "the one the first base had left")
		assert.Empty(t, cursors[bs[0].Database])
		waiting, err = with.NearWaiting(ctx)
		require.NoError(t, err)
		assert.Zero(t, waiting)
		for i, db := range dbs {
			assert.Positive(t, rowsOf(ctx, t, db, `SELECT count(*) FROM near_edges`), "the edges stand in the database of the base")
			assert.Zero(t, rowsOf(ctx, t, p.DB(t), homeHolds, bs[i].ID))
		}
	})

	t.Run("the relink links every base again on the store of its base", func(t *testing.T) {
		for _, db := range dbs {
			_, err := db.ExecContext(ctx, `DELETE FROM links`)
			require.NoError(t, err)
		}
		bundles, edges, err := with.RelinkAll(ctx)
		require.NoError(t, err)
		assert.Equal(t, 2, bundles)
		assert.Positive(t, edges)
		for _, db := range dbs {
			assert.Positive(t, rowsOf(ctx, t, db, `SELECT count(*) FROM links`), "made again in the database of the base")
		}
	})

	t.Run("a lease that ran out in a base's database is released, and its task written there", func(t *testing.T) {
		paths := map[string]string{}
		for i, slug := range []string{"own-a", "own-b"} {
			task, err := with.TaskCreate(ctx, tok, slug, service.TaskInput{Title: "stuck"})
			require.NoError(t, err)
			paths[slug] = task.Path
			_, err = with.ClaimTask(ctx, tok, slug, task.Path, "w")
			require.NoError(t, err)
			_, err = dbs[i].ExecContext(ctx, `UPDATE concepts SET lease_until = now() - interval '1 hour' WHERE key = $1`, slug+"/"+task.Path)
			require.NoError(t, err)
		}
		n, err := with.ReleaseExpiredTasks(ctx)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "one a database")
		for i, slug := range []string{"own-a", "own-b"} {
			got, err := with.GetConcept(ctx, tok, slug, paths[slug])
			require.NoError(t, err)
			assert.Equal(t, okf.TaskOpen, got.Status, slug)
			assert.Equal(t, 1, rowsOf(ctx, t, dbs[i], `SELECT count(*) FROM concepts WHERE key = $1 AND lease_until IS NULL`, slug+"/"+paths[slug]),
				"open and leaseless in the database of the base")
			assert.Zero(t, rowsOf(ctx, t, p.DB(t), homeHolds, bs[i].ID), "and nothing of it in the home")
		}
	})

	t.Run("the words' pass reaches both", func(t *testing.T) {
		st, err := with.Stats(ctx)
		require.NoError(t, err)
		require.Positive(t, st.WordsWaiting, "written while the normalisation was off")
		words, err := with.NormalisedWordsPass(ctx, 256)
		require.NoError(t, err)
		assert.Equal(t, int(st.WordsWaiting), words, "the sum over every database")
		for _, db := range dbs {
			assert.Zero(t, rowsOf(ctx, t, db, `SELECT count(*) FROM chunks WHERE text_norm IS NULL`))
		}
		st, err = with.Stats(ctx)
		require.NoError(t, err)
		assert.Zero(t, st.WordsWaiting)
	})

	t.Run("a database dropped by hand is named, and the passes and the counts go on", func(t *testing.T) {
		_, err := p.DB(t).ExecContext(ctx, `DROP DATABASE "`+bs[1].Database+`" WITH (FORCE)`)
		require.NoError(t, err)
		require.NoError(t, with.CloseBaseStores())
		logs.Reset()
		pending, _, _, _ := counts()
		assert.Zero(t, pending, "the first base's alone: the second's database adds nothing")
		pass, err := with.IndexPass(ctx, 128)
		require.NoError(t, err)
		assert.Zero(t, pass.Embedded)
		n, err := with.NormalisedWordsPass(ctx, 256)
		require.NoError(t, err)
		assert.Zero(t, n)
		assert.Contains(t, logs.String(), "base=own-b", "named in the log")
		assert.NotContains(t, logs.String(), "base=own-a")
		assert.NotContains(t, logs.String(), bs[1].Database, "by its base, never by the database's name")
	})
}
