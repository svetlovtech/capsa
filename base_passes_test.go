package capsa

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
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

// registryCounter is the home's store counting how many times the registry is read by its databases — the read a
// pass over every base's database makes, and one no pass makes with the setting off.
type registryCounter struct {
	store.Store
	reads atomic.Int64
}

func (c *registryCounter) BundleDatabases(ctx context.Context, ids []string, after string, limit int) ([]store.BundleDatabase, string, error) {
	c.reads.Add(1)
	return c.Store.BundleDatabases(ctx, ids, after, limit)
}

// With the setting on the start brings every base's database of the registry to the head, as the home is before it: an
// index dropped by hand in a base's database is built again; a database dropped by hand is named — identifiers alone —
// and the start goes on, a request for its base answering ErrBaseDatabase. A database that refuses as the home would
// — here without its extension — ends the start, naming it. Three durations are logged and never asserted: what a
// start asks of the home and of two databases, a measurement for the report on whatever server runs the suite.
func TestWithTheSettingOnTheStartBringsEveryDatabaseToTheHead(t *testing.T) {
	const address, model = "http://127.0.0.1:1/v1", "fake" // the provider is injected; the address only sets the width
	atWidth := func(db *sql.DB) bool {
		t.Helper()
		return strings.Contains(vectorIndexDefinition(t, db), fmt.Sprintf("vector(%d)", store.VectorDim))
	}
	s := ownBaseOf(t, func(c *Config) { c.EmbeddingsBaseURL, c.EmbeddingsModel = address, model })
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead}}
	bs := map[string]*store.Bundle{}
	for _, slug := range []string{"own-kept", "own-dropped", "own-broken"} {
		_, err := svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", slug, service.ImportOptions{})
		require.NoError(t, err)
		b, err := home.GetBundle(ctx, slug)
		require.NoError(t, err)
		require.NotEmpty(t, b.Database, "a base in a database of its own")
		bs[slug] = b
	}
	require.NoError(t, svc.CloseBaseStores())

	// A hand dropped the index of one database and the other database itself.
	kept := ownDatabase(t, p, bs["own-kept"])
	require.True(t, atWidth(kept), "the index stands at the width first")
	_, err := kept.ExecContext(ctx, `DROP INDEX chunks_by_vector`)
	require.NoError(t, err)
	require.False(t, atWidth(kept))
	require.NoError(t, home.DropDatabase(ctx, bs["own-dropped"].Database))

	// The start as the door runs it: the home opened, then the server over it.
	on := doorConfig(p.URL)
	on.DatabasePerBase, on.EmbeddingsBaseURL, on.EmbeddingsModel = true, address, model
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	began := time.Now()
	st, _, _, err := on.NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	t.Logf("the home's open, at the head: %s", time.Since(began))
	began = time.Now()
	srv := NewServer(on, embedtest.NewFake(store.VectorDim))
	require.NoError(t, srv.Start(ctx, st, logger), "a database dropped by hand does not end the start")
	t.Logf("the start over two databases, one to bring to the head and one dropped: %s", time.Since(began))
	assert.True(t, atWidth(kept), "the index is built again at the start")
	assert.Contains(t, logs.String(), bs["own-dropped"].Database, "the dropped database is named")
	assert.Contains(t, logs.String(), "the start goes on")
	_, err = srv.svc.GetConcept(ctx, tok, "own-dropped", "concepts/deploys")
	assert.ErrorIs(t, err, service.ErrBaseDatabase, "and a request for its base answers as today")

	// The walk alone, with every database that stands at the head.
	broken := ownDatabase(t, p, bs["own-broken"])
	require.True(t, atWidth(broken))
	began = time.Now()
	opened, failed, err := srv.svc.StartDatabases(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, opened, "each database that stands, once")
	assert.Len(t, failed, 1, "the dropped database alone")
	t.Logf("the walk over two databases at the head: %s", time.Since(began))

	// A database that refuses as the home would ends the start, naming it.
	_, err = broken.ExecContext(ctx, `DROP EXTENSION vector CASCADE`)
	require.NoError(t, err)
	err = NewServer(on, embedtest.NewFake(store.VectorDim)).Start(ctx, st, logger)
	require.Error(t, err)
	assert.Contains(t, err.Error(), bs["own-broken"].Database)
}

