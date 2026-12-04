package store

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/database"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/migrations"
	"github.com/svetlovtech/capsa/okf"
)

// testRepo gives every test a scratch database with the pgvector extension
// and the module's migrations applied, the way the app applies them at
// startup (internal/testdb).
func testRepo(t *testing.T) *Repo {
	t.Helper()
	return New(testdb.New(t))
}

func TestMigrationsRoundTrip(t *testing.T) {
	r := testRepo(t)
	tables := []string{}
	err := r.db.QueryRow(t.Context(), `SELECT array_agg(tablename::text ORDER BY tablename) FROM pg_tables
		WHERE schemaname = 'public' AND tablename LIKE 'memory\_%'`).Scan(&tables)
	require.NoError(t, err)
	assert.Equal(t, []string{"memory_audit_log", "memory_bundles", "memory_chunks", "memory_concept_versions",
		"memory_concepts", "memory_edges", "memory_episode_sources", "memory_episodes", "memory_query_log",
		"memory_skill_files", "memory_task_leases", "memory_tokens"}, tables)
	var dim string
	err = r.db.QueryRow(t.Context(), `SELECT format_type(atttypid, atttypmod) FROM pg_attribute
		WHERE attrelid = 'memory_chunks'::regclass AND attname = 'embedding'`).Scan(&dim)
	require.NoError(t, err)
	assert.Equal(t, "halfvec(1024)", dim)

	assertModelColumn(t, r, true)
	assertEmbeddingStorage(t, r, "p", "the vectors are kept inline (000005)")
	assertTsvColumns(t, r, false, false)
	assertSearchIndex(t, r, "built by MigrateUp, whatever an empty table holds")

	// 000008 alone, down: the tsvector of the previous binary is back, with
	// its record and its index — and up again takes it away.
	down, err := migrations.FS.ReadFile("000008_pg_search_words.down.sql")
	require.NoError(t, err)
	_, err = r.db.Exec(context.Background(), string(down))
	require.NoError(t, err)
	assertTsvColumns(t, r, true, true)
	assertSearchIndex(t, r, "the word search index is not the ledger's")

	// Down, in the reverse order the migrator runs the pairs (a later pair
	// may depend on an earlier table: the lease table references
	// memory_concepts), then up again: both directions work.
	for _, name := range []string{"000007_episodes.down.sql", "000006_chunk_tsv_simple.down.sql", "000005_chunk_embedding_model.down.sql", "000004_skill_files.down.sql",
		"000003_tasks.down.sql", "000002_chunk_tsv_plain.down.sql", "000001_init.down.sql"} {
		down, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		_, err = r.db.Exec(context.Background(), string(down))
		require.NoError(t, err, name)
	}
	var n int
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'memory_%'`).Scan(&n))
	assert.Equal(t, 0, n, "the down scripts remove every table of the module")

	// The migrator would have emptied its ledger on the way down; the manual
	// scripts above did not, so a re-up would be a no-op.
	_, err = r.db.Exec(context.Background(), `DELETE FROM schema_migrations`)
	require.NoError(t, err)
	require.NoError(t, database.MigrateUp(context.Background(), r.db.Config().ConnString(), nil))
	tables = nil
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT array_agg(tablename::text ORDER BY tablename) FROM pg_tables
		WHERE schemaname = 'public' AND tablename LIKE 'memory\_%'`).Scan(&tables))
	assert.Len(t, tables, 12, "up again brings every table back: the leases, the skill files, the episode sources")
	assert.Contains(t, tables, "memory_task_leases")
	assert.Contains(t, tables, "memory_skill_files")
	assert.Contains(t, tables, "memory_episode_sources")
	var episodeColumns []string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT array_agg(attname::text ORDER BY attname) FROM pg_attribute
		WHERE attrelid = 'memory_episodes'::regclass AND attname IN ('embedding', 'embedding_model', 'outcome')`).Scan(&episodeColumns))
	assert.Equal(t, []string{"embedding", "embedding_model", "outcome"}, episodeColumns, "and the episode's three columns")
	var partial string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = 'memory_episodes_queue_idx'`).Scan(&partial))
	assert.Contains(t, partial, "WHERE (consolidated_at IS NULL)", "the queue's index is partial: only what waits")
	var cascades string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT confdeltype FROM pg_constraint
		WHERE conrelid = 'memory_task_leases'::regclass AND contype = 'f'`).Scan(&cascades))
	assert.Equal(t, "c", cascades, "a deleted task takes its lease with it")
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT confdeltype FROM pg_constraint
		WHERE conrelid = 'memory_skill_files'::regclass AND contype = 'f'`).Scan(&cascades))
	assert.Equal(t, "c", cascades, "a deleted skill takes its files with it")
	assertModelColumn(t, r, true)
	assertEmbeddingStorage(t, r, "p", "up again brings the model identity and the inline storage back")
	assertTsvColumns(t, r, false, false) // the tsvector is gone again
	assertSearchIndex(t, r, "and the word search index is built again with the table")
}

// assertModelColumn says whether memory_chunks has embedding_model.
func assertModelColumn(t *testing.T, r *Repo, want bool) {
	t.Helper()
	var has bool
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM information_schema.columns
		WHERE table_name = 'memory_chunks' AND column_name = 'embedding_model')`).Scan(&has))
	assert.Equal(t, want, has, "column embedding_model")
}

// assertEmbeddingStorage is the TOAST storage of memory_chunks.embedding.
func assertEmbeddingStorage(t *testing.T, r *Repo, want, msg string) {
	t.Helper()
	var storage string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT attstorage::text FROM pg_attribute
		WHERE attrelid = 'memory_chunks'::regclass AND attname = 'embedding'`).Scan(&storage))
	assert.Equal(t, want, storage, msg)
}

// 000005 alone, both ways: the down takes the model identity away and puts
// the vector column's storage back as it was; the up brings both.
func TestMigration005Alone(t *testing.T) {
	r := testRepo(t)
	forward, err := migrations.FS.ReadFile("000005_chunk_embedding_model.up.sql")
	require.NoError(t, err)
	back, err := migrations.FS.ReadFile("000005_chunk_embedding_model.down.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = r.db.Exec(context.Background(), string(back))
		require.NoError(t, err)
		assertModelColumn(t, r, false)
		assertEmbeddingStorage(t, r, "x", "the down restores the storage the column had: extended, spelled x in pg_attribute")
		_, err = r.db.Exec(context.Background(), string(forward))
		require.NoError(t, err)
		assertModelColumn(t, r, true)
		assertEmbeddingStorage(t, r, "p", "the up keeps the vectors inline")
	}
}

// A second model's vectors are not ranked and are pending: after a model
// switch the search of the new model refuses every vector the old one made
// (a 1024-dimension vector of another model is noise beside the query), the
// worker and `capsa index` list them as their work, making them again
// overwrites them, and only then are they ranked. A vector of no recorded
// model — made before the column existed — is ranked by every model, and
// is pending and stale for every model until it is made again with a name.
func TestASecondModelsVectorsAreNotRankedAndArePending(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Heading: "A", Text: "first"}})
	seedConcept(t, r, b.ID, "other", "body", []ChunkInput{{Ord: 0, Heading: "B", Text: "still waiting"}})
	storeEmbeddings(ctx, t, r, c.ID, []int{0}, [][]float32{unit(0)}) // model "m"
	q := unit(0)
	one := func(model string) int {
		hits, err := r.SearchVector(ctx, q, &Filter{EmbeddingModel: model}, 10)
		require.NoError(t, err, model)
		return len(hits)
	}
	assert.Equal(t, 1, one("m"), "ranked for the model that made it")
	assert.Zero(t, one("other"), "refused for another model")
	assert.Zero(t, one("m2"), "and for a third")
	_, err := r.SearchVector(ctx, q, &Filter{}, 10)
	require.Error(t, err, "a vector search with no model is refused: it would rank anything")
	// The stale vector is the other model's work, and the NULL one is
	// everybody's; without a model only the NULL one counts.
	stale, err := r.CountStaleEmbeddings(ctx, b.ID, "other")
	require.NoError(t, err)
	assert.Equal(t, 1, stale)
	pending, err := r.CountPendingChunks(ctx, b.ID, "other")
	require.NoError(t, err)
	assert.Equal(t, 2, pending, "the stale vector and the chunk with none")
	pending, err = r.CountPendingChunks(ctx, b.ID, "")
	require.NoError(t, err)
	assert.Equal(t, 1, pending, "no model named: only a missing vector is pending")
	stale, err = r.CountStaleEmbeddings(ctx, b.ID, "")
	require.NoError(t, err)
	assert.Zero(t, stale)
	listed, err := r.ListPendingChunks(ctx, 10, "other")
	require.NoError(t, err)
	require.Len(t, listed, 2)
	// Making it again with the other model overwrites the stale vector.
	stored, err := r.SetChunkEmbeddings(ctx, c.ID, 1, "other", []int{0}, [][]float32{unit(1)})
	require.NoError(t, err)
	assert.Equal(t, 1, stored)
	assert.Equal(t, 1, one("other"))
	assert.Zero(t, one("m"), "and the first model's search loses it")
	stored, err = r.SetChunkEmbeddings(ctx, c.ID, 1, "other", []int{0}, [][]float32{unit(2)})
	require.NoError(t, err)
	assert.Zero(t, stored, "a vector this model made is not written over")
	// A vector of no recorded model — made before the identity was kept —
	// is ranked by every model: in the common case it is the very model
	// still configured, and refusing it would turn search by meaning off
	// for the whole corpus until it was made again. Pending and stale for
	// every model, made again by any, and then recorded.
	_, err = r.db.Exec(ctx, `UPDATE memory_chunks SET embedding_model = NULL WHERE concept_id = $1`, c.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, one("other"), "ranked as if the configured model made it")
	assert.Equal(t, 1, one("m"))
	assert.Equal(t, 1, one("a third model"))
	for _, model := range []string{"m", "other"} {
		stale, err = r.CountStaleEmbeddings(ctx, "", model)
		require.NoError(t, err)
		assert.Equal(t, 1, stale, "counted for %s", model)
		pending, err = r.CountPendingChunks(ctx, "", model)
		require.NoError(t, err)
		assert.Equal(t, 2, pending, "pending for %s: this one and the chunk with no vector", model)
	}
	stored, err = r.SetChunkEmbeddings(ctx, c.ID, 1, "m", []int{0}, [][]float32{unit(3)})
	require.NoError(t, err)
	assert.Equal(t, 1, stored, "and made again by any")
	assert.Equal(t, 1, one("m"))
	assert.Zero(t, one("other"), "now a recorded model's: another model's search loses it")
	stale, err = r.CountStaleEmbeddings(ctx, "", "m")
	require.NoError(t, err)
	assert.Zero(t, stale, "and nothing is left to make again for m")
}

