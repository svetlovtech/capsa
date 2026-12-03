package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sealAs010 seals in place, with box, every plaintext content value the
// database holds: what a database of capsa 0.1.0 looks like after its
// `capsa encrypt --yes`. It is the fixture of every test of the legacy read
// side and of `capsa decrypt`. The walk is 0.1.0's own, written out by hand
// — the columns DecryptAll walks the other way — and it returns how many
// values it sealed. TestDecryptForgetsNoColumn holds the two walks and the
// count to the columns that exist.
func sealAs010(ctx context.Context, t *testing.T, r *Repo, box *Box) int {
	t.Helper()
	seal := func(plain, aad string) (string, bool) {
		if strings.HasPrefix(plain, sealedPrefix) {
			return plain, false
		}
		s, err := box.Seal(plain, aad)
		require.NoError(t, err)
		return s, true
	}
	sealedJSON := func(raw string) bool {
		var inner string
		return json.Unmarshal([]byte(raw), &inner) == nil && strings.HasPrefix(inner, sealedPrefix)
	}
	n := 0
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		concepts, err := lockedRows[conceptRow](ctx, tx, "concepts", `SELECT id, bundle_id, path, title, description, frontmatter, body, content
			FROM memory_concepts ORDER BY id`)
		if err != nil {
			return err
		}
		for _, c := range concepts {
			row := conceptAAD(c.BundleID, c.Path)
			title, a := seal(c.Title, row+"title")
			desc, b := seal(c.Description, row+"description")
			fm, d := c.Frontmatter, false
			if !sealedJSON(c.Frontmatter) {
				fm, err = box.SealJSON([]byte(c.Frontmatter), row+"frontmatter")
				if err != nil {
					return err
				}
				d = true
			}
			body, e := seal(c.Body, row+"body")
			content, f := seal(c.Content, row+"content")
			changed := b2i(a) + b2i(b) + b2i(d) + b2i(e) + b2i(f)
			if changed == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_concepts SET title = $2, description = $3, frontmatter = $4::jsonb,
				body = $5, content = $6 WHERE id = $1`, c.ID, title, desc, fm, body, content); err != nil {
				return err
			}
			n += changed
		}

		versions, err := lockedRows[versionRow](ctx, tx, "versions", `SELECT concept_id, version, content FROM memory_concept_versions ORDER BY concept_id, version`)
		if err != nil {
			return err
		}
		for _, v := range versions {
			content, ch := seal(v.Content, versionAAD(v.ConceptID, v.Version)+"content")
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_concept_versions SET content = $3 WHERE concept_id = $1 AND version = $2`, v.ConceptID, v.Version, content); err != nil {
				return err
			}
			n++
		}

		// A sealed row has no full-text vector, and the record of a shape is
		// what the migrations leave it (fts_test.go): none.
		chunks, err := lockedRows[chunkRow](ctx, tx, "chunks", `SELECT concept_id, ord, heading, text FROM memory_chunks ORDER BY concept_id, ord`)
		if err != nil {
			return err
		}
		for _, k := range chunks {
			row := chunkAAD(k.ConceptID, k.Ord)
			heading, a := seal(k.Heading, row+"heading")
			text, b := seal(k.Text, row+"text")
			if !a && !b {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_chunks SET heading = $3, text = $4, tsv = NULL, tsv_version = 0, tsv_config = NULL
				WHERE concept_id = $1 AND ord = $2`, k.ConceptID, k.Ord, heading, text); err != nil {
				return err
			}
			n += b2i(a) + b2i(b)
		}

		episodes, err := lockedRows[episodeRow](ctx, tx, "episodes", `SELECT id, bundle_id, content FROM memory_episodes ORDER BY id`)
		if err != nil {
			return err
		}
		for _, e := range episodes {
			content, ch := seal(e.Content, episodeAAD(e.BundleID))
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_episodes SET content = $2 WHERE id = $1`, e.ID, content); err != nil {
				return err
			}
			n++
		}

		queries, err := lockedRows[queryRow](ctx, tx, "query log", `SELECT id, query FROM memory_query_log ORDER BY id`)
		if err != nil {
			return err
		}
		for _, q := range queries {
			query, ch := seal(q.Query, queryAAD())
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_query_log SET query = $2 WHERE id = $1`, q.ID, query); err != nil {
				return err
			}
			n++
		}

		files, err := lockedRows[skillFileRow](ctx, tx, "skill files", `SELECT id, concept_id, path, content FROM memory_skill_files ORDER BY id`)
		if err != nil {
			return err
		}
		for _, f := range files {
			content, ch := seal(f.Content, skillFileAAD(f.ConceptID, f.Path)+"content")
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_skill_files SET content = $2 WHERE id = $1`, f.ID, content); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	require.NoError(t, err)
	return n
}

