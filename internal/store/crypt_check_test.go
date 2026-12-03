package store

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedEveryTable writes content of every kind through the repository — in
// plaintext, as every write does — and returns the bundle. Ten values: five
// concept columns, a version, two chunk columns, an episode and a query.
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

// legacyRepo is a repository over a database 0.1.0 left — every table seeded,
// then sealed (sealAs010) — holding the key that sealed it: what `capsa
// decrypt` works with. The returned bundle is seedEveryTable's.
func legacyRepo(t *testing.T) (*Repo, *Box, *Bundle) {
	t.Helper()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedEveryTable(t, r)
	require.Equal(t, 10, sealAs010(t.Context(), t, r, box))
	r.SetBox(box)
	return r, box, b
}

// CountContent counts every content column — over the repository and over a
// bare connection, which is how `capsa doctor` counts — and the decrypt
// moves the whole count from the sealed side to the plaintext one.
func TestCountContentCountsEveryColumn(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	counts, err := r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{}, counts)

	seedEveryTable(t, r)
	counts, err = r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: 10}, counts)

	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	n := sealAs010(ctx, t, r, box)
	assert.Equal(t, 10, n, "one change per value")
	counts, err = r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Sealed: 10}, counts)

	// The doctor's connection, with no repository around it.
	conn, err := r.db.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	onConn, err := CountContentOn(ctx, conn)
	require.NoError(t, err)
	assert.Equal(t, counts, onConn, "the count is the database's, not the repository's")

	r.SetBox(box)
	n, err = r.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 10, n)
	counts, err = r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: 10}, counts)
}

// The list the count is built from is the list of content columns, and it
// names the tables of the schema: a column added to the schema and to no
// list is caught by TestDecryptForgetsNoColumn, not here.
func TestContentColumns(t *testing.T) {
	assert.Equal(t, []string{
		"memory_concepts.title", "memory_concepts.description", "memory_concepts.frontmatter", "memory_concepts.body", "memory_concepts.content",
		"memory_concept_versions.content",
		"memory_chunks.heading", "memory_chunks.text",
		"memory_episodes.content",
		"memory_query_log.query",
		"memory_skill_files.content",
	}, ContentColumns())
}

// CheckContent is the startup check: plaintext starts, and one sealed value
// does not — whatever key the repository holds, since a key may open a
// legacy value but the server never has one. The error carries the count and
// the way out, and no content.
func TestCheckContent(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	seedEveryTable(t, r)
	c, err := r.CheckContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: 10}, c)

	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed := sealAs010(ctx, t, r, box)
	c, err = r.CheckContent(ctx)
	require.Error(t, err)
	assert.Equal(t, ContentCounts{Sealed: sealed}, c, "the counts come back with the error")
	assert.Contains(t, err.Error(), SealedContentDetail(sealed))
	assert.Contains(t, err.Error(), SealedContentFix)
	assert.Contains(t, err.Error(), "`capsa decrypt --yes`", "the way out is named")
	assert.Contains(t, err.Error(), "CAPSA_CONTENT_KEY", "and the key it takes")
	assert.Equal(t, 1, countSealed(t, err.Error()), "the count is said once")
	for _, word := range []string{"A title", "A description", "chunk", "note"} {
		assert.NotContains(t, err.Error(), word, "no content in the message")
	}

	// A key opens the values; it does not make them startable.
	r.SetBox(box)
	_, err = r.CheckContent(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), SealedContentFix)

	_, err = r.DecryptAll(ctx)
	require.NoError(t, err)
	c, err = r.CheckContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: sealed}, c)
}

// countSealed is how many times a message says that values are sealed.
func countSealed(t *testing.T, msg string) int {
	t.Helper()
	return strings.Count(msg, "content values are sealed")
}

