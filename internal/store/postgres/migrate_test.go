package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
)

// A base's rows — in every table that holds them, with the ids and the numbers they had — are carried into another
// database as they stood, and nothing of another base's goes with them. The home is only read: its transaction is
// rolled back at the end and it still holds every row.
func TestCopyBaseCarriesEveryRowAsItStood(t *testing.T) {
	s, db, dsn := openedURL(t)
	ctx := t.Context()
	pg := emptyWithExtensions(t)
	templateAtHead(t, pg, home(pg))
	const name = "b_copybase"
	require.NoError(t, s.CreateDatabase(ctx, name, store.TemplateDatabase))
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
	})
	ddb, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	other, err := New(ctx, ddb)
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })

	// Two bases in the home: the first moves, with a task's note, a link, a near edge and a read; the second stays.
	for _, q := range []string{
		`INSERT INTO bundles (id, slug, data, created_at, updated_at) VALUES ('b1', 'one', '{}'::jsonb, now(), now())`,
		`INSERT INTO bundles (id, slug, data, created_at, updated_at) VALUES ('b2', 'two', '{}'::jsonb, now(), now())`,
		`INSERT INTO concepts (id, bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
			OVERRIDING SYSTEM VALUE VALUES
			(7, 'b1', 'x', 'one/x', 'Concept', 'stable', 3, 'h', '{}'::jsonb, now(), now()),
			(8, 'b1', 'y', 'one/y', 'Concept', 'stable', 1, 'h', '{}'::jsonb, now(), now()),
			(9, 'b2', 'z', 'two/z', 'Concept', 'stable', 1, 'h', '{}'::jsonb, now(), now())`,
		`INSERT INTO chunks (concept_id, ord, text, embedding, embedding_model, pending, data)
			VALUES (7, 0, 'words of a chunk', '[1,2,3]', 'fake', false, '{}'::jsonb)`,
		`INSERT INTO versions (concept_id, version, actor, imported, data, created_at)
			VALUES (7, 3, 'cli:test', false, '{}'::jsonb, now()), (8, 1, 'cli:test', false, '{}'::jsonb, now())`,
		`INSERT INTO tags (id, name) OVERRIDING SYSTEM VALUE VALUES (11, 't'), (12, 'u')`,
		`INSERT INTO concept_tags (concept_id, tag_id, position) VALUES (7, 11, 0), (9, 12, 0)`,
		`INSERT INTO links (src_id, kind, dst_id) VALUES (7, 'link', 8)`,
		`INSERT INTO near_edges (src_id, dst_id, score, embedding_model) VALUES (7, 8, 0.5, 'fake')`,
		`INSERT INTO task_notes (id, concept_id, at, data) OVERRIDING SYSTEM VALUE VALUES (21, 7, now(), '{}'::jsonb)`,
		`INSERT INTO concept_reads (concept_id, shown_vector) VALUES (7, 5)`,
		`INSERT INTO concept_reads_weekly (concept_id, week, opened) VALUES (7, '2026-12-07', 2)`,
		`INSERT INTO blobs (bundle_id, sha256, size, media_type, content) VALUES ('b1', repeat('a', 64), 5, 'text/plain', '\x0102030405'::bytea)`,
		`INSERT INTO review_marks (bundle_id, path, note_version, mark, sources, marked_by, marked_at)
		VALUES ('b1', 'x', 3, 'confirmed', '[{"path":"y","version":1}]'::jsonb, 'admin:ada', now())`,
		`INSERT INTO connections (id, bundle_id, provider, title, root, mime_types, max_mb, cursor, next_pass_at, state, created_at, updated_at)
			VALUES (31, 'b1', 'gdrive', 'Papers', 'folder-1', '{application/pdf}', 20, 'page-3', now(), 'active', now(), now()),
			(32, 'b2', 'gdrive', 'Other', 'folder-2', '{}', 5, '', now(), 'active', now(), now())`,
		`INSERT INTO connection_secrets (connection_id, secret) VALUES (31, '{"refresh_token":"fixture-one"}'::jsonb), (32, '{"refresh_token":"fixture-two"}'::jsonb)`,
		`INSERT INTO assets (id, concept_id, connection_id, external_id, kind, name, path, media_type, size, state, created_at, updated_at)
			VALUES (41, 7, 31, 'ext-1', 'connection', 'one', 'folder-1/one', 'application/pdf', 12, 'pending', now(), now()),
			(42, 9, 32, 'ext-9', 'connection', 'nine', 'folder-2/nine', 'application/pdf', 9, 'pending', now(), now())`,
		`INSERT INTO acronyms (bundle_id, acronym, long_form, from_path) VALUES ('b1', 'mcp', 'Model Context Protocol', 'x')`,
		`INSERT INTO audit_log (seq, action, bundle_id, path, data)
			VALUES (900, 'concept.put', 'b1', 'one/x', '{}'::jsonb), (901, 'concept.put', 'b2', 'two/z', '{}'::jsonb)`,
	} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err)
	}

	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }() // the copy only reads the home
	dconn, err := ddb.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = dconn.Close() }()
	dtx, err := dconn.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = dtx.Rollback() }() // a failed copy ends the test here, and never hangs on the connection
	got, err := copyBase(ctx, conn, tx, "b1", dconn)
	require.NoError(t, err)
	require.NoError(t, setBaseSequences(ctx, dtx))
	require.NoError(t, dtx.Commit())

	before, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	after, err := baseRowCounts(ctx, ddb, "b1")
	require.NoError(t, err)
	assert.Len(t, before, len(baseTables), "every table that holds a base's rows is counted")
	assert.Equal(t, map[string]int64{"bundles": 1, "concepts": 2, "chunks": 1, "versions": 2, "tags": 1, "concept_tags": 1,
		"links": 1, "near_edges": 1, "task_notes": 1, "concept_reads": 1, "concept_reads_weekly": 1, "blobs": 1, "review_marks": 1,
		"connections": 1, "connection_secrets": 1, "assets": 1, "acronyms": 1, "audit_log": 1}, before)
	assert.Equal(t, before, got, "the copy answers what it wrote")
	assert.Equal(t, before, after, "the other database holds what the home holds")

	var (
		id, note, tag, seq int64
		embedding          string
	)
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT id FROM concepts WHERE key = 'one/x'`).Scan(&id))
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT id FROM task_notes`).Scan(&note))
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT id FROM tags`).Scan(&tag))
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT seq FROM audit_log`).Scan(&seq))
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT embedding::text FROM chunks`).Scan(&embedding))
	assert.EqualValues(t, 7, id, "a concept keeps its id")
	assert.EqualValues(t, 21, note, "a note keeps its id")
	assert.EqualValues(t, 11, tag, "a tag keeps its id")
	assert.EqualValues(t, 900, seq, "an audit row keeps its number")
	assert.Equal(t, "[1,2,3]", embedding, "a vector is carried as it was")
	var content []byte
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT content FROM blobs`).Scan(&content))
	assert.Equal(t, []byte{1, 2, 3, 4, 5}, content, "a blob is carried as it was written")
	var secret string
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT secret::text FROM connection_secrets`).Scan(&secret))
	assert.JSONEq(t, `{"refresh_token":"fixture-one"}`, secret, "the connection's secret is carried as it was stored")
	var external string
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT a.external_id FROM assets a JOIN concepts c ON c.id = a.concept_id
		JOIN connections k ON k.id = a.connection_id WHERE c.key = 'one/x' AND k.title = 'Papers'`).Scan(&external))
	assert.Equal(t, "ext-1", external, "the asset stands under its concept and its connection, both moved")

	// The other base's rows are not there, and the home still holds them all.
	there := map[string]int64{"concepts": 2, "tags": 1, "audit_log": 1, "connections": 1, "connection_secrets": 1, "assets": 1}
	still := map[string]int64{"concepts": 3, "tags": 2, "audit_log": 2, "connections": 2, "connection_secrets": 2, "assets": 2}
	for table := range there {
		var n int64
		require.NoError(t, ddb.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n))
		assert.Equal(t, there[table], n, table+" in the other database")
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n))
		assert.Equal(t, still[table], n, table+" in the home")
	}

	// The sequences stand one past the greatest id moved: the next row of each takes a number no moved row has.
	var next int64
	require.NoError(t, ddb.QueryRowContext(ctx, `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		VALUES ('b1', 'n', 'one/n', 'Concept', 'stable', 1, 'h', '{}'::jsonb, now(), now()) RETURNING id`).Scan(&next))
	assert.EqualValues(t, 9, next, "a concept")
	require.NoError(t, ddb.QueryRowContext(ctx, `INSERT INTO tags (name) VALUES ('v') RETURNING id`).Scan(&next))
	assert.EqualValues(t, 12, next, "a tag")
	require.NoError(t, ddb.QueryRowContext(ctx, `INSERT INTO task_notes (concept_id, at, data) VALUES (7, now(), '{}'::jsonb) RETURNING id`).Scan(&next))
	assert.EqualValues(t, 22, next, "a note")
	// A serial stands as an identity does: the connections' and the assets' ids are made the way before identities.
	require.NoError(t, ddb.QueryRowContext(ctx, `INSERT INTO connections (bundle_id, provider, title, root, mime_types, max_mb, next_pass_at, state, created_at, updated_at)
		VALUES ('b1', 'gdrive', 'Later', 'folder-3', '{}', 5, now(), 'active', now(), now()) RETURNING id`).Scan(&next))
	assert.EqualValues(t, 32, next, "a connection")
	require.NoError(t, ddb.QueryRowContext(ctx, `INSERT INTO assets (concept_id, external_id, kind, name, path, media_type, size, state, created_at, updated_at)
		VALUES (8, 'ext-7', 'upload', 'seven', 'seven', 'text/plain', 1, 'pending', now(), now()) RETURNING id`).Scan(&next))
	assert.EqualValues(t, 42, next, "an asset")
}