// textColumns lists every text, varchar, jsonb and json column of the
// memory_* tables as "table.column" — read from the database's catalogue, so
// a test that uses it stands on no list of its own.
func textColumns(ctx context.Context, t *testing.T, r *Repo) []string {
	t.Helper()
	rows, err := r.db.Query(ctx, `SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name LIKE 'memory\_%'
		  AND data_type IN ('text', 'character varying', 'jsonb', 'json')
		ORDER BY 1, 2`)
	require.NoError(t, err)
	var cols []string
	for rows.Next() {
		var table, column string
		require.NoError(t, rows.Scan(&table, &column))
		cols = append(cols, table+"."+column)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, cols)
	return cols
}

// columnsHolding lists the columns of textColumns that hold a row matching
// the LIKE pattern somewhere.
func columnsHolding(ctx context.Context, t *testing.T, r *Repo, pattern string) []string {
	t.Helper()
	var found []string
	for _, col := range textColumns(ctx, t, r) {
		table, column, _ := strings.Cut(col, ".")
		var n int
		require.NoError(t, r.db.QueryRow(ctx,
			`SELECT count(*) FROM `+pgx.Identifier{table}.Sanitize()+` WHERE `+pgx.Identifier{column}.Sanitize()+`::text LIKE $1`, pattern).Scan(&n))
		if n > 0 {
			found = append(found, col)
		}
	}
	return found
}

// sealedColumns lists the columns of textColumns that hold a sealed value.
func sealedColumns(ctx context.Context, t *testing.T, r *Repo) []string {
	t.Helper()
	return columnsHolding(ctx, t, r, "%"+sealedPrefix+"%")
}