// ProveContentKey opens the first sealed value of every table through the
// same row helpers the read paths use. A value that does not open where it
// lies — sealed with another key, or moved to another row — stops the proof
// with the table named; and nothing sealed proves nothing.
func TestProveContentKeyNamesTheTableThatDoesNotOpen(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)

	t.Run("nothing sealed proves nothing", func(t *testing.T) {
		r := testRepo(t)
		r.SetBox(box)
		seedEveryTable(t, r) // plaintext
		require.NoError(t, r.ProveContentKey(t.Context()))
	})
	t.Run("every table opens", func(t *testing.T) {
		r, key, _ := legacyRepo(t)
		require.NoError(t, r.ProveContentKey(t.Context()))
		assert.Equal(t, key.KeyID(), r.KeyID())
	})
	t.Run("another key", func(t *testing.T) {
		r, key, _ := legacyRepo(t)
		r.SetBox(other)
		err := r.ProveContentKey(t.Context())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_concepts:", "the first table with sealed content is where it fails")
		assert.Contains(t, err.Error(), "sealed with key "+key.KeyID())
		assert.Contains(t, err.Error(), "configured key is "+other.KeyID())
	})
	t.Run("a concept moved to another path", func(t *testing.T) {
		r, _, b := legacyRepo(t)
		ctx := t.Context()
		c, err := r.GetConcept(ctx, b.ID, "a")
		require.NoError(t, err)
		moved := seedConcept(t, r, b.ID, "moved", "x", nil)
		_, err = r.db.Exec(ctx, `UPDATE memory_concepts SET content = $2 WHERE id = $1`, moved.ID, sealedColumn(t, r, `SELECT content FROM memory_concepts WHERE id = $1`, c.ID))
		require.NoError(t, err)
		_, err = r.db.Exec(ctx, `UPDATE memory_concepts SET content = '' WHERE id = $1`, c.ID)
		require.NoError(t, err)
		err = r.ProveContentKey(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_concepts:")
		assert.Contains(t, err.Error(), "does not open")
	})
	t.Run("a chunk moved to another chunk", func(t *testing.T) {
		r, _, b := legacyRepo(t)
		ctx := t.Context()
		c, err := r.GetConcept(ctx, b.ID, "a")
		require.NoError(t, err)
		other := seedConcept(t, r, b.ID, "moved", "x", []ChunkInput{{Ord: 0, Heading: "H", Text: "plain"}})
		sealed := sealedColumn(t, r, `SELECT text FROM memory_chunks WHERE concept_id = $1`, c.ID)
		_, err = r.db.Exec(ctx, `UPDATE memory_chunks SET text = $2 WHERE concept_id = $1`, other.ID, sealed)
		require.NoError(t, err)
		_, err = r.db.Exec(ctx, `UPDATE memory_chunks SET text = '' WHERE concept_id = $1`, c.ID)
		require.NoError(t, err)
		err = r.ProveContentKey(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_chunks:")
	})
	t.Run("a version moved to another concept", func(t *testing.T) {
		r, _, b := legacyRepo(t)
		ctx := t.Context()
		c, err := r.GetConcept(ctx, b.ID, "a")
		require.NoError(t, err)
		moved := seedConcept(t, r, b.ID, "moved", "x", nil)
		sealed := sealedColumn(t, r, `SELECT content FROM memory_concept_versions WHERE concept_id = $1`, c.ID)
		_, err = r.db.Exec(ctx, `UPDATE memory_concept_versions SET content = $2 WHERE concept_id = $1`, moved.ID, sealed)
		require.NoError(t, err)
		_, err = r.db.Exec(ctx, `UPDATE memory_concept_versions SET content = '' WHERE concept_id = $1`, c.ID)
		require.NoError(t, err)
		err = r.ProveContentKey(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_concept_versions:")
	})
	t.Run("an episode moved within its bundle, a query moved to another row", func(t *testing.T) {
		// The known limit: these two are bound to their bundle and table,
		// not to their row, so a move within them opens.
		r, key, b := legacyRepo(t)
		ctx := t.Context()
		second, err := r.InsertEpisode(ctx, b.ID, "second note", "agent", nil)
		require.NoError(t, err)
		require.NoError(t, r.QueryLog(ctx, "", "memory_search", "second query", "", "fts", 0, 0, nil))
		require.Equal(t, 2, sealAs010(ctx, t, r, key), "the two new rows, sealed like the rest")
		_, err = r.db.Exec(ctx, `UPDATE memory_episodes SET content = (SELECT content FROM memory_episodes WHERE bundle_id = $1::uuid AND id <> $2) WHERE id = $2`, b.ID, second)
		require.NoError(t, err)
		_, err = r.db.Exec(ctx, `UPDATE memory_query_log SET query = (SELECT query FROM memory_query_log WHERE mode = 'fts') WHERE mode = 'vector'`)
		require.NoError(t, err)
		require.NoError(t, r.ProveContentKey(ctx))
		counts, err := r.CountContent(ctx)
		require.NoError(t, err)
		assert.Equal(t, ContentCounts{Sealed: 12}, counts, "one more episode and one more query")
	})
	t.Run("no key at all", func(t *testing.T) {
		r, _, _ := legacyRepo(t)
		r.SetBox(nil)
		err := r.ProveContentKey(t.Context())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory_concepts:")
		assert.Contains(t, err.Error(), "no content key is configured")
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
	r, _, b := legacyRepo(t)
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

	// The proof sees it too — whichever sealed value it meets first.
	err = r.ProveContentKey(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sealed with key "+other.KeyID())
}