// movedRow is a row of the audit log as both logs are compared: the number and what the row carries.
type movedRow struct {
	seq          int64
	at           bool
	bundle       sql.Null[string]
	action, path string
	changed      bool
	data         string
}

// auditRowsOf is the audit log's rows that name a bundle, and the rows of no base for "", oldest first.
func auditRowsOf(t *testing.T, q querier, bundleID string) []movedRow {
	t.Helper()
	rows, err := q.QueryContext(context.Background(), `SELECT seq, at IS NOT NULL, action, bundle_id, path, changed, data::text
		FROM audit_log WHERE bundle_id IS NOT DISTINCT FROM NULLIF($1, '') ORDER BY seq`, bundleID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []movedRow
	for rows.Next() {
		var r movedRow
		require.NoError(t, rows.Scan(&r.seq, &r.at, &r.action, &r.bundle, &r.path, &r.changed, &r.data))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

// migrateFixture is a home with two bases and the template at the head: b1 — two concepts, a chunk, a link, an
// audit row 900 — and b2 — a concept and an audit row 901; 950, the row of no base, is the home's head. It answers
// the name b1 takes and an opener of a database of the same server as a store.
func migrateFixture(t *testing.T) (s *Store, db *sql.DB, dsn, name string, open store.OpenDatabase) {
	t.Helper()
	s, db, dsn = openedURL(t)
	ctx := t.Context()
	pg := emptyWithExtensions(t)
	templateAtHead(t, pg, home(pg))
	name = store.DatabaseName("b1", "one")
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
	})
	for _, q := range []string{
		`INSERT INTO bundles (id, slug, data, created_at, updated_at) VALUES ('b1', 'one', '{}'::jsonb, now(), now())`,
		`INSERT INTO bundles (id, slug, data, created_at, updated_at) VALUES ('b2', 'two', '{}'::jsonb, now(), now())`,
		`INSERT INTO concepts (id, bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		OVERRIDING SYSTEM VALUE VALUES
		(7, 'b1', 'x', 'one/x', 'Concept', 'stable', 3, 'h', '{}'::jsonb, now(), now()),
		(8, 'b1', 'y', 'one/y', 'Concept', 'stable', 1, 'h', '{}'::jsonb, now(), now()),
		(9, 'b2', 'z', 'two/z', 'Concept', 'stable', 1, 'h', '{}'::jsonb, now(), now())`,
		`INSERT INTO chunks (concept_id, ord, text, embedding, embedding_model, pending, data)
		VALUES (7, 0, 'words of a chunk', '[1,2,3]', 'fake', false, '{}'::jsonb)`,
		`INSERT INTO links (src_id, kind, dst_id) VALUES (7, 'link', 8)`,
		`INSERT INTO audit_log (seq, action, bundle_id, path, data)
		VALUES (900, 'concept.put', 'b1', 'one/x', '{}'::jsonb), (901, 'concept.put', 'b2', 'two/z', '{}'::jsonb),
		(950, 'bundle.create', NULL, 'two', '{}'::jsonb)`,
	} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	open = func(ctx context.Context, database string) (store.Store, error) {
		ddb, err := Open(mustInDatabase(t, dsn, database))
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = ddb.Close() })
		return New(ctx, ddb)
	}
	return s, db, dsn, name, open
}