func seedBundle(t *testing.T, r *Repo, slug string) *Bundle {
	t.Helper()
	b, err := r.UpsertBundle(t.Context(), slug, "Title "+slug, "", "0.3", nil)
	require.NoError(t, err)
	return b
}

func concept(bundleID, path, content string) *Concept {
	return &Concept{BundleID: bundleID, Path: path, Type: "Playbook", Title: path, Tags: []string{"ops"},
		Status: "stable", TrustTier: "unverified", Frontmatter: []byte(`{"type":"Playbook"}`), Body: content, Content: "---\ntype: Playbook\n---\n" + content, ContentHash: standInHash(content)}
}

// standInHash is what the tests put in content_hash: any text that changes
// when the content does (the real hash is the service's).
func standInHash(s string) string {
	h := pgx.Identifier{s}.Sanitize()
	return h[:min(len(h), 64)]
}

func seedConcept(t *testing.T, r *Repo, bundleID, path, body string, chunks []ChunkInput) Concept {
	t.Helper()
	c := concept(bundleID, path, body)
	res, err := r.UpsertConcept(t.Context(), c, "test")
	require.NoError(t, err)
	require.True(t, res.Changed)
	c.ID, c.Version = res.ID, res.Version
	require.NoError(t, r.ReplaceChunks(t.Context(), res.ID, chunks))
	return *c
}

// storeEmbeddings is SetChunkEmbeddings that must not fail.
// storeEmbeddings is SetChunkEmbeddings under version 1, where the seeds are.
func storeEmbeddings(ctx context.Context, t *testing.T, r *Repo, conceptID int64, ords []int, vecs [][]float32) {
	t.Helper()
	_, err := r.SetChunkEmbeddings(ctx, conceptID, 1, "m", ords, vecs)
	require.NoError(t, err)
}

// unit returns a unit vector along axis i.
func unit(i int) []float32 {
	v := make([]float32, VectorDim)
	v[i] = 1
	return v
}

func TestBundles(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "ops")
	assert.NotEqual(t, b.ID, other.ID)

	got, err := r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, b.ID, got.ID)
	_, err = r.GetBundle(ctx, "nope")
	assert.ErrorIs(t, err, ErrNotFound)

	again, err := r.UpsertBundle(ctx, "kb", "Renamed", "desc", "0.3", []byte(`{"embed":"m"}`))
	require.NoError(t, err)
	assert.Equal(t, b.ID, again.ID, "upsert keeps the id")
	assert.Equal(t, "Renamed", again.Title)
	assert.JSONEq(t, `{"embed":"m"}`, string(again.Settings))

	seedConcept(t, r, b.ID, "a", "body a", nil)
	list, err := r.ListBundles(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "kb", list[0].Slug)
	assert.Equal(t, int64(1), list[0].Concepts)
	assert.Equal(t, int64(0), list[1].Concepts, "ops has no concepts yet")

	require.NoError(t, r.DeleteBundle(ctx, "kb", nil))
	_, err = r.GetConcept(ctx, b.ID, "a")
	assert.ErrorIs(t, err, ErrNotFound, "concepts go with their bundle")
	assert.ErrorIs(t, r.DeleteBundle(ctx, "kb", nil), ErrNotFound)
}

func TestConceptVersions(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")

	c := concept(b.ID, "services/chat", "v1 body")
	res, err := r.UpsertConcept(ctx, c, "import")
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 1, Created: true}, res)

	same, err := r.UpsertConcept(ctx, c, "agent")
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: false, Version: 1}, same, "unchanged content is a no-op")

	c.Body, c.Content, c.ContentHash, c.Status = "v2 body", "---\ntype: Playbook\n---\nv2 body", standInHash("v2"), "deprecated"
	c.SupersededBy = "/services/joy.md"
	same, err = r.UpsertConcept(ctx, c, "agent")
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 2}, same)

	got, err := r.GetConcept(ctx, b.ID, "services/chat")
	require.NoError(t, err)
	assert.Equal(t, 2, got.Version)
	assert.Equal(t, "deprecated", got.Status)
	assert.Equal(t, "/services/joy.md", got.SupersededBy)
	assert.Equal(t, "import", got.CreatedBy, "the creator stays; the version records the editor")
	assert.Equal(t, []string{"ops"}, got.Tags)
	assert.Contains(t, got.Body, "v2 body")

	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	assert.Equal(t, 2, versions[0].Version)
	assert.Equal(t, "agent", versions[0].Actor)
	assert.Equal(t, 1, versions[1].Version)
	assert.Equal(t, "import", versions[1].Actor)

	seedConcept(t, r, b.ID, "services/joy", "joy", nil)
	seedConcept(t, r, b.ID, "hosts/dev-lab", "lab", nil)
	list, err := r.ListConcepts(ctx, b.ID, "services/", false)
	require.NoError(t, err)
	assert.Len(t, list, 1, "deprecated concepts are not current knowledge")
	assert.Equal(t, "services/joy", list[0].Path)
	list, err = r.ListConcepts(ctx, b.ID, "services/", true)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "services/chat", list[0].Path, "path order")
	assert.Equal(t, "deprecated", list[0].Status)
	list, err = r.ListConcepts(ctx, b.ID, "", false)
	require.NoError(t, err)
	assert.Len(t, list, 2)

	n, kept, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"services/chat"}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)
	assert.Zero(t, kept, "no task is held: nothing is kept for a lease")
	list, _ = r.ListConcepts(ctx, b.ID, "", true)
	assert.Len(t, list, 1)
}

func TestChunksAndEmbeddings(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Heading: "A", Text: "first"}, {Ord: 1, Heading: "A > B", Text: "second"}})

	pending, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, pending, 2)
	assert.Equal(t, PendingChunk{ConceptID: c.ID, Ord: 0, Path: "a", Heading: "A", Text: "first", Version: 1}, pending[0])

	storeEmbeddings(ctx, t, r, c.ID, []int{0, 1}, [][]float32{unit(3), unit(5)})
	pending, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Empty(t, pending)

	require.NoError(t, r.ReplaceChunks(ctx, c.ID, []ChunkInput{{Ord: 0, Heading: "A", Text: "replaced"}}))
	pending, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1, "new chunks start without an embedding")
	assert.Equal(t, "replaced", pending[0].Text)

	_, err = r.SetChunkEmbeddings(ctx, c.ID, 1, "m", []int{0}, [][]float32{unit(3)})
	require.NoError(t, err)
	_, err = r.SetChunkEmbeddings(ctx, c.ID, 1, "m", []int{0}, [][]float32{{1, 2, 3}})
	require.Error(t, err, "a vector of the wrong size is refused by the column")
}

func TestSearchVector(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ops := seedBundle(t, r, "ops")
	chat := seedConcept(t, r, kb.ID, "services/chat", "chat body", []ChunkInput{{Ord: 0, Heading: "chat", Text: "chat chunk"}, {Ord: 1, Heading: "chat", Text: "second chunk"}})
	joy := seedConcept(t, r, kb.ID, "services/joy", "joy body", []ChunkInput{{Ord: 0, Heading: "joy", Text: "joy chunk"}})
	lab := seedConcept(t, r, ops.ID, "hosts/dev-lab", "lab body", []ChunkInput{{Ord: 0, Heading: "lab", Text: "lab chunk"}})
	storeEmbeddings(ctx, t, r, chat.ID, []int{0, 1}, [][]float32{unit(0), unit(7)})
	storeEmbeddings(ctx, t, r, joy.ID, []int{0}, [][]float32{unit(7)})
	storeEmbeddings(ctx, t, r, lab.ID, []int{0}, [][]float32{unit(0)})

	q := unit(7)

	hits, err := r.SearchVector(ctx, q, &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 4, "every embedded chunk, unembedded ones left out")
	texts := make([]string, 0, len(hits))
	for _, h := range hits {
		texts = append(texts, h.Text)
	}
	// Closest first; ties break by concept id, then chunk order.
	assert.Equal(t, []string{"second chunk", "joy chunk", "chat chunk", "lab chunk"}, texts)
	assert.InDelta(t, 1.0, hits[0].Score, 0.001)
	assert.InDelta(t, 0.0, hits[2].Score, 0.001)
	assert.Equal(t, "kb", hits[1].BundleSlug)
	assert.Equal(t, "services/joy", hits[1].Path)
	assert.Equal(t, "Playbook", hits[0].Type)
	assert.Equal(t, "unverified", hits[0].TrustTier)

	hits, err = r.SearchVector(ctx, q, &Filter{BundleID: ops.ID, EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "lab chunk", hits[0].Text)

	hits, err = r.SearchVector(ctx, q, &Filter{EmbeddingModel: "m"}, 2)
	require.NoError(t, err)
	assert.Len(t, hits, 2)

	_, err = r.SearchVector(ctx, []float32{1, 2, 3}, &Filter{EmbeddingModel: "m"}, 10)
	assert.Error(t, err)
}

// The filters apply to the word search as to the vector search: one
// filterSQL, both modes. Deprecated concepts are not current knowledge and
// are left out unless asked for; the type and the tags narrow; the bundle
// restriction of a token holds whether or not the request names a bundle
// (TestTokenBundleRestrictionHoldsInEverySearchMode).
func TestSearchFiltersAndWords(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	ssh := seedConcept(t, r, b.ID, "conventions/deploy", "ssh", []ChunkInput{{Ord: 0, Heading: "Deploy", Text: "Прямой SSH запрещён, всё деплоится ansible'ом из репо."}})
	port := seedConcept(t, r, b.ID, "hosts/contabo-main", "port", []ChunkInput{{Ord: 0, Heading: "Hosts", Text: "Порт 8115 занят сервисом runet-ip, контейнер backend_runet_ip."}})
	old := concept(b.ID, "conventions/old", "old")
	old.Status = "deprecated"
	res, err := r.UpsertConcept(ctx, old, "test")
	require.NoError(t, err)
	require.NoError(t, r.ReplaceChunks(ctx, res.ID, []ChunkInput{{Ord: 0, Heading: "old", Text: "сервисом"}}))

	// A word whole: deprecated concepts are not current knowledge.
	hits, err := r.SearchFTS(ctx, "сервисом", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, port.Path, hits[0].Path)
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{IncludeNotCurrent: true}, 10)
	require.NoError(t, err)
	assert.Len(t, hits, 2, "asked for, the deprecated one is back")
	// An identifier, whole; a word of the query, any of them.
	hits, err = r.SearchFTS(ctx, "backend_runet_ip", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, port.Path, hits[0].Path)
	assert.Greater(t, hits[0].Score, float32(0))
	hits, err = r.SearchFTS(ctx, "запрещён ansible", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, ssh.Path, hits[0].Path, "запрещён is in the ssh chunk; ansible alone is in neither: ansible'ом is one word")
	// No prefix: "по" was a prefix of "Порт" under the tsvector search. The
	// word itself is found, in any case.
	hits, err = r.SearchFTS(ctx, "по", &Filter{}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "a prefix is not a word")
	hits, err = r.SearchFTS(ctx, "ПОРТ", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, port.Path, hits[0].Path)
	// A single character of an unspaced script is a term like any other: it
	// finds the chunk that carries it, and nothing when none does.
	seedConcept(t, r, b.ID, "notes/han", "han", []ChunkInput{{Ord: 0, Heading: "升级", Text: "创建备份之前先停止服务"}})
	hits, err = r.SearchFTS(ctx, "的", &Filter{}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits)
	hits, err = r.SearchFTS(ctx, "份", &Filter{}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "notes/han", hits[0].Path)
	// A query of nothing is asked of nothing.
	hits, err = r.SearchFTS(ctx, "", &Filter{}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits)

	// Type and tag filters apply to both searches.
	// A new version of the file with another type and a tag.
	port.Type, port.Tags = "Host", []string{"prod"}
	port.Content = "---\ntype: Host\ntags: [prod]\n---\n" + port.Body
	port.ContentHash = standInHash(port.Content)
	_, err = r.UpsertConcept(ctx, &port, "test")
	require.NoError(t, err)
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{Type: "Host"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, port.Path, hits[0].Path)
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{Type: "Playbook", IncludeNotCurrent: true}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "only the deprecated one is a Playbook")
	assert.Equal(t, "conventions/old", hits[0].Path)
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{Type: "Playbook"}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "the only Playbook is deprecated")
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{Tags: []string{"prod"}}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, port.Path, hits[0].Path)
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{Tags: []string{"none"}}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits)
	hits, err = r.SearchFTS(ctx, "сервисом", &Filter{BundleID: "00000000-0000-0000-0000-000000000000"}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "another bundle holds nothing of it")
}