// A database of capsa 0.1.0 comes back whole. A marker is written through
// every content write path — plaintext, as every write stores since 0.2.0 —
// sealed into every column it landed in as 0.1.0 stored it, and brought back
// by DecryptAll. The columns are read from the database's catalogue, never
// from a list, so a content column that the count, the fixture or the
// rewrite forgets fails here by its name; and the marker is found in no
// column that is not a content column — not in the audit log, not in a path,
// a tag or a lease.
//
// Until 0.2.0 this was TestContentCoverageCanary and proved the opposite:
// that every write path sealed its content and that the marker was in no
// column in plaintext.
func TestDecryptForgetsNoColumn(t *testing.T) {
	const marker = "CANARY-9d17c4a5-legacy-content"
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t) // no key: every write below stores plaintext
	b := seedBundle(t, r, "canary")
	c := concept(b.ID, "ops/canary", marker)
	c.Title, c.Description = marker, marker
	c.Frontmatter = []byte(`{"type": "Playbook", "title": "` + marker + `"}`)
	sum := sha256.Sum256([]byte(c.Content)) // the real fingerprint, as the service computes it
	c.ContentHash = hex.EncodeToString(sum[:])
	res, err := r.UpsertConcept(ctx, c, "test")
	require.NoError(t, err)
	require.NoError(t, r.ReplaceChunks(ctx, res.ID, []ChunkInput{{Ord: 0, Heading: marker, Text: marker}}))
	episode, err := r.InsertEpisode(ctx, b.ID, marker, "agent", nil)
	require.NoError(t, err)
	require.NoError(t, r.QueryLog(ctx, "", "memory_search", marker, b.ID, "vector", 0, 0, nil))
	require.NoError(t, r.ReplaceSkillFiles(ctx, res.ID, []SkillFileInput{{Path: "scripts/run.sh", MediaType: "text/x-sh", Content: marker}}, nil))

	// Where the writes put the marker: the content columns, and no other.
	cols := columnsHolding(ctx, t, r, "%"+marker+"%")
	require.NotEmpty(t, cols)
	for _, col := range cols {
		assert.Contains(t, ContentColumns(), col, "a column that holds content is one the count knows")
	}
	for _, col := range ContentColumns() {
		assert.Contains(t, cols, col, "every content column got the marker through a write path")
	}
	assert.Empty(t, sealedColumns(ctx, t, r), "no write seals anything")

	// The queue and the mark are two more write paths, and they put the
	// marker nowhere new: the backlog vector is a function of the text and
	// the outcome is an enum word.
	queue, err := r.ListEpisodeQueue(ctx, b.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, queue, 1)
	assert.Equal(t, marker, queue[0].Content)
	require.NoError(t, r.SetEpisodeEmbeddings(ctx, []int64{episode}, "test-model", [][]float32{unit(0)}))
	marked, _, err := r.MarkEpisodesConsolidated(ctx, b.ID, []int64{episode}, "applied", &AuditRow{Actor: "agent", Action: "episode.consolidate"})
	require.NoError(t, err)
	assert.Equal(t, []int64{episode}, marked)
	assert.ElementsMatch(t, cols, columnsHolding(ctx, t, r, "%"+marker+"%"), "the queue and the mark changed nothing")

	// As 0.1.0 left it: sealed, in every content column, with the count
	// saying so.
	sealed := sealAs010(ctx, t, r, box)
	require.Positive(t, sealed)
	assert.Empty(t, columnsHolding(ctx, t, r, "%"+marker+"%"), "nothing of the marker is in plaintext anywhere")
	assert.ElementsMatch(t, cols, sealedColumns(ctx, t, r), "every column that held the marker holds it sealed")
	counts, err := r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Sealed: sealed}, counts, "the count counts every value the fixture sealed, and nothing else")

	// The startup check refuses it, with the way out — key or no key.
	_, err = r.CheckContent(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), SealedContentDetail(sealed))
	assert.Contains(t, err.Error(), SealedContentFix)
	r.SetBox(box)
	_, err = r.CheckContent(ctx)
	require.Error(t, err, "a key does not make a sealed database startable: only the decrypt does")
	r.SetBox(nil)

	// The legacy read side opens it all with the key, and refuses without.
	legacy := New(r.db)
	legacy.SetBox(box)
	got, err := legacy.GetConcept(ctx, b.ID, "ops/canary")
	require.NoError(t, err)
	assert.Equal(t, marker, got.Title)
	assert.Equal(t, c.Content, got.Content)
	assert.JSONEq(t, string(c.Frontmatter), string(got.Frontmatter))
	versions, err := legacy.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	assert.Equal(t, c.Content, versions[0].Content)
	pending, err := legacy.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, marker, pending[0].Heading)
	assert.Equal(t, marker, pending[0].Text)
	file, err := legacy.GetSkillFile(ctx, res.ID, "scripts/run.sh")
	require.NoError(t, err)
	assert.Equal(t, marker, file.Content)
	states, err := legacy.ListEpisodeStates(ctx, b.ID, 10)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, marker, states[0].Content)
	queries, err := legacy.RecentQueries(ctx, 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.Equal(t, marker, queries[0].Query)
	_, err = r.GetConcept(ctx, b.ID, "ops/canary")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no content key is configured")

	// The decrypt brings it all back.
	n, err := legacy.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, sealed, n, "one change per sealed value")
	assert.ElementsMatch(t, cols, columnsHolding(ctx, t, r, "%"+marker+"%"), "the marker is back exactly where the writes put it")
	assert.Empty(t, sealedColumns(ctx, t, r), "no text or jsonb column of memory_* holds a sealed value: the rewrite forgot none")
	counts, err = r.CountContent(ctx)
	require.NoError(t, err)
	assert.Equal(t, ContentCounts{Plain: sealed}, counts)
	_, err = r.CheckContent(ctx)
	require.NoError(t, err, "the database starts again")
	require.NoError(t, legacy.ProveContentKey(ctx), "nothing sealed proves nothing")

	// Every read works with no key at all, and the full-text vector is back:
	// 0.1.0 withheld it from a sealed row, and the decrypt rebuilds it whole.
	got, err = r.GetConcept(ctx, b.ID, "ops/canary")
	require.NoError(t, err)
	assert.Equal(t, marker, got.Title)
	file, err = r.GetSkillFile(ctx, res.ID, "scripts/run.sh")
	require.NoError(t, err)
	assert.Equal(t, marker, file.Content)
	fts, err := r.SearchFTS(ctx, []string{marker}, &Filter{BundleID: b.ID}, 10)
	require.NoError(t, err)
	require.Len(t, fts, 1)
	assert.Equal(t, marker, fts[0].Text)
	assertShape(t, r, res.ID, 1, "simple")

	// Again: nothing left to do.
	n, err = legacy.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// openLegacy is a no-op for a value already in plaintext, and opens one that