// A base moves out of the home into a database of its own: its rows stand there with the ids and the numbers they
// had, the home forgets them and its registry names the database, the move's row stands in both logs under one
// number above the home's head, and the other base is not touched. A second move is refused and changes nothing.
func TestMigrateBaseMovesABaseIntoItsOwnDatabase(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	audit := store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"}
	before, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)

	moved, err := s.MigrateBase(ctx, b, dsn, open, audit)
	require.NoError(t, err)
	assert.Equal(t, &store.BaseMigration{Bundle: "one", Database: name, Rows: before, Head: 951}, moved)

	// The home: the registry names the database; of the base's rows stand its own — the registry's — and the move's.
	var named string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = 'b1'`).Scan(&named))
	assert.Equal(t, name, named)
	after, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	left := map[string]int64{}
	for k := range before {
		left[k] = 0
	}
	left["bundles"], left["audit_log"] = 1, 1
	assert.Equal(t, left, after, "the home keeps the registry's row and the move's row alone")
	other, err := baseRowCounts(ctx, db, "b2")
	require.NoError(t, err)
	assert.EqualValues(t, 1, other["concepts"], "the other base's concept stands")
	assert.EqualValues(t, 1, other["audit_log"], "the other base's audit row stands")

	// The base's database holds what the home held — the vector as it was — and the move's row, the one the home's took.
	ddb, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	there, err := baseRowCounts(ctx, ddb, "b1")
	require.NoError(t, err)
	withRow := maps.Clone(before)
	withRow["audit_log"]++
	assert.Equal(t, withRow, there)
	var embedding string
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT embedding::text FROM chunks`).Scan(&embedding))
	assert.Equal(t, "[1,2,3]", embedding)
	home_ := auditRowsOf(t, db, "b1")
	assert.Len(t, home_, 1, "the home keeps of the base's log the move's row alone")
	assert.Equal(t, home_, auditRowsOf(t, ddb, "b1")[1:], "the move's row is the same in both logs, under one number")
	assert.Equal(t, int64(951), home_[0].seq)
	assert.Equal(t, int64(951), home_[0].seq, "the move's row is the home's head, one past the row of no base")
	assert.Equal(t, []movedRow{{seq: 950, at: true, action: "bundle.create", path: "two", changed: true, data: "{}"}},
		auditRowsOf(t, db, ""), "the row of no base stays in the home")
	assert.Equal(t, movedRow{seq: 900, at: true, bundle: sql.Null[string]{V: "b1", Valid: true}, action: "concept.put", path: "one/x",
		changed: true, data: "{}"}, auditRowsOf(t, ddb, "b1")[0], "the base's own row keeps its number")

	// The move is a change of the feed: a cursor held before it — at the home's head — answers the move's row in the
	// home's feed and in the base's database's, at the number the home's row took, with no path; and in the base's
	// database a row written after the move stands above it, so the same cursor goes on from the move and never
	// answers what the base wrote before it.
	base, err := open(ctx, name)
	require.NoError(t, err)
	for _, st := range []store.Store{s, base} {
		page, head, err := st.Changes(ctx, 950, 10, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(951), head)
		if assert.Len(t, page, 1) {
			assert.Equal(t, store.Change{Cursor: 951, At: page[0].At, Kind: "bundle.migrate", Actor: "cli:migrate", Bundle: "one"}, page[0])
		}
	}
	page, _, err := base.Changes(ctx, 951, 10, nil)
	require.NoError(t, err)
	assert.Empty(t, page, "nothing of the base stands above the move yet")
	require.NoError(t, base.Audit(ctx, "", "cli:x", "concept.put", "b1", "one/y", json.RawMessage(`{}`)))
	page, head, err := base.Changes(ctx, 951, 10, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(952), head)
	if assert.Len(t, page, 1) {
		assert.Equal(t, int64(952), page[0].Cursor)
	}

	// A base that names a database is left: the second move is refused and the database stands.
	_, err = s.MigrateBase(ctx, b, dsn, open, audit)
	require.ErrorIs(t, err, store.ErrMoved)
	stands, err := s.HasDatabase(ctx, name)
	require.NoError(t, err)
	assert.True(t, stands)
}

// A move that fails after its database was made takes the database back and leaves the home as it was — on the mark
// of this attempt alone: a database whose mark was changed under the move is left, and the error says it stands. A
// database a move of this base made and did not end — a stray — is dropped before the move and the answer says so;
// the database the registry names carries the mark of the move that made it; one a base is registered in is never
// dropped.
// A base whose rows hold the home's head — an installation of one base, or the base written last — moves under one
// number still: the home writes its row before it forgets the old ones, so it takes the number the base's database
// wrote, and a cursor at the home's head before the move answers the row in both feeds.
func TestAMoveWhoseRowsHoldTheHomesHeadWritesOneNumberInBothLogs(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	for _, q := range []string{
		`DELETE FROM audit_log WHERE seq = 950`,
		`UPDATE audit_log SET seq = 902 WHERE seq = 900`,
	} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	audit := store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"}

	moved, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, open, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(903), moved.Head, "one past the base's greatest row, which is the home's head")

	ddb, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	there := auditRowsOf(t, ddb, "b1")
	require.Len(t, there, 2)
	assert.Equal(t, int64(902), there[0].seq, "the base's row keeps its number in its database")
	home_ := auditRowsOf(t, db, "b1")
	require.Len(t, home_, 1, "the home keeps of the base's log the move's row alone")
	assert.Equal(t, int64(903), home_[0].seq)
	assert.Equal(t, home_, there[1:], "the move's row is the same in both logs, under one number")

	base, err := open(ctx, name)
	require.NoError(t, err)
	for _, st := range []store.Store{s, base} {
		page, head, err := st.Changes(ctx, 902, 10, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(903), head)
		if assert.Len(t, page, 1) {
			assert.Equal(t, "bundle.migrate", page[0].Kind)
			assert.Equal(t, int64(903), page[0].Cursor)
		}
	}
}