// With the setting off no pass asks a second database: every pass runs on the home's store alone and the registry is
// never read by its databases — the passes and the counts of today, whole.
func TestWithTheSettingOffNoPassAsksASecondDatabase(t *testing.T) {
	p := doorDatabase(t)
	off := doorConfig(p.URL)
	// The endpoint's address is never asked: the provider is injected, and the address only sets the vectors' width.
	off.EmbeddingsBaseURL, off.FTSNorm = "http://127.0.0.1:1/v1", true
	home, _, _, err := off.NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	counted := &registryCounter{Store: home}
	svc, err := off.NewService(counted, embedtest.NewFake(store.VectorDim), slog.Default())
	require.NoError(t, err)
	ctx := t.Context()
	_, err = svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "kb", service.ImportOptions{})
	require.NoError(t, err)

	// The counts, then the passes in a worker's order, by hand and never by a map's: the vectors are made before the
	// near edges — a concept whose chunks carry no vector of the configured identity waits for the near pass still.
	passes := []struct {
		name string
		run  func() error
	}{
		{"PendingChunks", func() error { _, err := svc.PendingChunks(ctx); return err }},
		{"StaleEmbeddings", func() error { _, err := svc.StaleEmbeddings(ctx); return err }},
		{"IndexingTotals", func() error { _, _, err := svc.IndexingTotals(ctx); return err }},
		{"IndexingRows", func() error { _, err := svc.IndexingRows(ctx); return err }},
		{"NearWaiting", func() error { _, err := svc.NearWaiting(ctx); return err }},
		{"Stats", func() error { _, err := svc.Stats(ctx); return err }},
		{"NormalisedWordsPass", func() error { _, err := svc.NormalisedWordsPass(ctx, 256); return err }},
		{"IndexPass", func() error { _, err := svc.IndexPass(ctx, 256); return err }},
		{"NearPassAll", func() error { _, err := svc.NearPassAll(ctx, 4); return err }},
		{"NearPassEvery", func() error { _, err := svc.NearPassEvery(ctx, service.NearCursors{}, 4); return err }},
		{"RelinkAll", func() error { _, _, err := svc.RelinkAll(ctx); return err }},
		{"FillTaskRanks", func() error { _, err := svc.FillTaskRanks(ctx); return err }},
		{"ReleaseExpiredTasks", func() error { _, err := svc.ReleaseExpiredTasks(ctx); return err }},
		{"StartDatabases", func() error { _, _, err := svc.StartDatabases(ctx); return err }},
		{"RefreshSearchStatistics", func() error { return svc.RefreshSearchStatistics(ctx) }},
	}
	for _, pass := range passes {
		require.NoError(t, pass.run(), pass.name)
	}
	assert.Zero(t, counted.reads.Load(), "the registry is never read by its databases")
	pending, err := svc.PendingChunks(ctx)
	require.NoError(t, err)
	assert.Zero(t, pending, "the home's chunks are embedded by the pass, as they always were")
	waiting, err := svc.NearWaiting(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting)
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
	with, err := on.NewService(again, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(logs, nil)))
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

	t.Run("the ranks at a start are given in both, and the pass answers the sum", func(t *testing.T) {
		keys := make([]string, 0, 2)
		for i, slug := range []string{"own-a", "own-b"} {
			task, err := with.TaskCreate(ctx, tok, slug, service.TaskInput{Title: "unranked"})
			require.NoError(t, err)
			keys = append(keys, slug+"/"+task.Path)
			res, err := dbs[i].ExecContext(ctx, `UPDATE concepts SET rank = NULL WHERE key = $1`, slug+"/"+task.Path)
			require.NoError(t, err)
			n, err := res.RowsAffected()
			require.NoError(t, err)
			require.Equal(t, int64(1), n, "a task written before the rank existed")
		}
		n, err := with.FillTaskRanks(ctx)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "one a database")
		for i, key := range keys {
			assert.Equal(t, 1, rowsOf(ctx, t, dbs[i], `SELECT count(*) FROM concepts WHERE key = $1 AND rank IS NOT NULL`, key),
				"ranked in the database of the base")
			assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE key = $1`, key), "and the home holds none of it")
		}
		n, err = with.FillTaskRanks(ctx)
		require.NoError(t, err)
		assert.Zero(t, n, "and again nothing waits")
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

	t.Run("the search statistics are made fresh in every database", func(t *testing.T) {
		const analyzed = `SELECT count(*) FROM pg_stat_user_tables WHERE relname = 'chunks' AND last_analyze IS NOT NULL`
		for _, db := range dbs {
			assert.Zero(t, rowsOf(ctx, t, db, analyzed), "nothing analyzed there by hand yet")
		}
		require.NoError(t, with.RefreshSearchStatistics(ctx))
		for i, db := range dbs {
			assert.Equal(t, 1, rowsOf(ctx, t, db, analyzed), "the database of "+bs[i].Slug)
		}
		assert.Equal(t, 1, rowsOf(ctx, t, p.DB(t), analyzed), "the home's")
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
