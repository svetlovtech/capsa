package store

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedEveryTable writes sealed content of every kind through the repository,
// with its box, and returns the concept.
func seedEveryTable(t *testing.T, r *Repo) *Bundle {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := concept(b.ID, "a", "body")
	c.Title, c.Description = "A title", "A description"
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	c.ID = res.ID
	require.NoError(t, r.ReplaceChunks(ctx, c.ID, []ChunkInput{{Ord: 0, Heading: "H", Text: "chunk"}}))
	_, err = r.InsertEpisode(ctx, b.ID, "note", "agent", nil)
	require.NoError(t, err)
	require.NoError(t, r.QueryLog(ctx, "", "memory_search", "query", "", "vector", 0, 0, nil))
	return b
}

// CountContent counts every content column; the mass rewrites move the
// whole count from one side to the other.
func TestCountContentCountsEveryColumn(t *testing.T) {
	r := testRepo(t)
	counts, err := r.CountContent(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{}, counts)

	seedEveryTable(t, r) // 5 concept columns, 1 version, 2 chunk columns, 1 episode, 1 query
	counts, err = r.CountContent(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: 10}, counts)

	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r.SetBox(box)
	n, err := r.EncryptAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 10, n, "one change per value")
	counts, err = r.CountContent(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Sealed: 10}, counts)

	n, err = r.DecryptAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 10, n)
	counts, err = r.CountContent(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: 10}, counts)
}

// proveKey opens the first sealed value of every table through the same
// row helpers the read paths use. A value that does not open where it lies
// — sealed with another key, or moved to another row — stops the startup
// check with the table named.
func TestCheckContentNamesTheTableThatDoesNotOpen(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)

	t.Run("every table opens", func(t *testing.T) {
		r := testRepo(t)
		r.SetBox(box)
		seedEveryTable(t, r)
		counts, err := r.CheckContent(t.Context())
		require.NoError(t, err)
		assert.Equal(t, ContentCounts{Sealed: 10}, counts)
	})
	t.Run("another key", func(t *testing.T) {
		r := testRepo(t)
		r.SetBox(box)
		seedEveryTable(t, r)
		r.SetBox(other)
		_, err := r.CheckContent(t.Context())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not open the stored content")
		assert.Contains(t, err.Error(), "memory_concepts:", "the first table with sealed content is where it fails")
	})
	t.Run("a concept moved to another path", func(t *testing.T) {
		r := testRepo(t)
		r.SetBox(box)
		b := seedEveryTable(t, r)
		c, err := r.GetConcept(t.Context(), b.ID, "a")
		require.NoError(t, err)
		moved := seedConcept(t, r, b.ID, "moved", "x", nil)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_concepts SET content = $2 WHERE id = $1`, moved.ID, sealedColumn(t, r, `SELECT content FROM memory_concepts WHERE id = $1`, c.ID))
		require.NoError(t, err)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_concepts SET content = '' WHERE id = $1`, c.ID)
		require.NoError(t, err)
		_, err = r.CheckContent(t.Context())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_concepts:")
		assert.Contains(t, err.Error(), "does not open")
	})
	t.Run("a chunk moved to another chunk", func(t *testing.T) {
		r := testRepo(t)
		r.SetBox(box)
		b := seedEveryTable(t, r)
		c, err := r.GetConcept(t.Context(), b.ID, "a")
		require.NoError(t, err)
		other := seedConcept(t, r, b.ID, "moved", "x", []ChunkInput{{Ord: 0, Heading: "H", Text: "plain"}})
		sealed := sealedColumn(t, r, `SELECT text FROM memory_chunks WHERE concept_id = $1`, c.ID)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_chunks SET text = $2 WHERE concept_id = $1`, other.ID, sealed)
		require.NoError(t, err)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_chunks SET text = '' WHERE concept_id = $1`, c.ID)
		require.NoError(t, err)
		_, err = r.CheckContent(t.Context())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_chunks:")
	})
	t.Run("a version moved to another concept", func(t *testing.T) {
		r := testRepo(t)
		r.SetBox(box)
		b := seedEveryTable(t, r)
		c, err := r.GetConcept(t.Context(), b.ID, "a")
		require.NoError(t, err)
		moved := seedConcept(t, r, b.ID, "moved", "x", nil)
		sealed := sealedColumn(t, r, `SELECT content FROM memory_concept_versions WHERE concept_id = $1`, c.ID)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_concept_versions SET content = $2 WHERE concept_id = $1`, moved.ID, sealed)
		require.NoError(t, err)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_concept_versions SET content = '' WHERE concept_id = $1`, c.ID)
		require.NoError(t, err)
		_, err = r.CheckContent(t.Context())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_concept_versions:")
	})
	t.Run("an episode moved within its bundle, a query moved to another row", func(t *testing.T) {
		// The known limit: these two are bound to their bundle and table,
		// not to their row, so a move within them opens.
		r := testRepo(t)
		r.SetBox(box)
		b := seedEveryTable(t, r)
		second, err := r.InsertEpisode(t.Context(), b.ID, "second note", "agent", nil)
		require.NoError(t, err)
		_, err = r.db.Exec(t.Context(), `UPDATE memory_episodes SET content = (SELECT content FROM memory_episodes WHERE bundle_id = $1::uuid AND id <> $2) WHERE id = $2`, b.ID, second)
		require.NoError(t, err)
		require.NoError(t, r.QueryLog(t.Context(), "", "memory_search", "second query", "", "fts", 0, 0, nil))
		_, err = r.db.Exec(t.Context(), `UPDATE memory_query_log SET query = (SELECT query FROM memory_query_log WHERE mode = 'fts') WHERE mode = 'vector'`)
		require.NoError(t, err)
		counts, err := r.CheckContent(t.Context())
		require.NoError(t, err)
		assert.Equal(t, ContentCounts{Sealed: 12}, counts, "one more episode and one more query")
	})
}