// The case the head's leaves behind: the home holds row 8 of another base and row 10 of the moving one. The move
// reserves 11 and the base's database writes 11; the home writes its row at 11 as well — it is written before the
// old rows are forgotten, never one past what is left after — so a client polling the home after 10 answers the
// move, and the CLI's number is the feed's.
func TestAMoveWritesTheHomesRowAtTheNumberItReserved(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	for _, q := range []string{
		`DELETE FROM audit_log WHERE seq IN (900, 901, 950)`,
		`INSERT INTO audit_log (seq, action, bundle_id, path, data)
		VALUES (8, 'concept.put', 'b2', 'two/z', '{}'::jsonb), (10, 'concept.put', 'b1', 'one/x', '{}'::jsonb)`,
	} {
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err)
	}

	moved, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
	require.NoError(t, err)
	assert.Equal(t, int64(11), moved.Head, "one past the home's head, which is the moving base's row")

	ddb, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	there := auditRowsOf(t, ddb, "b1")
	require.Len(t, there, 2)
	assert.Equal(t, int64(10), there[0].seq, "the base's row keeps its number in its database")
	home_ := auditRowsOf(t, db, "b1")
	require.Len(t, home_, 1, "the home keeps of the base's log the move's row alone")
	assert.Equal(t, int64(11), home_[0].seq, "the home's row takes the number that was reserved, not one past the 8 that stayed")
	assert.Equal(t, home_, there[1:], "the move's row is the same in both logs, under one number")
	assert.Equal(t, []movedRow{{seq: 8, at: true, bundle: sql.Null[string]{V: "b2", Valid: true}, action: "concept.put", path: "two/z",
		changed: true, data: "{}"}}, auditRowsOf(t, db, "b2"), "the other base's row stands")

	// A poll after 10 answers the move in the home's feed and in the base's database's.
	base, err := open(ctx, name)
	require.NoError(t, err)
	for _, st := range []store.Store{s, base} {
		page, head, err := st.Changes(ctx, 10, 10, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(11), head)
		if assert.Len(t, page, 1) {
			assert.Equal(t, "bundle.migrate", page[0].Kind)
			assert.Equal(t, int64(11), page[0].Cursor)
		}
	}
}

func TestMigrateBaseTakesBackWhatItMade(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	audit := store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"}
	before, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)

	failing := func(context.Context, string) (store.Store, error) { return nil, errors.New("the opener refused") }
	_, err = s.MigrateBase(ctx, b, dsn, failing, audit)
	require.Error(t, err)
	stands, err := s.HasDatabase(ctx, name)
	require.NoError(t, err)
	assert.False(t, stands, "the database it made is taken back")
	after, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.Equal(t, before, after, "the home is as it was")

	after, err = baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.Equal(t, before, after, "the home is as it was")

	// A failure takes back only what this attempt made. The opener runs when the database is made and marked: it
	// changes the mark under the move — as another base's — and refuses. The database is not dropped, and the error
	// says it stands.
	tampered := func(ctx context.Context, database string) (store.Store, error) {
		require.NoError(t, markMove(ctx, db, database, "b2", "not-this-move"))
		return nil, errors.New("the opener refused")
	}
	_, err = s.MigrateBase(ctx, b, dsn, tampered, audit)
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrDatabaseTaken)
	assert.ErrorContains(t, err, name)
	stands, err = s.HasDatabase(ctx, name)
	require.NoError(t, err)
	assert.True(t, stands, "a database whose mark is not this move's is not dropped")

	// A stray database — made by a move of this base that did not end — is dropped first, and the answer says so.
	require.NoError(t, markMove(ctx, db, name, "b1", "earlier"))
	moved, err := s.MigrateBase(ctx, b, dsn, open, audit)
	require.NoError(t, err)
	assert.True(t, moved.Stray, "the stray database is dropped first and named")
	assert.Equal(t, before, moved.Rows)
	// The database the registry names carries the mark of the move that made it, and is never dropped: a base is
	// registered in it.
	made, attempt, _, _, err := moveOf(ctx, db, name)
	require.NoError(t, err)
	assert.Equal(t, "b1", made)
	assert.NotEmpty(t, attempt)
	dropped, err := s.dropUnregistered(ctx, name, "b1", "")
	require.NoError(t, err)
	assert.False(t, dropped, "a database a base is registered in is never dropped")
	stands, err = s.HasDatabase(ctx, name)
	require.NoError(t, err)
	assert.True(t, stands)
}

// A database of the name a base's move planned is dropped only on the proof that a move of this base made it: its
// comment carries the move's mark naming the base. One made by hand is refused by name — ErrDatabaseTaken — and
// stands with its rows, and the home is as it was; one a move of another base made is refused the same.
func TestADatabaseOfThePlannedNameIsDroppedOnlyWithTheMarkOfThisBase(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	audit := store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"}
	before, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)

	// A database of the planned name that no move made, with a table of its own.
	require.NoError(t, s.CreateDatabase(ctx, name, store.TemplateDatabase))
	own, err := sql.Open("pgx", mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	_, err = own.ExecContext(ctx, `CREATE TABLE kept (id integer PRIMARY KEY)`)
	require.NoError(t, err)
	_, err = own.ExecContext(ctx, `INSERT INTO kept VALUES (1)`)
	require.NoError(t, err)

	_, err = s.MigrateBase(ctx, b, dsn, open, audit)
	require.ErrorIs(t, err, store.ErrDatabaseTaken)
	assert.ErrorContains(t, err, name)
	var kept int
	require.NoError(t, own.QueryRowContext(ctx, `SELECT count(*) FROM kept`).Scan(&kept))
	assert.Equal(t, 1, kept, "the database stands with its rows")
	after, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.Equal(t, before, after, "the home is as it was")

	// One a move of another base made is refused the same, and is not dropped.
	require.NoError(t, markMove(ctx, db, name, "b2", "earlier"))
	_, err = s.MigrateBase(ctx, b, dsn, open, audit)
	require.ErrorIs(t, err, store.ErrDatabaseTaken)
	assert.ErrorContains(t, err, name)
	require.NoError(t, own.QueryRowContext(ctx, `SELECT count(*) FROM kept`).Scan(&kept))
	assert.Equal(t, 1, kept, "the other base's database stands with its rows")
	after, err = baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// waitForWaiters blocks until n sessions of this database each wait on a lock: the writes the test sent against a
// row it holds have every one reached that row — a single write and a list alike. It fails the test when they do
// not in time.
func waitForWaiters(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var waiting int
		err := db.QueryRowContext(t.Context(), `SELECT count(DISTINCT l.pid) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND a.datname = current_database()`).Scan(&waiting)
		require.NoError(t, err)
		if waiting >= n {
			return
		}
		require.True(t, time.Now().Before(deadline), "the sessions never waited on the row")
		time.Sleep(20 * time.Millisecond)
	}
}