// is sealed for its row — and only for its row.
func TestOpenLegacy(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed := testRepo(t)
	sealed.SetBox(box)
	secret, err := box.Seal("secret", "aad")
	require.NoError(t, err)

	out, changed, err := sealed.openLegacy("x", "aad")
	require.NoError(t, err)
	assert.Equal(t, "x", out)
	assert.False(t, changed)

	out, changed, err = sealed.openLegacy(secret, "aad")
	require.NoError(t, err)
	assert.Equal(t, "secret", out)
	assert.True(t, changed)

	_, changed, err = sealed.openLegacy(secret, "another row")
	require.Error(t, err, "a value cannot be opened for another row")
	assert.True(t, changed)

	_, changed, err = testRepo(t).openLegacy(secret, "aad")
	require.Error(t, err, "opening a sealed value needs the key")
	assert.True(t, changed)
}

// The jsonb column: the sealed form is a JSON string holding a sealed value;
// any other document is left as it is.
func TestOpenLegacyJSON(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed := testRepo(t)
	sealed.SetBox(box)
	doc := `{"type":"Note"}`
	lit, err := box.SealJSON([]byte(doc), "aad")
	require.NoError(t, err)

	out, changed, err := sealed.openLegacyJSON(doc, "aad")
	require.NoError(t, err)
	assert.Equal(t, doc, out)
	assert.False(t, changed)

	out, changed, err = sealed.openLegacyJSON(lit, "aad")
	require.NoError(t, err)
	assert.JSONEq(t, doc, out)
	assert.True(t, changed)

	looked := `{"a":"enc1:12345678:x"}`
	out, changed, err = sealed.openLegacyJSON(looked, "aad")
	require.NoError(t, err)
	assert.Equal(t, looked, out, "a document whose string merely looks sealed is a document")
	assert.False(t, changed)

	_, changed, err = sealed.openLegacyJSON(lit, "another column")
	require.Error(t, err)
	assert.True(t, changed)
}

// DecryptAll needs the key that sealed the content. Without one it stops at
// the first sealed value, and the transaction takes back everything: the
// database is as it was.
func TestDecryptAllWithoutTheKeyChangesNothing(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "nokey")
	seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Text: "chunk"}})
	before := mustCount(ctx, t, r)
	// Eight, where the count saw six: the empty description and the empty
	// heading are values while sealed, and empty again once opened.
	sealed := sealAs010(ctx, t, r, box)
	require.Equal(t, before.Plain+2, sealed)
	assert.Equal(t, ContentCounts{Sealed: sealed}, mustCount(ctx, t, r))
	beforeSealed := sealedColumns(ctx, t, r)
	require.NotEmpty(t, beforeSealed)

	n, err := r.DecryptAll(ctx) // no box
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no content key is configured")
	assert.Zero(t, n, "the count of a failed run is zero, not what it had opened before it stopped")
	assert.Equal(t, beforeSealed, sealedColumns(ctx, t, r), "nothing was opened")
	assert.Equal(t, ContentCounts{Sealed: sealed}, mustCount(ctx, t, r))

	r.SetBox(box)
	n, err = r.DecryptAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, sealed, n)
	assert.Equal(t, before, mustCount(ctx, t, r))
	assert.Empty(t, sealedColumns(ctx, t, r))
}