// sealedColumn reads one sealed text column, to move it elsewhere in a test.
func sealedColumn(t *testing.T, r *Repo, query string, id int64) string {
	t.Helper()
	var s string
	require.NoError(t, r.db.QueryRow(t.Context(), query, id).Scan(&s))
	require.True(t, hasPrefix(s), "the column holds a sealed value")
	return s
}

// A row half-rewritten with another key — an interrupted rotation — fails on
// the column that does not open, whichever it is: every content column of
// every table goes through the same open.
func TestReadPathsRefuseAColumnSealedWithAnotherKey(t *testing.T) {
	ctx := t.Context()
	r := testRepo(t)
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r.SetBox(box)
	b := seedEveryTable(t, r)
	c, err := r.GetConcept(ctx, b.ID, "a")
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)

	sealedBy := func(aad string) string {
		s, err := other.Seal("sealed by another key", aad)
		require.NoError(t, err)
		return s
	}
	row := conceptAAD(b.ID, "a")
	concept := func(column string) func(string) {
		return func(v string) {
			_, err := r.db.Exec(ctx, `UPDATE memory_concepts SET `+pgx.Identifier{column}.Sanitize()+` = $2 WHERE id = $1`, c.ID, v)
			require.NoError(t, err)
		}
	}
	readConcept := func() error { _, err := r.GetConcept(ctx, b.ID, "a"); return err }
	columns := []struct {
		name string
		aad  string
		set  func(value string)
		read func() error
	}{
		{"concept description", row + "description", concept("description"), readConcept},
		{"concept body", row + "body", concept("body"), readConcept},
		{"concept content", row + "content", concept("content"), func() error {
			_, err := r.ListConceptContents(ctx, b.ID)
			return err
		}},
		{"chunk heading", chunkAAD(c.ID, 0) + "heading", func(v string) {
			_, err := r.db.Exec(ctx, `UPDATE memory_chunks SET heading = $2 WHERE concept_id = $1 AND ord = 0`, c.ID, v)
			require.NoError(t, err)
		}, func() error { _, err := r.ListPendingChunks(ctx, 10, "m"); return err }},
	}
	for _, col := range columns {
		t.Run(col.name, func(t *testing.T) {
			col.set(sealedBy(col.aad))
			err := col.read()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "sealed with key "+other.KeyID())
		})
	}
	// The jsonb column holds a JSON string of a value sealed by the other key.
	lit, err := other.SealJSON([]byte(`{"type":"Playbook"}`), row+"frontmatter")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_concepts SET frontmatter = $2::jsonb WHERE id = $1`, c.ID, lit)
	require.NoError(t, err)
	_, err = r.GetConcept(ctx, b.ID, "a")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sealed with key "+other.KeyID())

	// The startup check sees it too.
	_, err = r.CheckContent(ctx)
	require.Error(t, err)
}