// A write of a base's rows holds the registry's row while it runs: sent while a move holds that row — taken here by
// a transaction of the test's own — it waits, told by the server's locks and never by a sleep, and writes nothing
// meanwhile; and when the move has committed and the registry names a database, the write reads the row again and
// answers ErrMoved: nothing of it lands in the home. A write that comes after answers the same before anything is
// written, a single one and a list alike.
func TestAWriteThatWaitedForABaseMoveAnswersMoved(t *testing.T) {
	s, db, _, name, _ := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	fresh := &store.Concept{BundleID: "b1", Path: "new", Type: "Concept", Title: "new", Status: "stable", ContentHash: "new"}
	other := &store.Concept{BundleID: "b1", Path: "other", Type: "Concept", Title: "other", Status: "stable", ContentHash: "other"}

	// The move's first lock: the registry's row FOR UPDATE, left open as a move holds it while it copies.
	held, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	var named *string
	require.NoError(t, held.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = 'b1' FOR UPDATE`).Scan(&named))

	done := make(chan error, 2)
	go func() {
		_, err := s.UpsertConceptIn(ctx, fresh, b, "agent", store.WriteOptions{})
		done <- err
	}()
	go func() {
		_, _, err := s.UpsertConceptsIn(ctx, []store.ConceptWrite{{Concept: other, Options: store.WriteOptions{}}}, b, "agent")
		done <- err
	}()
	waitForWaiters(t, db, 2)
	var there int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM concepts WHERE bundle_id = 'b1' AND path IN ('new', 'other')`).Scan(&there))
	assert.Zero(t, there, "nothing is written while the writes wait")
	select {
	case err := <-done:
		t.Fatalf("a write ended while the row was held: %v", err)
	default:
	}
	// The move commits: the registry names the database, and the home forgot the base's rows.
	_, err = held.ExecContext(ctx, `UPDATE bundles SET database = $1 WHERE id = 'b1'`, name)
	require.NoError(t, err)
	require.NoError(t, held.Commit())
	for range 2 {
		require.ErrorIs(t, <-done, store.ErrMoved)
	}

	// A write that comes after the move answers the same before anything is read, and nothing lands in the home.
	_, err = s.UpsertConceptIn(ctx, fresh, b, "agent", store.WriteOptions{})
	assert.ErrorIs(t, err, store.ErrMoved)
	_, at, err := s.UpsertConceptsIn(ctx, []store.ConceptWrite{{Concept: other, Options: store.WriteOptions{}}}, b, "agent")
	assert.Equal(t, 0, at)
	assert.ErrorIs(t, err, store.ErrMoved)
	left, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.EqualValues(t, 2, left["concepts"], "the home holds the base's concepts as they stood")

	// A task's note is a write of the base's rows too: refused the same, before the lane is asked.
	_, _, _, err = s.AddTaskNote(ctx, 7, "tok", "a note", time.Minute, store.AuditRow{Actor: "agent", Action: "task.note"}, b, "x")
	assert.ErrorIs(t, err, store.ErrMoved)
	// A concept's pairs are too: the base's row is held before the concept's.
	_, err = s.PutAcronyms(ctx, "b1", "new", 1, []store.AcronymPair{{Acronym: "x1", LongForm: "a long form"}})
	assert.ErrorIs(t, err, store.ErrMoved)

	// A base whose row is gone is refused as unknown, before anything is written.
	_, err = s.UpsertConceptIn(ctx, fresh, &store.Bundle{ID: "nobody", Slug: "nobody", CreatedAt: time.Now()}, "agent", store.WriteOptions{})
	assert.ErrorIs(t, err, store.ErrNotFound)
}