func TestEdgesAndNeighbors(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	a := seedConcept(t, r, b.ID, "a", "a", nil)
	c := seedConcept(t, r, b.ID, "c", "c", nil)
	seedConcept(t, r, b.ID, "d", "d", nil)
	require.NoError(t, r.ReplaceEdges(ctx, b.ID, []EdgeInput{
		{Src: "a", Dst: "c", Kind: "link"},
		{Src: "a", Dst: "d", Kind: "source"},
		{Src: "c", Dst: "a", Kind: "link"},
		{Src: "a", Dst: "missing", Kind: "link"},
	}))
	nb, err := r.ListNeighbors(ctx, a.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Neighbor{{Path: "c", Kind: "link", Out: true}, {Path: "d", Kind: "source", Out: true}, {Path: "c", Kind: "link", Out: false}}, nb)

	require.NoError(t, r.ReplaceEdges(ctx, b.ID, []EdgeInput{{Src: "d", Dst: "a", Kind: "link"}}))
	nb, err = r.ListNeighbors(ctx, c.ID)
	require.NoError(t, err)
	assert.Empty(t, nb, "replacing the graph drops the old edges")
	nb, err = r.ListNeighbors(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, []Neighbor{{Path: "d", Kind: "link", Out: false}}, nb)
}

func TestEpisodes(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	id, err := r.InsertEpisode(ctx, b.ID, "tried X, failed because of Y", "agent-1", nil)
	require.NoError(t, err)
	_, err = r.InsertEpisode(ctx, "00000000-0000-0000-0000-000000000000", "no bundle", "agent-1", nil)
	assert.Error(t, err, "a foreign key refuses an unknown bundle")
	eps, err := r.ListEpisodes(ctx, b.ID, 10)
	require.NoError(t, err)
	require.Len(t, eps, 1)
	assert.Equal(t, id, eps[0].ID)
	assert.Equal(t, "agent-1", eps[0].Actor)
}

func TestTokens(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	tok, err := r.CreateToken(ctx, "agent-1", "hash1", "mem_abc", []string{ScopeRead, ScopeWrite}, []string{b.ID}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{b.ID}, tok.BundleIDs)
	assert.True(t, tok.Active())
	assert.True(t, tok.HasScope(ScopeWrite))
	assert.False(t, tok.HasScope(ScopeAdmin))
	assert.True(t, tok.AllowsBundle(b.ID))
	assert.False(t, tok.AllowsBundle("other"))
	_, err = r.CreateToken(ctx, "agent-1", "hash2", "mem_", []string{ScopeRead}, nil, nil)
	assert.Error(t, err, "names are unique")

	got, err := r.GetTokenByHash(ctx, "hash1")
	require.NoError(t, err)
	assert.Equal(t, tok.ID, got.ID)
	assert.Nil(t, got.LastUsedAt)
	require.NoError(t, r.TouchToken(ctx, tok.ID))
	got, err = r.GetTokenByHash(ctx, "hash1")
	require.NoError(t, err)
	assert.NotNil(t, got.LastUsedAt)
	_, err = r.GetTokenByHash(ctx, "nope")
	assert.ErrorIs(t, err, ErrNotFound)

	all, err := r.CreateToken(ctx, "agent-2", "hash2", "mem_def", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, all.BundleIDs)
	assert.True(t, all.AllowsBundle("anything"))

	list, err := r.ListTokens(ctx)
	require.NoError(t, err)
	assert.Len(t, list, 2)
	assert.Equal(t, "agent-2", list[0].Name, "newest first")

	require.NoError(t, r.RevokeToken(ctx, tok.ID, nil))
	require.NoError(t, r.RevokeToken(ctx, tok.ID, nil), "revoking twice is fine")
	got, err = r.GetTokenByHash(ctx, "hash1")
	require.NoError(t, err)
	assert.False(t, got.Active())
	assert.ErrorIs(t, r.RevokeToken(ctx, "00000000-0000-0000-0000-000000000000", nil), ErrNotFound)
}

// The result types serialize in snake_case like every other answer, and a
// JSON column is an object in the output, not the base64 of its bytes.
func TestResultTypesSerializeInSnakeCase(t *testing.T) {
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(ConceptSummary{BundleID: bundleIDZero, Path: "services/chat", Type: "Service", Title: "chat",
		Description: "Telegram bridge", Status: "stable", Version: 2, UpdatedAt: at})
	require.NoError(t, err)
	assert.JSONEq(t, `{"bundle_id":"`+bundleIDZero+`","path":"services/chat","type":"Service","title":"chat",
		"description":"Telegram bridge","status":"stable","version":2,"updated_at":"2026-12-03T10:00:00Z"}`, string(raw))
	assert.NotContains(t, string(raw), "BundleID", "no Go field name reaches a caller")

	raw, err = json.Marshal([]Neighbor{{Path: "services/joy", Kind: "link", Out: true}})
	require.NoError(t, err)
	assert.Equal(t, `[{"path":"services/joy","kind":"link","out":true}]`, string(raw))

	raw, err = json.Marshal(AuditEntry{ID: 7, Actor: "agent", Action: "concept.put", Path: "services/chat", Detail: json.RawMessage(`{"version": 2}`), CreatedAt: at})
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":7,"actor":"agent","action":"concept.put","path":"services/chat","detail":{"version":2},
		"created_at":"2026-12-03T10:00:00Z"}`, string(raw), "the detail is the JSON object, not base64")

	raw, err = json.Marshal(Bundle{Slug: "kb", Settings: json.RawMessage(`{"embedding":{"model":"m"}}`)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"","slug":"kb","title":"","description":"","okf_version":"","settings":{"embedding":{"model":"m"}},
		"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}`, string(raw))
}

func TestLogs(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	require.NoError(t, r.Audit(ctx, "", "import", "import", "", "", nil))
	require.NoError(t, r.Audit(ctx, "", "agent-1", "put", "", "services/chat", []byte(`{"v":2}`)))
	audit, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, audit, 2)
	assert.Equal(t, "put", audit[0].Action)
	assert.Equal(t, "services/chat", audit[0].Path)
	assert.JSONEq(t, `{"v":2}`, string(audit[0].Detail))
	assert.JSONEq(t, `{}`, string(audit[1].Detail))

	score := float32(0.7)
	require.NoError(t, r.QueryLog(ctx, "", "memory_search", "как задеплоить", "", "vector", 150*time.Millisecond, 3, &score))
	require.NoError(t, r.QueryLog(ctx, "", "memory_search", "деплой", "", "fts", 20*time.Millisecond, 0, nil))
	queries, err := r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 2)
	assert.Equal(t, "fts", queries[0].Mode)
	assert.Nil(t, queries[0].TopScore)
	assert.Equal(t, int64(150), int64(queries[1].LatencyMs))
	assert.Equal(t, score, *queries[1].TopScore)

	stats, err := r.QueryStats(ctx)
	require.NoError(t, err)
	require.Len(t, stats, 1)
	assert.Equal(t, int64(2), stats[0].Calls)
	assert.Equal(t, int64(1), stats[0].VectorCalls)
	assert.InDelta(t, 85.0, stats[0].AvgLatencyMs, 0.01)
	assert.InDelta(t, 1.5, stats[0].AvgResults, 0.01)
	assert.NotNil(t, stats[0].LastUsedAt)
}