// A database half-rewritten with another key — a value sealed by a key the
// process does not have, in a place the one-value-per-table proof does not
// reach — is refused whole: the walk opens every value or none, and the
// message names the key it met and the one it has.
func TestDecryptAllStopsAtAValueOfAnotherKey(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "mixed")
	seedConcept(t, r, b.ID, "a", "body", []ChunkInput{{Ord: 0, Text: "chunk"}})
	c := seedConcept(t, r, b.ID, "b", "other body", nil)
	sealed := sealAs010(ctx, t, r, box)
	require.Positive(t, sealed)
	// The second concept's description, as another key sealed it.
	var description string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT description FROM memory_concepts WHERE id = $1`, c.ID).Scan(&description))
	plain, err := box.Open(description, conceptAAD(b.ID, "b")+"description")
	require.NoError(t, err)
	foreign, err := other.Seal(plain, conceptAAD(b.ID, "b")+"description")
	require.NoError(t, err)
	_, err = r.db.Exec(ctx, `UPDATE memory_concepts SET description = $2 WHERE id = $1`, c.ID, foreign)
	require.NoError(t, err)

	r.SetBox(box)
	require.NoError(t, r.ProveContentKey(ctx), "the first sealed value of each table opens: the proof is one value per table, not every one")
	n, err := r.DecryptAll(ctx)
	require.Error(t, err)
	assert.Zero(t, n, "nothing was opened")
	assert.Contains(t, err.Error(), "sealed with key "+other.KeyID())
	assert.Contains(t, err.Error(), "configured key is "+box.KeyID())
	assert.Equal(t, ContentCounts{Sealed: sealed}, mustCount(ctx, t, r), "the walk went back whole")

	// The foreign value is where it was: the walk changed nothing.
	var still string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT description FROM memory_concepts WHERE id = $1`, c.ID).Scan(&still))
	assert.Equal(t, foreign, still)
}

// The rewrite waits for a row another connection holds only as long as it is
// told to, then fails with the message that names the cause — a run when
// agents are idle — and changes nothing. The wait is shortened for the test;
// the database's clock ends it, not the test's.
func TestRewriteGivesUpOnAHeldRow(t *testing.T) {
	ctx := t.Context()
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r := testRepo(t)
	b := seedBundle(t, r, "held")
	res, err := r.UpsertConcept(ctx, concept(b.ID, "ops/ssh", "текст"), "test")
	require.NoError(t, err)
	sealed := sealAs010(ctx, t, r, box)
	require.Positive(t, sealed)
	holder, err := r.db.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })
	var sealedContent string
	require.NoError(t, holder.QueryRow(ctx, `SELECT content FROM memory_concepts WHERE id = $1 FOR UPDATE`, res.ID).Scan(&sealedContent))
	r.SetBox(box)
	r.rewriteWait = 20 * time.Millisecond

	n, err := r.DecryptAll(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a connection holds content rows", err)
	assert.Zero(t, n, "nothing was rewritten")
	var stored string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_concepts WHERE id = $1`, res.ID).Scan(&stored))
	assert.Equal(t, sealedContent, stored, "the row is as the holder left it")

	require.NoError(t, holder.Rollback(ctx))
	n, err = r.DecryptAll(ctx)
	require.NoError(t, err, "with the lock gone the rewrite goes through")
	assert.Equal(t, sealed, n)
}

// mustCount is CountContent that must not fail.
func mustCount(ctx context.Context, t *testing.T, r *Repo) ContentCounts {
	t.Helper()
	c, err := r.CountContent(ctx)
	require.NoError(t, err)
	return c
}