// A checked write that chose the home before a move committed answers ErrMoved, never a conflict. The home forgot
// the base's rows, so nothing stands under the key, and the write asks for a version: read as a conflict it would
// fail the write, for the caller sends again an ErrMoved alone — and the destination holds that version. The
// registry's row is held before anything of the concept is read: a single write, a list and a draft alike answer
// ErrMoved. Before the fix they answered a version conflict.
func TestACheckedWriteThatChoseTheHomeBeforeAMoveAnswersMoved(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	_, err := s.MigrateBase(ctx, b, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
	require.NoError(t, err)
	changed := &store.Concept{BundleID: "b1", Path: "x", Type: "Concept", Title: "x", Status: "stable", ContentHash: "changed"}
	checked := store.WriteOptions{ExpectedVersion: 3}

	_, err = s.UpsertConceptIn(ctx, changed, b, "agent", checked)
	assert.ErrorIs(t, err, store.ErrMoved, "a single write")
	var conflict *store.VersionConflictError
	assert.False(t, errors.As(err, &conflict), "nothing under the key in the home is no conflict: the base moved")

	_, at, err := s.UpsertConceptsIn(ctx, []store.ConceptWrite{{Concept: changed, Options: checked}}, b, "agent")
	assert.Equal(t, 0, at)
	assert.ErrorIs(t, err, store.ErrMoved, "a list")

	// A draft whose base stood and moved since the caller read the registry answers the same.
	_, err = s.UpsertConceptIn(ctx, changed, &store.Bundle{Slug: "one"}, "agent", checked)
	assert.ErrorIs(t, err, store.ErrMoved, "a draft")

	var named *string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = 'b1'`).Scan(&named))
	require.NotNil(t, named)
	assert.Equal(t, name, *named)
	left, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.EqualValues(t, 0, left["concepts"], "nothing landed in the home")
}

// A write that began before a move holds its share of the registry's row: the move waits at the row and holds no
// table meanwhile — so the write ends and is not stood in a cycle — and the write's rows are in the copy, not lost
// between the read and the home's delete. The waiting is told by the server's locks, never by a sleep.
func TestAMoveWaitsForAWriteThatBeganBeforeItAndCarriesIt(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	audit := store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"}

	// A write in flight: the guard's share of the row and the concept it wrote, its transaction open.
	write, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = write.Rollback() })
	var named *string
	require.NoError(t, write.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = 'b1' FOR SHARE`).Scan(&named))
	_, err = write.ExecContext(ctx, `INSERT INTO concepts (id, bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		OVERRIDING SYSTEM VALUE VALUES (70, 'b1', 'early', 'one/early', 'Concept', 'stable', 1, 'e', '{}'::jsonb, now(), now())`)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, open, audit)
		done <- err
	}()
	waitForWaiters(t, db, 1)
	// The move waits at the registry's row, and nothing else is in its hands: no table is held under SHARE, which
	// the write's insert would wait for while the move waited for the write's share.
	var waiter int
	// A row's waiter holds the tuple's lock while it waits for the holder's transaction.
	require.NoError(t, db.QueryRowContext(ctx, `SELECT l.pid FROM pg_locks l
		WHERE l.locktype = 'tuple' AND l.relation = 'bundles'::regclass`).Scan(&waiter))
	var held int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks l JOIN unnest($1::text[]) n ON l.relation = to_regclass(n)
		WHERE l.pid = $2 AND l.locktype = 'relation'`, baseTableNames()[1:], waiter).Scan(&held))
	assert.Zero(t, held, "the move holds no table while it waits at the row")
	select {
	case err := <-done:
		t.Fatalf("the move ended while the write was open: %v", err)
	default:
	}
	require.NoError(t, write.Commit())
	require.NoError(t, <-done)

	// The write's concept stands in the base's database and in no other place.
	ddb, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	there, err := baseRowCounts(ctx, ddb, "b1")
	require.NoError(t, err)
	assert.EqualValues(t, 3, there["concepts"], "the two of the fixture and the one written in flight")
	var early int
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT count(*) FROM concepts WHERE key = 'one/early'`).Scan(&early))
	assert.Equal(t, 1, early)
	left, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.Zero(t, left["concepts"], "the home forgot the base's concepts, the written one with them")
}

// A count and a relink are writes of a base's rows and take the guard of one: sent while a move holds the registry's
// row — taken here by a transaction of the test's own — they wait, told by the server's locks and never by a sleep,
// and write nothing meanwhile; when the registry names a database they answer ErrMoved, and ones that come after
// answer the same before anything is read or written.
func TestACountAndARelinkThatWaitedForABaseMoveAnswerMoved(t *testing.T) {
	s, db, _, name, _ := migrateFixture(t)
	ctx := t.Context()
	held, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	var named *string
	require.NoError(t, held.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = 'b1' FOR UPDATE`).Scan(&named))

	delta := []store.ReadDelta{{ConceptID: 7, Opened: 1}}
	src := store.RelinkSource{Key: "one/x", Version: 3}
	done := make(chan error, 2)
	go func() { done <- s.GrowReads(ctx, delta, weekOfReads) }()
	go func() {
		_, _, err := s.RelinkTo(ctx, src, nil)
		done <- err
	}()
	waitForWaiters(t, db, 2)
	var counts, links int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM concept_reads), (SELECT count(*) FROM links)`).Scan(&counts, &links))
	assert.Zero(t, counts, "no count is written while it waits")
	assert.Equal(t, 1, links, "the links stand as they were")
	select {
	case err := <-done:
		t.Fatalf("one ended while the row was held: %v", err)
	default:
	}
	_, err = held.ExecContext(ctx, `UPDATE bundles SET database = $1 WHERE id = 'b1'`, name)
	require.NoError(t, err)
	require.NoError(t, held.Commit())
	for range 2 {
		require.ErrorIs(t, <-done, store.ErrMoved)
	}

	assert.ErrorIs(t, s.GrowReads(ctx, delta, weekOfReads), store.ErrMoved, "a count that comes after answers before anything is read")
	_, relinked, err := s.RelinkTo(ctx, src, nil)
	assert.ErrorIs(t, err, store.ErrMoved)
	assert.False(t, relinked)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM concept_reads), (SELECT count(*) FROM links)`).Scan(&counts, &links))
	assert.Zero(t, counts, "nothing of the base lands in the home")
	assert.Equal(t, 1, links)
}

// A count in flight holds its share of the registry's row — here one that wrote nothing yet, waiting for a table a
// transaction of the test's own holds — and the move waits at the row for that count alone; the count ends, and its
// row is in the copy. After the move the home grows no count of the base and relinks none of its sources.
//
// The count is in flight before the move is sent, told by the server's locks and never by a sleep. Sent together,
// the two would reach the row in whatever order a loaded machine gives them, and mirrored — the count waits at the
// row for the move while the move waits for the table, at its delete that cascades into the count's — they read
// alike to the waiting asked for below: the table would be let for a count that came after, which answers ErrMoved
// where the count that began before lands in the home.
func TestAMoveWaitsForACountThatBeganBeforeItAndCarriesIt(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	table, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = table.Rollback() })
	_, err = table.ExecContext(ctx, `LOCK TABLE concept_reads IN SHARE MODE`)
	require.NoError(t, err)

	counted := make(chan error, 1)
	go func() { counted <- s.GrowReads(ctx, []store.ReadDelta{{ConceptID: 7, Opened: 3}}, weekOfReads) }()
	// The count's share of the row stands and its insert waits for the table: the one session of the home that
	// waits on a lock is the count's, still before its insert.
	waitForWaiters(t, db, 1)
	done := make(chan error, 1)
	go func() {
		_, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
		done <- err
	}()
	// The move waits at the registry's row — it holds the tuple's lock while it waits — and the one it waits for is
	// the count: in its guard's share already and still before its insert.
	deadline := time.Now().Add(30 * time.Second)
	for {
		var moves int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity m
			WHERE m.datname = current_database()
				AND EXISTS (SELECT 1 FROM pg_locks l WHERE l.pid = m.pid AND l.locktype = 'tuple' AND l.relation = 'bundles'::regclass)
				AND EXISTS (SELECT 1 FROM unnest(pg_blocking_pids(m.pid)) bp(pid) JOIN pg_locks c ON c.pid = bp.pid
					WHERE NOT c.granted AND c.relation = 'concept_reads'::regclass)`).Scan(&moves))
		if moves == 1 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the move ended while the count was in flight: %v", err)
		default:
		}
		require.True(t, time.Now().Before(deadline), "the move never waited at the row for the count")
		time.Sleep(20 * time.Millisecond)
	}
	require.NoError(t, table.Rollback())
	require.NoError(t, <-counted, "the count landed in the home")
	require.NoError(t, <-done)

	ddb, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	var opened int
	require.NoError(t, ddb.QueryRowContext(ctx, `SELECT opened FROM concept_reads WHERE concept_id = 7`).Scan(&opened))
	assert.Equal(t, 3, opened, "the count is in the copy")

	// In the home the base's concepts are gone: a count of one grows nothing, a relink of one is stale.
	var left int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM concept_reads`).Scan(&left))
	assert.Zero(t, left)
	require.NoError(t, s.GrowReads(ctx, []store.ReadDelta{{ConceptID: 7, Opened: 1}}, weekOfReads))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM concept_reads`).Scan(&left))
	assert.Zero(t, left, "no count of the base lands in the home")
	_, relinked, err := s.RelinkTo(ctx, store.RelinkSource{Key: "one/x", Version: 3}, nil)
	assert.NoError(t, err)
	assert.False(t, relinked, "a source that stands in no base is stale, as one rewritten")
}