// No write seals anything: what a write stores is in the database as
// written, column for column — the invariant since 0.2.0 (journal 020). Its other half, that a value 0.1.0
// sealed comes back whole through the decrypt, is TestDecryptForgetsNoColumn
// (crypt_rewrite_test.go).
func TestWritesStorePlaintext(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "plain")
	c := concept(b.ID, "ops/deploy", "Прямой доступ запрещён, всё через ansible")
	c.Title, c.Description = "deploy-flow", "Как деплоится"
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	require.NoError(t, r.ReplaceChunks(ctx, res.ID, []ChunkInput{{Ord: 0, Heading: "Deploy", Text: c.Body}}))
	_, err = r.InsertEpisode(ctx, b.ID, "записал заметку", "agent", nil)
	require.NoError(t, err)
	require.NoError(t, r.QueryLog(ctx, "", "memory_search", "как деплоить", b.ID, "vector", 0, 0, nil))

	// the database holds the text itself, in every content column
	var title, description, body, content, heading, text, version, episode, query string
	var frontmatter []byte
	require.NoError(t, r.db.QueryRow(ctx, `SELECT title, description, frontmatter, body, content
		FROM memory_concepts WHERE id = $1`, res.ID).Scan(&title, &description, &frontmatter, &body, &content))
	require.NoError(t, r.db.QueryRow(ctx, `SELECT heading, text FROM memory_chunks WHERE concept_id = $1`, res.ID).Scan(&heading, &text))
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_concept_versions WHERE concept_id = $1`, res.ID).Scan(&version))
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_episodes WHERE bundle_id = $1::uuid`, b.ID).Scan(&episode))
	require.NoError(t, r.db.QueryRow(ctx, `SELECT query FROM memory_query_log WHERE bundle_id = $1::uuid`, b.ID).Scan(&query))
	assert.Equal(t, c.Title, title)
	assert.Equal(t, c.Description, description)
	assert.JSONEq(t, string(c.Frontmatter), string(frontmatter))
	assert.Equal(t, c.Body, body)
	assert.Equal(t, c.Content, content)
	assert.Equal(t, c.Content, version)
	assert.Equal(t, "Deploy", heading)
	assert.Equal(t, c.Body, text)
	assert.Equal(t, "записал заметку", episode)
	assert.Equal(t, "как деплоить", query)
	assert.Empty(t, sealedColumns(ctx, t, r), "and no text or jsonb column of memory_* holds a sealed value")

	// every read returns it, and the word search finds it
	got, err := r.GetConcept(ctx, b.ID, "ops/deploy")
	require.NoError(t, err)
	assert.Equal(t, c.Content, got.Content)
	assert.Equal(t, c.Title, got.Title)
	assert.JSONEq(t, string(c.Frontmatter), string(got.Frontmatter))
	list, err := r.ListConcepts(ctx, b.ID, "", false)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "deploy-flow", list[0].Title)
	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	assert.Equal(t, c.Content, versions[0].Content)
	contents, err := r.ListConceptContents(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, contents, 1)
	assert.Equal(t, c.Content, contents[0].Content)
	pending, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, c.Body, pending[0].Text)
	fts, err := r.SearchFTS(ctx, "ansible", &Filter{BundleID: b.ID}, 10)
	require.NoError(t, err)
	require.Len(t, fts, 1)
	assert.Equal(t, "deploy-flow", fts[0].Title)
	episodes, err := r.ListEpisodes(ctx, b.ID, 10)
	require.NoError(t, err)
	require.Len(t, episodes, 1)
	assert.Equal(t, "записал заметку", episodes[0].Content)
	queries, err := r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.Equal(t, "как деплоить", queries[0].Query)

	// A repository given a key reads the same: a key opens legacy values and
	// changes nothing else.
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r.SetBox(box)
	got, err = r.GetConcept(ctx, b.ID, "ops/deploy")
	require.NoError(t, err)
	assert.Equal(t, c.Content, got.Content)
	assert.Equal(t, ContentCounts{Plain: 10}, mustCount(ctx, t, r))
}

// A database 0.1.0 left is opened whole: sealed, nothing of it is findable
// by its words — a chunk's text is ciphertext, and the word search index
// holds that — and a process without the key refuses it; decrypted, the
// index follows the text back and the words are findable again.
func TestDecryptAllOpensWhat010Left(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "legacy")
	c := concept(b.ID, "ops/ssh", "Прямой доступ запрещён, всё через ansible")
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	require.NoError(t, r.ReplaceChunks(ctx, res.ID, []ChunkInput{{Ord: 0, Heading: "Deploy", Text: c.Body}}))
	require.NoError(t, r.QueryLog(ctx, "", "memory_search", "как деплоить", b.ID, "vector", 0, 0, nil))
	fts, err := r.SearchFTS(ctx, "ansible", &Filter{BundleID: b.ID}, 10)
	require.NoError(t, err)
	require.Len(t, fts, 1, "plaintext rows are findable by their words")

	sealed := sealAs010(ctx, t, r, box)
	var content string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_concepts WHERE id = $1`, res.ID).Scan(&content))
	assert.True(t, hasPrefix(content), "the row is sealed, as 0.1.0 left it")
	fts, err = r.SearchFTS(ctx, "ansible", &Filter{BundleID: b.ID}, 10)
	require.NoError(t, err)
	assert.Empty(t, fts, "a sealed row's text is ciphertext: no word of the plaintext is in the index")
	_, err = r.GetConcept(ctx, b.ID, "ops/ssh")
	require.Error(t, err, "without the key the read refuses rather than handing out ciphertext")

	r.SetBox(box)
	n, err := r.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, sealed, n)
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_concepts WHERE id = $1`, res.ID).Scan(&content))
	assert.Equal(t, c.Content, content)
	fts, err = r.SearchFTS(ctx, "ansible", &Filter{BundleID: b.ID}, 10)
	require.NoError(t, err)
	require.Len(t, fts, 1, "the index follows the text the rewrite put back")
	queries, err := r.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.Equal(t, "как деплоить", queries[0].Query)
}

// hasPrefix tells a sealed value from a plaintext one.
func hasPrefix(s string) bool { return len(s) > 6 && s[:5] == sealedPrefix }

// detailOf reads one key of an audit row's detail.
func detailOf(t *testing.T, raw []byte, key string) any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m[key]
}

// A write that lands while the decrypt runs is not lost: the rewrite locks
// the rows it walks, so the writer's text is what ends up in the row — not
// the opened text of what the writer had just replaced.
func TestDecryptAllKeepsAConcurrentWrite(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "race")
	res, err := r.UpsertConcept(ctx, concept(b.ID, "ops/deploy", "старый текст"), "test")
	require.NoError(t, err)
	sealed := sealAs010(ctx, t, r, box)
	require.Positive(t, sealed)

	// The writer holds the row: its text replaces the sealed one, and its
	// transaction stays open.
	tx, err := r.db.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	_, err = tx.Exec(ctx, `UPDATE memory_concepts SET content = 'новый текст' WHERE id = $1`, res.ID)
	require.NoError(t, err)

	r.SetBox(box)
	done := make(chan error, 1)
	go func() {
		_, err := r.DecryptAll(ctx)
		done <- err
	}()
	// the rewrite is blocked on the writer's row: wait until it really is
	require.Eventually(t, func() bool {
		var waiting int
		require.NoError(t, r.db.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&waiting))
		return waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "DecryptAll must wait for the row the writer holds")
	require.NoError(t, tx.Commit(ctx))
	require.NoError(t, <-done)

	got, err := r.GetConcept(ctx, b.ID, "ops/deploy")
	require.NoError(t, err)
	assert.Equal(t, "новый текст", got.Content)
	assert.Empty(t, sealedColumns(ctx, t, r), "and everything else was opened")
}

// A vector the provider got wrong is refused before it reaches pgvector, where
// it would fail the batch and leave the chunk unsearchable with no clear cause.
func TestSetChunkEmbeddingsRefusesUnusableVectors(t *testing.T) {
	r := testRepo(t)
	b := seedBundle(t, r, "vec")
	res, err := r.UpsertConcept(t.Context(), concept(b.ID, "a", "текст"), "test")
	require.NoError(t, err)
	require.NoError(t, r.ReplaceChunks(t.Context(), res.ID, []ChunkInput{{Ord: 0, Text: "нулл"}}))

	good := make([]float32, VectorDim)
	good[0] = 1
	nan := make([]float32, VectorDim)
	nan[0], nan[1] = 1, float32(math.NaN())
	zero := make([]float32, VectorDim)

	_, err = r.SetChunkEmbeddings(t.Context(), res.ID, 1, "m", []int{0}, [][]float32{nan})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "NaN")
	_, err = r.SetChunkEmbeddings(t.Context(), res.ID, 1, "m", []int{0}, [][]float32{zero})
	require.Error(t, err)
	_, err = r.SetChunkEmbeddings(t.Context(), res.ID, 1, "m", []int{0}, [][]float32{{1, 2, 3}})
	require.Error(t, err)
	_, err = r.SetChunkEmbeddings(t.Context(), res.ID, 1, "m", []int{0}, nil)
	require.Error(t, err, "a vector per ord")

	pending, err := r.ListPendingChunks(t.Context(), 10, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1, "nothing was written: the chunk is still pending for the next indexing pass")
	_, err = r.SearchVector(t.Context(), nan, &Filter{EmbeddingModel: "m"}, 10)
	require.Error(t, err)
	storeEmbeddings(t.Context(), t, r, res.ID, []int{0}, [][]float32{good})
	pending, err = r.ListPendingChunks(t.Context(), 10, "m")
	require.NoError(t, err)
	assert.Empty(t, pending)
}