// In a base's own database the guard is the base's own row: a write there — held inside its guard by a transaction of
// the test's own, which has that row — holds no connection of the home's pool, measured by the pool while the write
// waits. A base that names a database is never moved again, so the row it holds is its own.
func TestAWriteInABasesOwnDatabaseHoldsNoConnectionOfTheHome(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	_, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
	require.NoError(t, err)
	dst, err := open(ctx, name)
	require.NoError(t, err)
	own, err := Open(mustInDatabase(t, dsn, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })

	held, err := own.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = held.Rollback() })
	var named *string
	require.NoError(t, held.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = 'b1' FOR UPDATE`).Scan(&named))
	fresh := &store.Concept{BundleID: "b1", Path: "new", Type: "Concept", Title: "new", Status: "stable", ContentHash: "new"}
	done := make(chan error, 1)
	go func() {
		_, err := dst.UpsertConceptIn(ctx, fresh, &store.Bundle{ID: "b1", Slug: "one"}, "agent", store.WriteOptions{})
		done <- err
	}()
	waitForWaiters(t, own, 1)
	assert.Zero(t, db.Stats().InUse, "the home's pool holds no connection for the write's guard")
	require.NoError(t, held.Rollback())
	require.NoError(t, <-done)
	there, err := baseRowCounts(ctx, own, "b1")
	require.NoError(t, err)
	assert.EqualValues(t, 3, there["concepts"], "the write landed in the base's database")
	left, err := baseRowCounts(ctx, db, "b1")
	require.NoError(t, err)
	assert.Zero(t, left["concepts"], "and not in the home")
}

// heldWrite is the home's end of a copy's pipe, held as a home is that stalls before its next bytes: the first bytes
// go as the copy wrote them, and then the end stands until the copy is let or its own context ends. A table's copy
// is written by one goroutine, so nothing guards its flag.
type heldWrite struct {
	pw    *io.PipeWriter
	let   <-chan struct{}
	ended <-chan struct{}
	cut   func() error
	held  chan<- struct{}
	wrote bool
}

// stand waits as a stalled home does: until the copy is let, or its context ends.
func (h *heldWrite) stand() error {
	select {
	case <-h.let:
		return nil
	case <-h.ended:
		return h.cut()
	}
}

func (h *heldWrite) Write(p []byte) (int, error) {
	if !h.wrote {
		h.wrote = true
		n, err := h.pw.Write(p)
		h.held <- struct{}{}
		return n, err
	}
	if err := h.stand(); err != nil {
		return 0, err
	}
	return h.pw.Write(p)
}

func (h *heldWrite) Close() error {
	_ = h.stand()
	return h.pw.Close()
}

func (h *heldWrite) CloseWithError(err error) error {
	_ = h.stand()
	return h.pw.CloseWithError(err)
}

// homeLocks is how many locks the sessions of this database hold on the tables that carry a base's rows and on the
// audit's number: what a move holds from its first statement to its end.
func homeLocks(t *testing.T, db *sql.DB) int {
	t.Helper()
	held, err := countHomeLocks(context.Background(), db)
	require.NoError(t, err)
	return held
}

// homeLocksGone waits for the home to hold no lock of a move. A session of a move that its client gave up — a copy
// cut, a cleanup whose bound ran out while its statement waited — lets its locks go on the server after the move
// answered. It is a poll, not a signal: the store answers nothing when such a session has ended, and the move's
// answer comes first. The bound is wide, whatever a slow machine makes of a session's end; the step is short.
func homeLocksGone(t *testing.T, db *sql.DB) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		held, err := countHomeLocks(context.Background(), db)
		assert.NoError(c, err)
		assert.Zero(c, held)
	}, 10*time.Second, 10*time.Millisecond, "the home holds no lock of the move")
}

// countHomeLocks is the read under homeLocks and homeLocksGone: a read that fails is answered, never asserted, so
// a wait over it reports the cause.
func countHomeLocks(ctx context.Context, db *sql.DB) (int, error) {
	var held int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks WHERE granted AND
		(relation IN (SELECT to_regclass(n) FROM unnest($1::text[]) n) OR
		 (locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())))`,
		baseTableNames()).Scan(&held)
	return held, err
}

// A failure of the destination's copy inside a table ends the home's copy: the base's database refuses the base's
// first row, and the home's side — which stands as a home that stalls before its next bytes does — is let go. The
// move answers the destination's error inside the context's bound, the home holds no lock of the move, the home is as
// it was and the database that was made is taken back. Before the fix the destination's copy waited for its reader
// for as long as the home stood: the move ended at the bound, with the context's error. The home's copy is cut with
// its client gone, so its session lets its locks go after the move answered: the count is waited for.
func TestAFailureOfTheDestinationsCopyEndsTheHomesCopyAndFreesTheHome(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	before, err := baseRowCounts(context.Background(), db, "b1")
	require.NoError(t, err)
	// The bound is the move's own and wide: the move ends one copy-look after the refusal, whatever a slow machine
	// makes of a second.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	plain := copyPipe
	t.Cleanup(func() { copyPipe = plain })
	let := make(chan struct{})
	defer close(let)
	held := make(chan struct{}, 1)
	copyPipe = func(src context.Context) (*io.PipeReader, copyWriter) {
		copyPipe = plain // the tables after the first are copied as they always are
		pr, pw := io.Pipe()
		return pr, &heldWrite{pw: pw, let: let, ended: src.Done(), cut: src.Err, held: held}
	}
	// The destination refuses the base's own row inside the copy: bundles is the first table a copy writes. The
	// refusal waits for a row of the test's own, so the home stands in its copy — with its locks — until they are
	// read: a refusal that lands at once lets the move cut the home one copy-look later, and a read that comes
	// after that second sees none.
	var letRefuse func() error
	refusing := func(ctx context.Context, database string) (store.Store, error) {
		ddb, err := Open(mustInDatabase(t, dsn, database))
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = ddb.Close() })
		_, err = ddb.ExecContext(ctx, `CREATE TABLE gate (id int PRIMARY KEY);
			INSERT INTO gate VALUES (1);
			CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				PERFORM id FROM gate FOR UPDATE;
				RAISE EXCEPTION 'the destination refuses the row' USING ERRCODE = 'check_violation';
			END $$;
			CREATE TRIGGER refuse BEFORE INSERT ON bundles FOR EACH ROW EXECUTE FUNCTION refuse()`)
		require.NoError(t, err)
		gate, err := ddb.BeginTx(ctx, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = gate.Rollback() })
		_, err = gate.ExecContext(ctx, `SELECT id FROM gate FOR UPDATE`)
		require.NoError(t, err)
		letRefuse = gate.Rollback
		return open(ctx, database)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, refusing, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
		ended <- err
	}()
	// The home is inside its copy, its first bytes taken by the destination: the move holds the home meanwhile.
	select {
	case <-held:
	case err := <-ended:
		t.Fatalf("the move ended before the home's side stood: %v", err)
	case <-ctx.Done():
		t.Fatal("the home's side never stood inside its copy")
	}
	assert.Positive(t, homeLocks(t, db), "the move holds the home while its copy stands")
	require.NoError(t, letRefuse())
	err = <-ended
	require.Error(t, err)
	require.NoError(t, ctx.Err(), "the move ended at the context's bound, not at the destination's failure")
	assert.ErrorContains(t, err, "copy bundles into the base's database: postgres: the server answered SQLSTATE 23514",
		"the error names the destination and its refusal")
	homeLocksGone(t, db)
	after, err := baseRowCounts(context.Background(), db, "b1")
	require.NoError(t, err)
	assert.Equal(t, before, after, "the home is as it was")
	stands, err := s.HasDatabase(context.Background(), name)
	require.NoError(t, err)
	assert.False(t, stands, "the database that was made is taken back")
}

// holdRegistry is another session of the home with the registry held alone — ACCESS EXCLUSIVE on the table of the
// bundles — until release runs or ctx ends. What reads the registry waits from then.
func holdRegistry(ctx context.Context, db *sql.DB) (release func(), err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = conn.ExecContext(ctx, `BEGIN`); err != nil {
		_ = conn.Close()
		return nil, err
	}
	release = func() {
		_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		_ = conn.Close()
	}
	if _, err = conn.ExecContext(ctx, `LOCK TABLE bundles IN ACCESS EXCLUSIVE MODE`); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// A move that fails after it made its database takes it back on a context of its own: the end of the move's context
// does not reach the cleanup — a live server completes it — and the cleanup is bounded. Another session holds the
// registry when the move's context ends, so the cleanup's first statement is not answered: the move answers its own
// error and the database that stands inside its bound, and the home is as it was. Before the fix the cleanup had no
// bound: the move stood for as long as the registry was held. The cleanup's session still waits at the registry
// when the move answered; it takes its lock when the registry is let go and drops it a moment later, so the count is
// waited for, never read at once.
func TestACleanupAfterTheMovesContextEndedIsBounded(t *testing.T) {
	s, db, dsn, name, open := migrateFixture(t)
	plain := unmakeBound
	unmakeBound = 300 * time.Millisecond
	t.Cleanup(func() { unmakeBound = plain })
	before, err := baseRowCounts(t.Context(), db, "b1")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	held := make(chan struct{}, 1)
	var release func()
	holding := func(ctx context.Context, database string) (store.Store, error) {
		// The database is made and marked. Another session of the home holds the registry alone — on a context the
		// move's end does not reach —, then the move's context ends: the cleanup's read of the registry waits from
		// here.
		var err error
		if release, err = holdRegistry(context.WithoutCancel(ctx), db); err != nil {
			return nil, err
		}
		t.Cleanup(release)
		held <- struct{}{}
		cancel()
		return open(ctx, database)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := s.MigrateBase(ctx, &store.Bundle{ID: "b1", Slug: "one"}, dsn, holding, store.AuditRow{Actor: "cli:migrate", Action: "bundle.migrate"})
		ended <- err
	}()
	<-held
	// The wait is wide: what stands after the opener is one refused statement and the cleanup's own short bound,
	// whatever a slow machine makes of them.
	select {
	case err := <-ended:
		release()
		require.Error(t, err)
		assert.ErrorContains(t, err, "the database "+name+" it made stands, registered for no base: the cleanup did not end in 300ms")
	case <-time.After(10 * time.Second):
		release()
		<-ended
		t.Fatal("the cleanup waited for the server: the move did not end inside its bound")
	}
	stands, err := s.HasDatabase(context.Background(), name)
	require.NoError(t, err)
	assert.True(t, stands, "the database stands: the cleanup could not reach the registry")
	homeLocksGone(t, db)
	after, err := baseRowCounts(context.Background(), db, "b1")
	require.NoError(t, err)
	assert.Equal(t, before, after, "the home is as it was")
}