// The pending chunks of one concept are that concept's alone, in order, and
// only the ones still without an embedding: what a write of the concept
// embeds. The installation-wide listing is the indexer's.
func TestListPendingChunksOf(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	a := seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Heading: "A", Text: "first"}, {Ord: 1, Heading: "A", Text: "second"}})
	seedConcept(t, r, b.ID, "b", "body", []ChunkInput{{Ord: 0, Heading: "B", Text: "other"}})
	storeEmbeddings(ctx, t, r, a.ID, []int{0}, [][]float32{unit(0)})

	mine, err := r.ListPendingChunksOf(ctx, a.ID, "m")
	require.NoError(t, err)
	assert.Equal(t, []PendingChunk{{ConceptID: a.ID, Ord: 1, Path: "a", Heading: "A", Text: "second", Version: 1}}, mine, "b's chunk is not read, and a's embedded one is done")
	all, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Len(t, all, 2, "the indexer's listing is the whole installation's")
	none, err := r.ListPendingChunksOf(ctx, 9999, "m")
	require.NoError(t, err)
	assert.Empty(t, none)
}

// embeddingOf reads a chunk's stored vector as text.
func embeddingOf(t *testing.T, r *Repo, conceptID int64, ord int) *string {
	t.Helper()
	var got *string
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT embedding::text FROM memory_chunks WHERE concept_id = $1 AND ord = $2`, conceptID, ord).Scan(&got))
	return got
}

// axisOf is where a unit vector's 1 sits: the axis it was stored along.
func axisOf(t *testing.T, r *Repo, conceptID int64, ord int) int {
	t.Helper()
	raw := embeddingOf(t, r, conceptID, ord)
	require.NotNil(t, raw, "chunk %d has no vector", ord)
	for i, part := range strings.Split(strings.Trim(*raw, "[]"), ",") {
		if part == "1" {
			return i
		}
	}
	return -1
}

// rowID reads a chunk row's id.
func rowID(t *testing.T, r *Repo, conceptID int64, ord int) int64 {
	t.Helper()
	var id int64
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT id FROM memory_chunks WHERE concept_id = $1 AND ord = $2`, conceptID, ord).Scan(&id))
	return id
}

// ReplaceChunks is a diff: a chunk whose (heading, text) is unchanged keeps
// its row and its vector — at a new place when a section before it moved
// the chunk on — and only what changed is deleted and inserted pending.
func TestReplaceChunksKeepsUnchangedVectors(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	abc := []ChunkInput{{Ord: 0, Heading: "H", Text: "aaa"}, {Ord: 1, Heading: "H", Text: "bbb"}, {Ord: 2, Heading: "H", Text: "ccc"}}
	c := seedConcept(t, r, b.ID, "a", "body", abc)
	storeEmbeddings(ctx, t, r, c.ID, []int{0, 1, 2}, [][]float32{unit(3), unit(5), unit(7)})
	ids := []int64{rowID(t, r, c.ID, 0), rowID(t, r, c.ID, 1), rowID(t, r, c.ID, 2)}

	// The same chunks again: nothing is written, no row moves.
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, abc))
	assert.Equal(t, ids, []int64{rowID(t, r, c.ID, 0), rowID(t, r, c.ID, 1), rowID(t, r, c.ID, 2)})
	pending, err := r.ListPendingChunksOf(ctx, c.ID, "m")
	require.NoError(t, err)
	assert.Empty(t, pending)

	// A section before the others grows into a chunk: every unchanged chunk
	// moves one place on and keeps its vector; the new one waits.
	moved := []ChunkInput{{Ord: 0, Heading: "H", Text: "xxx"}, {Ord: 1, Heading: "H", Text: "aaa"}, {Ord: 2, Heading: "H", Text: "bbb"}, {Ord: 3, Heading: "H", Text: "ccc"}}
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, moved))
	assert.Equal(t, []int64{ids[0], ids[1], ids[2]}, []int64{rowID(t, r, c.ID, 1), rowID(t, r, c.ID, 2), rowID(t, r, c.ID, 3)}, "the rows moved, the ids did not change")
	assert.Nil(t, embeddingOf(t, r, c.ID, 0), "the new chunk has no vector")
	assert.Equal(t, 3, axisOf(t, r, c.ID, 1), "aaa kept unit(3)")
	assert.Equal(t, 5, axisOf(t, r, c.ID, 2), "bbb kept unit(5)")
	assert.Equal(t, 7, axisOf(t, r, c.ID, 3), "ccc kept unit(7)")
	pending, err = r.ListPendingChunksOf(ctx, c.ID, "m")
	require.NoError(t, err)
	assert.Equal(t, []PendingChunk{{ConceptID: c.ID, Ord: 0, Path: "a", Heading: "H", Text: "xxx", Version: 1}}, pending, "only the new chunk waits")

	// The vector follows the text, not the place: a chunk that keeps its
	// place with another text is a new row.
	swapped := []ChunkInput{{Ord: 0, Heading: "H", Text: "aaa"}, {Ord: 1, Heading: "H", Text: "zzz"}, {Ord: 2, Heading: "H", Text: "bbb"}, {Ord: 3, Heading: "H", Text: "ccc"}}
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, swapped))
	assert.Equal(t, ids[0], rowID(t, r, c.ID, 0), "aaa came back to the front: the same row, moved")
	assert.Nil(t, embeddingOf(t, r, c.ID, 1), "zzz is new")

	// Fewer chunks: the ones that are gone are deleted, the rest keeps
	// its vectors; none leaves nothing.
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, moved[2:])) // bbb at 2, ccc at 3
	assert.Empty(t, pendingOrds(t, r, c.ID))
	assert.Equal(t, 2, countChunks(t, r, c.ID))
	assert.Equal(t, 7, axisOf(t, r, c.ID, 3), "ccc kept unit(7)")
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, nil))
	assert.Zero(t, countChunks(t, r, c.ID))

	// A vector lands only under the version the chunks were cut from, and
	// only on a chunk that has none.
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r.SetBox(box)
	d := seedConcept(t, r, b.ID, "sealed", "body", abc)
	stored, err := r.SetChunkEmbeddings(ctx, d.ID, 7, "m", []int{0}, [][]float32{unit(0)})
	require.NoError(t, err)
	assert.Zero(t, stored, "a version that is not the concept's stores nothing: a late answer")
	pending, err = r.ListPendingChunksOf(ctx, d.ID, "m")
	require.NoError(t, err)
	require.Len(t, pending, 3)
	assert.Equal(t, 1, pending[0].Version)
	stored, err = r.SetChunkEmbeddings(ctx, d.ID, pending[0].Version, "m", []int{0}, [][]float32{unit(0)})
	require.NoError(t, err)
	assert.Equal(t, 1, stored)
	stored, err = r.SetChunkEmbeddings(ctx, d.ID, pending[0].Version, "m", []int{0}, [][]float32{unit(1)})
	require.NoError(t, err)
	assert.Zero(t, stored, "the chunk has a vector already: a second answer changes nothing")
	assert.Equal(t, 0, axisOf(t, r, d.ID, 0), "and the first one stays")
	// Sealed, the diff still reads its rows — a moved row is re-sealed for
	// its new place — so the same chunks are all kept, vector included.
	// (The inputs keep the places they were cut at: aaa moves from 0 to 1.)
	require.NoError(t, r.ReplaceChunks(ctx, d.ID, moved[1:])) // aaa at 1, bbb at 2, ccc at 3
	rows, err := r.storedChunks(ctx, d.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	assert.Equal(t, "aaa", rows[0].Text)
	assert.Equal(t, 0, axisOf(t, r, d.ID, 1), "the vector survived the move")
	assert.Equal(t, []int{2, 3}, pendingOrds(t, r, d.ID), "bbb and ccc wait as they did: kept, not re-made; nothing new waits")
}

// pendingOrds lists the places of a concept's chunks that have no vector.
func pendingOrds(t *testing.T, r *Repo, conceptID int64) []int {
	t.Helper()
	pending, err := r.ListPendingChunksOf(t.Context(), conceptID, "m")
	require.NoError(t, err)
	ords := make([]int, 0, len(pending))
	for _, p := range pending {
		ords = append(ords, p.Ord)
	}
	return ords
}

// countChunks is how many chunk rows a concept has.
func countChunks(t *testing.T, r *Repo, conceptID int64) int {
	t.Helper()
	var n int
	require.NoError(t, r.db.QueryRow(t.Context(), `SELECT count(*) FROM memory_chunks WHERE concept_id = $1`, conceptID).Scan(&n))
	return n
}

// The vector text sent to pgvector: the shortest float32 spelling of every
// component, and nothing else.
func TestVectorLiteral(t *testing.T) {
	tests := []struct {
		name string
		in   []float32
		want string
	}{
		{"unit axes", []float32{0, 1, 0}, "[0,1,0]"},
		{"fractions", []float32{0.1, 0.25, -0.5}, "[0.1,0.25,-0.5]"},
		{"the smallest and the largest", []float32{1e-45, 3.4028235e38}, "[1e-45,3.4028235e+38]"},
		{"negative zero", []float32{float32(math.Copysign(0, -1))}, "[-0]"},
		{"empty", nil, "[]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, vectorLiteral(tt.in))
		})
	}
}

// secondComponent is a unit vector along axis 0 with its second component
// set to x: unusable, but of the right width.
func secondComponent(x float32) []float32 {
	v := unit(0)
	v[1] = x
	return v
}

// validVector is the gate before pgvector, which would fail the whole batch
// on one unusable vector.
func TestValidVector(t *testing.T) {
	tests := []struct {
		name string
		in   []float32
		want bool
	}{
		{"a unit vector", unit(0), true},
		{"a vector of another width", []float32{1}, false},
		{"all zero", make([]float32, VectorDim), false},
		{"one NaN", secondComponent(float32(math.NaN())), false},
		{"one Inf", secondComponent(float32(math.Inf(1))), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, validVector(tt.in))
		})
	}
}

func TestEscapeLike(t *testing.T) {
	assert.Equal(t, `services\_100\%\\`, escapeLike(`services_100%\`), "the LIKE wildcards and the escape itself are literals of the prefix")
	assert.Equal(t, "", escapeLike(""))
}

// A repository over a closed pool answers every method with an error, never
// with a zero value that reads as "nothing found".
func TestRepositoryAgainstAClosedDatabase(t *testing.T) {
	pool := testdb.New(t)
	pool.Close() // the test's own cleanup closes it again, which is a no-op
	r := New(pool)
	ctx := t.Context()
	c := concept(bundleIDZero, "a", "body")
	tests := []struct {
		name string
		call func() error
	}{
		{"UpsertBundle", func() error { _, err := r.UpsertBundle(ctx, "kb", "t", "d", "0.3", nil); return err }},
		{"GetBundle", func() error { _, err := r.GetBundle(ctx, "kb"); return err }},
		{"ListBundles", func() error { _, err := r.ListBundles(ctx); return err }},
		{"DeleteBundle", func() error { return r.DeleteBundle(ctx, "kb", nil) }},
		{"UpsertConcept", func() error { _, err := r.UpsertConcept(ctx, c, "test"); return err }},
		{"UpsertConceptIf", func() error {
			_, err := r.UpsertConceptIf(ctx, c, "test", WriteOptions{ExpectedVersion: 2, Audit: &AuditRow{Action: "concept.put"}})
			return err
		}},
		{"GetConcept", func() error { _, err := r.GetConcept(ctx, bundleIDZero, "a"); return err }},
		{"ListConcepts", func() error { _, err := r.ListConcepts(ctx, bundleIDZero, "", false); return err }},
		{"DeleteConceptsNotIn", func() error { _, _, err := r.DeleteConceptsNotIn(ctx, bundleIDZero, nil, nil); return err }},
		{"ListVersions", func() error { _, err := r.ListVersions(ctx, 1); return err }},
		{"ReplaceChunks", func() error { return r.ReplaceChunks(ctx, 1, []ChunkInput{{Ord: 0, Text: "x"}}) }},
		{"SetChunkEmbeddings", func() error {
			_, err := r.SetChunkEmbeddings(ctx, 1, 1, "m", []int{0}, [][]float32{unit(0)})
			return err
		}},
		{"ListPendingChunks", func() error { _, err := r.ListPendingChunks(ctx, 10, "m"); return err }},
		{"ListPendingChunksAfter", func() error {
			_, err := r.ListPendingChunksAfter(ctx, 10, "m", ChunkKey{ConceptID: 1, Ord: 1})
			return err
		}},
		{"ListPendingChunksOf", func() error { _, err := r.ListPendingChunksOf(ctx, 1, "m"); return err }},
		{"ReplaceEdges", func() error {
			return r.ReplaceEdges(ctx, bundleIDZero, []EdgeInput{{Src: "a", Dst: "b", Kind: "link"}})
		}},
		{"ListNeighbors", func() error { _, err := r.ListNeighbors(ctx, 1); return err }},
		{"InsertEpisode", func() error { _, err := r.InsertEpisode(ctx, bundleIDZero, "note", "agent", nil); return err }},
		{"ListEpisodes", func() error { _, err := r.ListEpisodes(ctx, bundleIDZero, 10); return err }},
		{"ListConceptContents", func() error { _, err := r.ListConceptContents(ctx, bundleIDZero); return err }},
		{"CountPendingChunks", func() error { _, err := r.CountPendingChunks(ctx, "", "m"); return err }},
		{"Audit", func() error { return r.Audit(ctx, "", "a", "act", "", "", nil) }},
		{"QueryLog", func() error { return r.QueryLog(ctx, "", "t", "q", "", "vector", 0, 0, nil) }},
		{"RecentAudit", func() error { _, err := r.RecentAudit(ctx, 10); return err }},
		{"RecentQueries", func() error { _, err := r.RecentQueries(ctx, 10); return err }},
		{"QueryStats", func() error { _, err := r.QueryStats(ctx); return err }},
		{"CreateToken", func() error { _, err := r.CreateToken(ctx, "n", "h", "p", []string{ScopeRead}, nil, nil); return err }},
		{"GetTokenByHash", func() error { _, err := r.GetTokenByHash(ctx, "h"); return err }},
		{"GetToken", func() error { _, err := r.GetToken(ctx, bundleIDZero); return err }},
		{"ListTokens", func() error { _, err := r.ListTokens(ctx); return err }},
		{"RevokeToken", func() error { return r.RevokeToken(ctx, bundleIDZero, nil) }},
		{"TouchToken", func() error { return r.TouchToken(ctx, bundleIDZero) }},
		{"GetTokenByName", func() error { _, err := r.GetTokenByName(ctx, "n"); return err }},
		{"SearchVector", func() error { _, err := r.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10); return err }},
		{"SearchFTS", func() error { _, err := r.SearchFTS(ctx, "word", &Filter{}, 10); return err }},
		{"CountContent", func() error { _, err := r.CountContent(ctx); return err }},
		{"CheckContent", func() error { _, err := r.CheckContent(ctx); return err }},
		{"ProveContentKey", func() error { return r.ProveContentKey(ctx) }},
		{"DecryptAll", func() error { _, err := r.DecryptAll(ctx); return err }},
		{"ClaimTask", func() error { _, _, err := r.ClaimTask(ctx, 1, bundleIDZero, "holder", time.Minute); return err }},
		{"ClaimNextReadyTask", func() error {
			_, _, err := r.ClaimNextReadyTask(ctx, bundleIDZero, "", bundleIDZero, "holder", time.Minute)
			return err
		}},
		{"RenewTaskLease", func() error { _, _, err := r.RenewTaskLease(ctx, 1, bundleIDZero, time.Minute); return err }},
		{"GetTaskLease", func() error { _, _, err := r.GetTaskLease(ctx, 1); return err }},
		{"ListTaskLeases", func() error { _, err := r.ListTaskLeases(ctx, bundleIDZero); return err }},
		{"ListHeldTasks", func() error { _, err := r.ListHeldTasks(ctx, bundleIDZero); return err }},
		{"ReleaseTaskLease", func() error { _, err := r.ReleaseTaskLease(ctx, 1, bundleIDZero); return err }},
		{"ExpireTaskLeases", func() error { _, err := r.ExpireTaskLeases(ctx, 10); return err }},
		{"ListConceptsByType", func() error { _, err := r.ListConceptsByType(ctx, bundleIDZero, "Task", TypedQuery{}); return err }},
		{"ListDependsOn", func() error { _, err := r.ListDependsOn(ctx, bundleIDZero, []int64{1}); return err }},
		{"Changes", func() error { _, _, err := r.Changes(ctx, 0, 10, nil); return err }},
		{"DeleteConceptsNotIn audited", func() error {
			_, _, err := r.DeleteConceptsNotIn(ctx, bundleIDZero, nil, &AuditRow{Actor: "a", Action: "concept.delete"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "closed pool", "the cause is named: %v", err)
		})
	}
}

// The reads that answer from structural columns only — paths, link kinds,
// statuses, holder names, counts — carry no content column at all: they work
// with no key and nothing sealed can be in their answer. Every other read
// opens what it returns (the tests above), so no path hands out ciphertext.
func TestStructuralReadsCarryNoContent(t *testing.T) {
	withKey := testRepo(t)
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	withKey.SetBox(box)
	ctx := t.Context()
	b := seedBundle(t, withKey, "sealed")
	seedTask(t, withKey, b.ID, "tasks/b", okf.TaskDone)
	row := task(b.ID, "tasks/a", okf.TaskOpen)
	row.Title = "A sealed title"
	res, err := withKey.UpsertConcept(ctx, row, "test")
	require.NoError(t, err)
	row.ID = res.ID
	require.NoError(t, withKey.ReplaceEdges(ctx, b.ID, []EdgeInput{{Src: "tasks/a", Dst: "tasks/b", Kind: okf.EdgeDependsOn}}))
	_, ok, err := withKey.ClaimTask(ctx, row.ID, tokenID(1), "holder", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	sealAs010(ctx, t, withKey, box) // a database 0.1.0 left, claimed task and all

	bare := New(withKey.db) // no key: an open would fail
	neighbors, err := bare.ListNeighbors(ctx, row.ID)
	require.NoError(t, err)
	deps, err := bare.ListDependsOn(ctx, b.ID, []int64{row.ID})
	require.NoError(t, err)
	leases, err := bare.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	_, err = bare.ListVersions(ctx, row.ID)
	require.Error(t, err, "a version row holds content: it is opened, and needs the key")
	_, _, err = bare.GetTaskLease(ctx, row.ID)
	require.NoError(t, err)
	pending, err := bare.CountPendingChunks(ctx, b.ID, "m")
	require.NoError(t, err)
	for name, v := range map[string]any{"neighbors": neighbors, "depends_on": deps, "leases": leases} {
		raw, merr := json.Marshal(v)
		require.NoError(t, merr)
		assert.NotContains(t, string(raw), "enc1:", "%s carry no sealed value", name)
	}
	assert.Equal(t, []Neighbor{{Path: "tasks/b", Kind: okf.EdgeDependsOn, Out: true}}, neighbors)
	assert.Equal(t, []DependencyEdge{{SrcPath: "tasks/a", DstPath: "tasks/b", DstStatus: okf.TaskDone}}, deps)
	assert.Equal(t, "holder", leases[0].Holder)
	assert.Zero(t, pending)
}

// bundleIDZero is a well-formed bundle id for the queries that need one.
const bundleIDZero = "00000000-0000-0000-0000-000000000000"

// A repository with another key than the one that sealed a 0.1.0 database,
// or with none, refuses every read of it: it never hands out ciphertext.
func TestReadPathsWithTheWrongKey(t *testing.T) {
	pool := testdb.New(t)
	plain := New(pool)
	ctx := t.Context()
	b := seedBundle(t, plain, "sealed")
	c := seedConcept(t, plain, b.ID, "a", "body", []ChunkInput{{Ord: 0, Heading: "H", Text: "chunk"}, {Ord: 1, Heading: "H", Text: "still pending"}})
	c.Title, c.Description = "A title", "A description"
	_, err := plain.UpsertConcept(ctx, &c, "test")
	require.NoError(t, err)
	storeEmbeddings(ctx, t, plain, c.ID, []int{0}, [][]float32{unit(0)})
	_, err = plain.InsertEpisode(ctx, b.ID, "note", "agent", nil)
	require.NoError(t, err)
	require.NoError(t, plain.QueryLog(ctx, "", "memory_search", "query", "", "vector", 0, 0, nil))

	key, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed := sealAs010(ctx, t, plain, key)
	require.Positive(t, sealed)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	for _, repo := range []*Repo{New(pool), func() *Repo { r := New(pool); r.SetBox(other); return r }()} {
		reads := []struct {
			name string
			call func() error
		}{
			{"GetConcept", func() error { _, err := repo.GetConcept(ctx, b.ID, "a"); return err }},
			{"ListConcepts", func() error { _, err := repo.ListConcepts(ctx, b.ID, "", false); return err }},
			{"ListVersions", func() error { _, err := repo.ListVersions(ctx, c.ID); return err }},
			{"ListPendingChunks", func() error { _, err := repo.ListPendingChunks(ctx, 10, "m"); return err }},
			{"ListConceptContents", func() error { _, err := repo.ListConceptContents(ctx, b.ID); return err }},
			{"ListEpisodes", func() error { _, err := repo.ListEpisodes(ctx, b.ID, 10); return err }},
			{"RecentQueries", func() error { _, err := repo.RecentQueries(ctx, 10); return err }},
			{"ListConceptsByType", func() error {
				_, err := repo.ListConceptsByType(ctx, b.ID, "Playbook", TypedQuery{}) // the task and skill listings
				return err
			}},
			{"SearchVector", func() error {
				_, err := repo.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10) // the embedded chunk is a hit; its text does not open
				return err
			}},
		}
		for _, read := range reads {
			t.Run(read.name, func(t *testing.T) {
				err := read.call()
				require.Error(t, err)
				assert.Contains(t, err.Error(), "sealed")
			})
		}
		_, err = repo.CheckContent(ctx)
		require.Error(t, err)
	}
	// With the key that sealed it, every one of those reads opens.
	withKey := New(pool)
	withKey.SetBox(key)
	hits, err := withKey.SearchVector(ctx, unit(0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "chunk", hits[0].Text)
	assert.Equal(t, key.KeyID(), withKey.KeyID())
	assert.True(t, withKey.Enabled())
	assert.False(t, New(pool).Enabled())
	assert.Empty(t, New(pool).KeyID())
	assert.Equal(t, ContentCounts{Sealed: sealed}, mustCount(ctx, t, withKey))
}

// The expected version of a write is checked in the write's transaction,
// under the row lock: a concept at another version refuses the write, so
// does one that does not exist; unchanged content at or past the version
// read is a no-op, and below it a conflict.
func TestUpsertConceptIfVersion(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConcept(ctx, concept(b.ID, "a", "one"), "test")
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 1, Created: true}, res)

	// The version the caller read lets the write through.
	v2 := concept(b.ID, "a", "two")
	got, err := r.UpsertConceptIfVersion(ctx, v2, "agent", 1)
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: true, Version: 2}, got)

	// The same call again — its answer was lost — is a no-op success: the
	// content sent is what is stored, at or past the version it read.
	got, err = r.UpsertConceptIfVersion(ctx, v2, "agent", 1)
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: false, Version: 2}, got)

	// Changed content at a stale version is refused, and the error names the
	// stored one.
	got, err = r.UpsertConceptIfVersion(ctx, concept(b.ID, "a", "three"), "agent", 1)
	require.ErrorIs(t, err, ErrVersionConflict)
	var conflict *VersionConflictError
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, VersionConflictError{Path: "a", Stored: 2, Expected: 1}, *conflict)
	assert.Zero(t, got)
	stored, err := r.GetConcept(ctx, b.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, 2, stored.Version)
	assert.Equal(t, "two", stored.Body)
	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	assert.Len(t, versions, 2, "nothing was written")

	// Unchanged content below the expected version: the caller read a
	// version that is not the stored one — a conflict, not a no-op.
	_, err = r.UpsertConceptIfVersion(ctx, v2, "agent", 3)
	require.ErrorIs(t, err, ErrVersionConflict)
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, VersionConflictError{Path: "a", Stored: 2, Expected: 3}, *conflict)

	// The same content at the right version is a no-op.
	got, err = r.UpsertConceptIfVersion(ctx, v2, "agent", 2)
	require.NoError(t, err)
	assert.Equal(t, UpsertConceptResult{ID: res.ID, Changed: false, Version: 2}, got)

	// A concept that does not exist yet with an expected version: a conflict
	// that is also not found. Zero creates it — once: a concept that is
	// there is refused, whatever the content.
	fresh := concept(b.ID, "new", "n")
	_, err = r.UpsertConceptIfVersion(ctx, fresh, "agent", 3)
	require.ErrorIs(t, err, ErrVersionConflict)
	assert.ErrorIs(t, err, ErrNotFound, "it says the concept is missing too")
	require.ErrorAs(t, err, &conflict)
	assert.Equal(t, VersionConflictError{Path: "new", Expected: 3}, *conflict)
	_, err = r.GetConcept(ctx, b.ID, "new")
	assert.ErrorIs(t, err, ErrNotFound, "nothing was created")
	got, err = r.UpsertConceptIfVersion(ctx, fresh, "agent", 0)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Version)
	assert.True(t, got.Created)

	// Creation only, on a concept that is there: the same content does not
	// make it pass, and the error is not "not found".
	for name, o := range map[string]WriteOptions{
		"UpsertConceptIfVersion": {ExpectedVersion: 0, MustNotExist: true},
		"MustNotExist alone":     {MustNotExist: true},
	} {
		_, err = r.UpsertConceptIf(ctx, fresh, "agent", o)
		require.ErrorIs(t, err, ErrVersionConflict, name)
		assert.NotErrorIs(t, err, ErrNotFound, name)
		require.ErrorAs(t, err, &conflict, name)
		assert.Equal(t, VersionConflictError{Path: "new", Stored: 1, MustNotExist: true}, *conflict, name)
	}
	assert.EqualError(t, (&VersionConflictError{Path: "new", Stored: 1, MustNotExist: true}), "capsa: version conflict: new exists, at version 1; it was to be created new")
	stored, err = r.GetConcept(ctx, b.ID, "new")
	require.NoError(t, err)
	assert.Equal(t, 1, stored.Version, "nothing was written over it")
}

// The audit row of a concept write is written in the write's transaction: it
// is there whenever the write is, and a row that cannot be written takes the
// write back with it.
func TestConceptWriteRecordsItsAuditRow(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := concept(b.ID, "a", "one")
	audit := AuditRow{Actor: "agent", Action: "concept.edit", Extra: map[string]any{"op": "replace", "heading": 3}}
	_, err := r.UpsertConceptIf(ctx, c, "agent", WriteOptions{Audit: &audit})
	require.NoError(t, err)
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "concept.edit", rows[0].Action)
	assert.Equal(t, "a", rows[0].Path)
	assert.Equal(t, "agent", rows[0].Actor)
	for key, want := range map[string]any{"op": "replace", "heading": float64(3), "created": true, "changed": true, "version": float64(1), "hash": c.ContentHash} {
		assert.Equal(t, want, detailOf(t, rows[0].Detail, key), key)
	}

	// An unchanged write records a row that says nothing changed.
	audit.Extra = nil
	_, err = r.UpsertConceptIf(ctx, c, "agent", WriteOptions{Audit: &audit})
	require.NoError(t, err)
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, false, detailOf(t, rows[0].Detail, "changed"), "the row of a no-op says so")

	// A row that cannot be written takes the write back: the token id is not a uuid.
	bad := AuditRow{TokenID: "not-a-uuid", Actor: "agent", Action: "concept.put"}
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "b", "two"), "agent", WriteOptions{Audit: &bad})
	require.Error(t, err)
	_, err = r.GetConcept(ctx, b.ID, "b")
	assert.ErrorIs(t, err, ErrNotFound, "the write went back with its row")
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 2, "and nothing half-landed")

	// Without an audit the write is the import's: no row.
	_, err = r.UpsertConcept(ctx, concept(b.ID, "c", "three"), "import")
	require.NoError(t, err)
	rows, _ = r.RecentAudit(ctx, 10)
	assert.Len(t, rows, 2)
}

// A write that changes content is refused while another token holds a lease
// on the concept (ErrLeaseHeld): the transition's claim was taken over after
// its holder last looked. The holder's own row lets its write through, the
// rule without a token refuses on any live lease, and an unchanged write
// writes nothing and is never refused.
func TestConceptWriteUnderALease(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	row := task(b.ID, "tasks/a", okf.TaskOpen)
	res, err := r.UpsertConcept(ctx, row, "test")
	require.NoError(t, err)
	_, ok, err := r.ClaimTask(ctx, res.ID, tokenID(1), "holder", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	next := task(b.ID, "tasks/a", okf.TaskDone)

	for name, o := range map[string]WriteOptions{
		"another token":  {ExceptLeaseOf: tokenID(2)},
		"the janitor":    {AnyLeaseRefuses: true},
		"the holder too": {ExceptLeaseOf: tokenID(1), AnyLeaseRefuses: true},
	} {
		_, err := r.UpsertConceptIf(ctx, next, "w", o)
		assert.ErrorIs(t, err, ErrLeaseHeld, name)
	}
	stored, err := r.GetConcept(ctx, b.ID, "tasks/a")
	require.NoError(t, err)
	assert.Equal(t, 1, stored.Version, "nothing was written")

	// The holder's own row is not in its way.
	got, err := r.UpsertConceptIf(ctx, next, "w", WriteOptions{ExceptLeaseOf: tokenID(1)})
	require.NoError(t, err)
	assert.Equal(t, 2, got.Version)

	// Unchanged content under a foreign lease: no write, no refusal.
	got, err = r.UpsertConceptIf(ctx, next, "w", WriteOptions{ExceptLeaseOf: tokenID(2)})
	require.NoError(t, err)
	assert.False(t, got.Changed)

	// An ordinary put carries no guard.
	reopened := task(b.ID, "tasks/a", okf.TaskOpen)
	got, err = r.UpsertConcept(ctx, reopened, "agent")
	require.NoError(t, err)
	assert.Equal(t, 3, got.Version)
}

// The two rules count different things once a lease runs out and its row
// is still there (the janitor sweeps it at its next pass). A token's rule
// counts rows: another token's put waits, and the token that wants the
// task claims it. The rule without a token counts live leases: a writer
// that cannot claim — the import, the CLI's lint fix — writes the task as
// the free task it is.
func TestLeaseGuardCountsRowsForATokenAndLiveLeasesWithoutOne(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	for _, p := range []string{"tasks/token", "tasks/tokenless"} {
		c := seedTask(t, r, b.ID, p, okf.TaskInProgress)
		_, ok, err := r.ClaimTask(ctx, c.ID, tokenID(1), "worker", testLease)
		require.NoError(t, err)
		require.True(t, ok)
		expire(t, r, c.ID)
	}
	next := func(p string) *Concept { return task(b.ID, p, okf.TaskDone) }

	_, err := r.UpsertConceptIf(ctx, next("tasks/token"), "w", WriteOptions{ExceptLeaseOf: tokenID(2)})
	assert.ErrorIs(t, err, ErrLeaseHeld, "another token waits for the janitor")
	_, err = r.UpsertConceptIf(ctx, next("tasks/tokenless"), "w", WriteOptions{AnyLeaseRefuses: true})
	require.NoError(t, err, "a lease that ran out does not refuse a writer that cannot claim")
	stored, err := r.GetConcept(ctx, b.ID, "tasks/tokenless")
	require.NoError(t, err)
	assert.Equal(t, 2, stored.Version, "written as the free task it is")
	stored, err = r.GetConcept(ctx, b.ID, "tasks/token")
	require.NoError(t, err)
	assert.Equal(t, 1, stored.Version, "nothing was written over the token's task")
}

// --prune does not delete a task a live lease sits on, and says how many it
// kept; a task whose lease ran out is deleted like any other, and every
// deleted concept still gets its row.
func TestDeleteConceptsNotInKeepsAHeldTask(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	held := seedTask(t, r, b.ID, "tasks/held", okf.TaskInProgress)
	_, ok, err := r.ClaimTask(ctx, held.ID, tokenID(1), "worker", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	ranOut := seedTask(t, r, b.ID, "tasks/ran-out", okf.TaskInProgress)
	_, ok, err = r.ClaimTask(ctx, ranOut.ID, tokenID(1), "worker", testLease)
	require.NoError(t, err)
	require.True(t, ok)
	expire(t, r, ranOut.ID)
	seedConcept(t, r, b.ID, "notes/gone", "text", nil)
	seedConcept(t, r, b.ID, "notes/stays", "text", nil)

	// The directory no longer names the two tasks and the note; the held
	// task is kept, the other two go.
	gone, kept, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"notes/stays"},
		&AuditRow{Actor: "cli", Action: "concept.delete"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), gone, "the note and the task whose lease ran out")
	assert.Equal(t, int64(1), kept, "the held task, though the directory lost it")
	for _, p := range []string{"notes/stays", "tasks/held"} {
		_, err := r.GetConcept(ctx, b.ID, p)
		assert.NoError(t, err, p)
	}
	for _, p := range []string{"notes/gone", "tasks/ran-out"} {
		_, err := r.GetConcept(ctx, b.ID, p)
		assert.ErrorIs(t, err, ErrNotFound, p)
	}
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	var deleted []string
	for _, row := range rows {
		if row.Action == "concept.delete" {
			deleted = append(deleted, row.Path)
		}
	}
	assert.ElementsMatch(t, []string{"notes/gone", "tasks/ran-out"}, deleted, "a row per deleted concept, none for the kept one")
	lease, has, err := r.GetTaskLease(ctx, held.ID)
	require.NoError(t, err)
	assert.True(t, has && lease.Live, "the holder's lease is intact")
}

// A write's own answer is never prefixed with the transaction's: called on
// the pool, outside any InTx, a conflict reads "capsa: version conflict: …"
// — where a blanket "begin: " used to sit in front of it, because
// pgx.BeginFunc hands the closure's error back like a failure to begin.
func TestAnAnswerIsNeverPrefixedWithBegin(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConcept(ctx, concept(b.ID, "a", "one"), "test")
	require.NoError(t, err)
	_, err = r.UpsertConceptIfVersion(ctx, concept(b.ID, "a", "two"), "agent", 5)
	require.ErrorIs(t, err, ErrVersionConflict)
	assert.EqualError(t, err, "capsa: version conflict: a is at version 1, not 5")
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", "two"), "agent", WriteOptions{MustNotExist: true})
	assert.EqualError(t, err, "capsa: version conflict: a exists, at version 1; it was to be created new")
}

// Two first writes to one path: the second's insert meets the first's row
// as a unique violation, which the write answers as the conflict it is —
// for a create-only write the wording it would have had seeing the row, for
// an unconditional one a request to read and decide — where it used to
// answer the database's error over MCP. The violation here is PostgreSQL's
// own (a second raw insert of the key), and the visible-row path is walked
// end to end.
func TestACreatedMeanwhileIsAConflict(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := concept(b.ID, "a", "one")
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `INSERT INTO memory_concepts (bundle_id, path, type, title, description, tags, status, frontmatter, body, content, content_hash, created_by)
		VALUES ($1, $2, 'Playbook', 'a', '', '{}', 'stable', '{}', '', '', 'x', 'test')`, b.ID, "a")
	require.Error(t, err)
	require.True(t, isDuplicateKey(err), "the database's answer is the one the store maps: %v", err)
	for name, o := range map[string]WriteOptions{"create only": {MustNotExist: true}, "unconditional": {}} {
		conflict := createdMeanwhile(c, o)
		require.ErrorIs(t, conflict, ErrVersionConflict, name)
		assert.NotErrorIs(t, conflict, ErrNotFound, name)
		var got *VersionConflictError
		require.ErrorAs(t, conflict, &got, name)
		assert.Equal(t, 1, got.Stored, name)
		assert.Equal(t, o.MustNotExist, got.MustNotExist, name)
	}
	assert.EqualError(t, createdMeanwhile(c, WriteOptions{MustNotExist: true}), "capsa: version conflict: a exists, at version 1; it was to be created new")
	assert.EqualError(t, createdMeanwhile(c, WriteOptions{}), "capsa: version conflict: a was created meanwhile, at version 1; read it and decide")

	// The same answer through the write, where the row is there to be seen.
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", "another"), "b", WriteOptions{MustNotExist: true})
	assert.EqualError(t, err, "capsa: version conflict: a exists, at version 1; it was to be created new")
	stored, err := r.GetConcept(ctx, b.ID, "a")
	require.NoError(t, err)
	assert.Equal(t, res.Version, stored.Version, "nothing was written over the first")
	assert.Equal(t, "one", stored.Body)
}

// A concept of a bundle that does not exist is refused by the foreign key,
// not stored: the repository's errors carry the statement's cause.
func TestUpsertConceptOfAnUnknownBundle(t *testing.T) {
	r := testRepo(t)
	_, err := r.UpsertConcept(t.Context(), concept(bundleIDZero, "a", "body"), "test")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upsert concept:")
	assert.NotContains(t, err.Error(), "upsert concept: insert concept:", "one operation prefix per call")
	assert.Contains(t, err.Error(), "violates foreign key constraint")
}

// A page of a bundle's concepts is in path order, starts after the cursor,
// and holds at most limit rows (0: every one of them).
// A listing of pending chunks resumes after a key, in its own order: what a
// pass uses to walk the chunks and leave a refused one behind it.
func TestListPendingChunksAfter(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	a := seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Text: "a0"}, {Ord: 1, Text: "a1"}})
	mid := seedConcept(t, r, b.ID, "b", "body", []ChunkInput{{Ord: 0, Text: "b0"}})
	c := seedConcept(t, r, b.ID, "c", "body", []ChunkInput{{Ord: 0, Text: "c0"}, {Ord: 1, Text: "c1"}})

	keys := func(rows []PendingChunk) []ChunkKey {
		out := make([]ChunkKey, len(rows))
		for i, row := range rows {
			out[i] = ChunkKey{ConceptID: row.ConceptID, Ord: row.Ord}
		}
		return out
	}
	all, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Equal(t, []ChunkKey{{a.ID, 0}, {a.ID, 1}, {mid.ID, 0}, {c.ID, 0}, {c.ID, 1}}, keys(all), "oldest concept first")

	page, err := r.ListPendingChunksAfter(ctx, 2, "m", ChunkKey{})
	require.NoError(t, err)
	assert.Equal(t, keys(all[:2]), keys(page))
	page, err = r.ListPendingChunksAfter(ctx, 2, "m", keys(all)[1])
	require.NoError(t, err)
	assert.Equal(t, keys(all[2:4]), keys(page), "from after the second chunk on")
	page, err = r.ListPendingChunksAfter(ctx, 2, "m", keys(all)[4])
	require.NoError(t, err)
	assert.Empty(t, page, "the end of the pending chunks")

	// A chunk embedded meanwhile is not pending any more, wherever it sits.
	storeEmbeddings(ctx, t, r, c.ID, []int{0}, [][]float32{unit(3)})
	page, err = r.ListPendingChunksAfter(ctx, 10, "m", keys(all)[1])
	require.NoError(t, err)
	assert.Equal(t, []ChunkKey{{mid.ID, 0}, {c.ID, 1}}, keys(page), "b's chunk, then c's second: c's first has its vector")
}

func TestListConceptsPage(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	for _, p := range []string{"a/1", "a/2", "a/3", "a/4", "a/5"} {
		seedConcept(t, r, b.ID, p, "body "+p, nil)
	}
	paths := func(rows []ConceptSummary) []string {
		out := make([]string, len(rows))
		for i, c := range rows {
			out[i] = c.Path
		}
		return out
	}
	page, err := r.ListConceptsPage(ctx, b.ID, "", "", 2, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"a/1", "a/2"}, paths(page))
	page, err = r.ListConceptsPage(ctx, b.ID, "", "a/2", 2, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"a/3", "a/4"}, paths(page))
	page, err = r.ListConceptsPage(ctx, b.ID, "", "a/4", 2, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"a/5"}, paths(page))
	page, err = r.ListConceptsPage(ctx, b.ID, "", "a/5", 2, false)
	require.NoError(t, err)
	assert.Empty(t, page, "a cursor past the end is an empty page")
	page, err = r.ListConceptsPage(ctx, b.ID, "", "", 0, false)
	require.NoError(t, err)
	assert.Len(t, page, 5, "a limit of zero is no limit")
	page, err = r.ListConceptsPage(ctx, b.ID, "a/", "a/1", 10, false)
	require.NoError(t, err)
	assert.Len(t, page, 4, "the prefix narrows, the cursor skips")
	all, err := r.ListConcepts(ctx, b.ID, "", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"a/1", "a/2", "a/3", "a/4", "a/5"}, paths(all), "ListConcepts is the whole bundle")
}
