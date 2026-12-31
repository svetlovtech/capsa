package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/svetlovtech/capsa/internal/store"
)

// The tables that hold a base's rows, their counts, and the copy of them from the home's open transaction into
// another database. The move itself — the database, the locks, the verification and the home's forgetting — is
// built over these.

// baseTable is a table that holds a base's rows: where a row of it is the base's, with $1 the base's id.
type baseTable struct {
	name  string
	where string
}

// ofConcept is the predicate of a table that hangs under a concept: the concept is the base's.
const ofConcept = `concept_id IN (SELECT id FROM concepts WHERE bundle_id = $1)`

// baseTables is every table of the schema that holds a base's rows, in the order a copy writes them: a parent before
// what hangs under it, as the foreign keys ask — an asset after the concepts and the connections it may name. Every
// other table is the installation's and stays in the home. No column is listed here: a copy reads a table's columns
// from the catalog, so a column a migration adds is moved with its table. The audit log is last: the move holds every
// other table of the list under one statement (heldTables) and the log apart, under the audit's lock.
var baseTables = []baseTable{
	{"bundles", `id = $1`},
	{"concepts", `bundle_id = $1`},
	{"chunks", ofConcept},
	{"versions", ofConcept},
	{"tags", `id IN (SELECT ct.tag_id FROM concept_tags ct JOIN concepts c ON c.id = ct.concept_id WHERE c.bundle_id = $1)`},
	{"concept_tags", ofConcept},
	{"links", `src_id IN (SELECT id FROM concepts WHERE bundle_id = $1)`},
	{"near_edges", `src_id IN (SELECT id FROM concepts WHERE bundle_id = $1)`},
	{"task_notes", ofConcept},
	{"concept_reads", ofConcept},
	{"concept_reads_weekly", ofConcept},
	{"blobs", `bundle_id = $1`},
	{"review_marks", `bundle_id = $1`},
	{"connections", `bundle_id = $1`},
	{"connection_secrets", `connection_id IN (SELECT id FROM connections WHERE bundle_id = $1)`},
	{"assets", ofConcept},
	{"acronyms", `bundle_id = $1`},
	{"audit_log", `bundle_id = $1`},
}

// baseRowCounts answers how many rows of a base stand in each table that holds a base's rows: one statement. The same
// predicates ask the home and the base's own database — there the rows are the base's alone.
func baseRowCounts(ctx context.Context, q querier, bundleID string) (map[string]int64, error) {
	var (
		b    strings.Builder
		args = make([]any, 1, 1+len(baseTables))
	)
	args[0] = bundleID
	for i, t := range baseTables {
		if i > 0 {
			b.WriteString(" UNION ALL ")
		}
		args = append(args, t.name)
		b.WriteString("SELECT $" + strconv.Itoa(i+2) + "::text, count(*) FROM " + t.name + " WHERE " + t.where)
	}
	rows, err := q.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("the counts of a base's rows: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]int64, len(baseTables))
	for rows.Next() {
		var (
			name string
			n    int64
		)
		if err := rows.Scan(&name, &n); err != nil {
			return nil, fmt.Errorf("the counts of a base's rows: %w", mapErr(err))
		}
		out[name] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the counts of a base's rows: %w", mapErr(err))
	}
	return out, nil
}

// CountBaseRows is what a dry run answers of a base before its move: the same counts a move reads inside its
// transaction, read here with no lock — a write in flight may change them before the move.
func (s *Store) CountBaseRows(ctx context.Context, bundleID string) (map[string]int64, error) {
	rows, err := baseRowCounts(ctx, s.db, bundleID)
	if err != nil {
		return nil, fmt.Errorf("the rows of the base: %w", err)
	}
	return rows, nil
}

// baseSetting is where the home's transaction names the base a copy reads: a COPY takes no parameter on its way out,
// and the id is never written into the statement's text. Local to the transaction, gone when it ends.
const baseSetting = "capsa.migrate_base"

// copyBase carries every row of a base from the home's open transaction into another database, a table at a time in
// baseTables' order, and answers how many rows each took. home is the connection the home's transaction is open on
// and tx that transaction; dst is a connection of the other database, in a transaction of its own that the caller
// commits or rolls back. Nothing is held whole: one pipe joins the statement that reads to the statement that writes.
// While it runs no other statement may use home or dst.
func copyBase(ctx context.Context, home *sql.Conn, tx *sql.Tx, bundleID string, dst *sql.Conn) (map[string]int64, error) {
	if _, err := tx.ExecContext(ctx, `SELECT set_config($1, $2, true)`, baseSetting, bundleID); err != nil {
		return nil, fmt.Errorf("name the base of the copy: %w", mapErr(err))
	}
	counts := make(map[string]int64, len(baseTables))
	for _, t := range baseTables {
		n, err := copyBaseTable(ctx, home, dst, t)
		if err != nil {
			return nil, err
		}
		counts[t.name] = n
	}
	return counts, nil
}

// copyWriter is the home's end of a copy's pipe.
type copyWriter interface {
	io.WriteCloser
	CloseWithError(error) error
}

// copyPipe makes the pipe that joins the two sides of a table's copy: the read end the destination reads and the
// write end the home writes, for the copy that runs under src. A test holds the write end inside a copy.
var copyPipe = func(context.Context) (*io.PipeReader, copyWriter) {
	pr, pw := io.Pipe()
	return pr, pw
}

// copyLook is how long the destination's side waits for the home's next bytes before it looks again whether its own
// copy has failed.
const copyLook = time.Second

// readChunk is what one read of a copy's pipe gave: the bytes, cut to what was read, and its error. The buffer is
// the read's own and goes with it.
type readChunk struct {
	buf []byte
	err error
}

// lookingReader is the read end of a copy's pipe as the destination reads it. A read that waits copyLook and is given
// nothing returns with nothing, and the destination's copy looks between two reads whether it has failed: a copy that
// failed waits for its reader to end, and the reader — given nothing while the home is stalled before its next
// bytes — would hold the home's transaction, and its locks, for as long as the home stalled. The pipe is read by a
// goroutine of its own, because a read of it cannot be left in time: the goroutine stands to the copy's end and goes
// then, the pipe being closed.
//
// A chunk is answered whole, whatever buffer asks for it: what does not fit stays with the reader (rest) for its
// next read, and the chunk's error comes after its last byte. The chunks are larger than what the destination asks
// for at a time — 65,536 against 65,531 — and bytes dropped there were a COPY stream corrupted in a move.
type lookingReader struct {
	got  chan readChunk
	over chan struct{}
	// rest is what of the last chunk did not fit, and err its error: answered once rest is.
	rest []byte
	err  error
}

func newLookingReader(pr *io.PipeReader) *lookingReader {
	l := &lookingReader{got: make(chan readChunk), over: make(chan struct{})}
	go func() {
		for {
			buf := make([]byte, 64<<10)
			n, err := pr.Read(buf)
			select {
			case l.got <- readChunk{buf: buf[:n], err: err}:
			case <-l.over:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return l
}

// Read answers what a read of the pipe gave, cut to what p takes: the rest of a chunk is answered by the next read,
// and the chunk's error only after its last byte. A read that waits copyLook and is given nothing returns with
// nothing — never while a chunk's rest stands, which is answered first.
func (l *lookingReader) Read(p []byte) (int, error) {
	if len(l.rest) > 0 {
		n := copy(p, l.rest)
		l.rest = l.rest[n:]
		if len(l.rest) > 0 {
			return n, nil
		}
		err := l.err
		l.err = nil
		return n, err
	}
	select {
	case c := <-l.got:
		n := copy(p, c.buf)
		if n < len(c.buf) {
			l.rest, l.err = c.buf[n:], c.err
			return n, nil
		}
		return n, c.err
	case <-time.After(copyLook):
		return 0, nil
	}
}

// copyBaseTable carries one table's rows of the base — in the driver's binary form, so no text, no vector and no
// number is decoded on the way — and answers how many were written. An error ends the copy on both sides: the pipe's
// end is closed to the side that follows, and the home's copy — the only one that holds the home's transaction — is
// cut. The error of the side that wrote is answered over the error of the side that only followed it to its end, and
// the home's side is waited for before either connection is let go.
func copyBaseTable(ctx context.Context, home, dst *sql.Conn, t baseTable) (int64, error) {
	columns, err := tableColumns(ctx, home, t.name)
	if err != nil {
		return 0, err
	}
	list := strings.Join(columns, ", ")
	base := `current_setting('` + baseSetting + `')`
	read := `COPY (SELECT ` + list + ` FROM ` + t.name + ` WHERE ` + strings.ReplaceAll(t.where, "$1", base) + `) TO STDOUT (FORMAT BINARY)`
	write := `COPY ` + t.name + ` (` + list + `) FROM STDIN (FORMAT BINARY)`

	src, cutSource := context.WithCancel(ctx)
	defer cutSource()
	pr, pw := copyPipe(src)
	reading := newLookingReader(pr)
	defer close(reading.over)
	readErr := make(chan error, 1)
	go func() {
		err := home.Raw(func(dc any) error {
			c, ok := dc.(*stdlib.Conn)
			if !ok {
				return errors.New("the driver's connection is not pgx's")
			}
			if _, err := c.Conn().PgConn().CopyTo(src, pw, read); err != nil {
				return mapErr(err)
			}
			return nil
		})
		// The pipe's end is closed with the read's error, so a writer that follows it knows why it ended.
		if err != nil {
			_ = pw.CloseWithError(err)
		} else {
			_ = pw.Close()
		}
		readErr <- err
	}()
	// The read end ends when the caller's context does, whatever the destination's copy does meanwhile: a write of
	// the home that waits for a reader returns then, and never at the destination's pleasure.
	over := make(chan struct{})
	defer close(over)
	go func() {
		select {
		case <-ctx.Done():
			_ = pr.CloseWithError(ctx.Err())
		case <-over:
		}
	}()
	var rows int64
	err = dst.Raw(func(dc any) error {
		c, ok := dc.(*stdlib.Conn)
		if !ok {
			return errors.New("the driver's connection is not pgx's")
		}
		tag, err := c.Conn().PgConn().CopyFrom(ctx, reading, write)
		if err != nil {
			return mapErr(err)
		}
		rows = tag.RowsAffected()
		return nil
	})
	failedInto := err != nil
	if err != nil {
		// The destination failed: the pipe is closed to the home and its copy is cut, so it ends now and not when
		// the home comes to its next bytes.
		_ = pr.CloseWithError(err)
		cutSource()
	}
	if readErr := <-readErr; readErr != nil && err == nil {
		err = readErr
	}
	if err != nil {
		if failedInto {
			return 0, fmt.Errorf("copy %s into the base's database: %w", t.name, err)
		}
		return 0, fmt.Errorf("copy %s: %w", t.name, err)
	}
	return rows, nil
}

// setBaseSequences puts every sequence of the tables a copy wrote one past the greatest id they hold in the
// database it runs in — a COPY takes an id as written and moves no sequence —, or back to its first number when the
// table is empty. The next row written there takes a number no moved row has.
func setBaseSequences(ctx context.Context, tx *sql.Tx) error {
	columns, err := sequencedColumns(ctx, tx)
	if err != nil {
		return err
	}
	for _, c := range columns {
		table, column := pgx.Identifier{c[0]}.Sanitize(), pgx.Identifier{c[1]}.Sanitize()
		// A sequence is named as text for pg_get_serial_sequence; the greatest id is read from the table by its name.
		greatest := `GREATEST((SELECT COALESCE(max(` + column + `), 0) FROM ` + table + `), 1), EXISTS (SELECT 1 FROM ` + table + `)`
		if _, err := tx.ExecContext(ctx, `SELECT setval(pg_get_serial_sequence($1, $2), `+greatest+`)`, c[0], c[1]); err != nil { //nolint:gosec // G202: the schema's own names, read from its catalog and quoted
			return fmt.Errorf("the sequence of %s: %w", c[0], mapErr(err))
		}
	}
	return nil
}

// sequencedColumns is every column of the tables that hold a base's rows whose number a sequence gives: the table and
// the column, in the order of the tables' names. An identity's is one, and so is a serial's — the way before
// identities, in which the assets' and the connections' ids are made; pg_get_serial_sequence names the sequence of
// either, and a serial left out would hand a moved row's number to the next row written in the base's database.
func sequencedColumns(ctx context.Context, q querier) ([][2]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT c.relname, a.attname FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE n.nspname = current_schema() AND c.relname = ANY($1::text[]) AND a.attnum > 0 AND NOT a.attisdropped
			AND (a.attidentity <> '' OR pg_get_expr(d.adbin, d.adrelid) LIKE 'nextval(%')
		ORDER BY c.relname`, baseTableNames())
	if err != nil {
		return nil, fmt.Errorf("the sequenced columns of a base's tables: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out [][2]string
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return nil, fmt.Errorf("the sequenced columns of a base's tables: %w", mapErr(err))
		}
		out = append(out, [2]string{table, column})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the sequenced columns of a base's tables: %w", mapErr(err))
	}
	return out, nil
}

// tableColumns is a table's columns in their order, as a copy names them on both sides: a column a migration added is
// among them, and a stored generated one — which takes no value — is not.
func tableColumns(ctx context.Context, q querier, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT a.attname FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relname = $1 AND a.attnum > 0 AND NOT a.attisdropped AND a.attgenerated = ''
		ORDER BY a.attnum`, table)
	if err != nil {
		return nil, fmt.Errorf("the columns of %s: %w", table, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("the columns of %s: %w", table, mapErr(err))
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the columns of %s: %w", table, mapErr(err))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the columns of %s: none", table)
	}
	return out, nil
}

// The move of one base out of the home — the database of this store — into a database of its own.

// heldTables is every table of baseTables but the audit log, in one statement: under SHARE no statement of another
// transaction writes them until the move's transaction ends. The audit log is apart: every write of the installation
// puts its row there, and a row's number is taken under the audit lock, which the move holds instead — from before
// its copy to its commit, so the base's rows the copy reads are every row the home will forget.
var heldTables = strings.Join(baseTableNames()[:len(baseTables)-1], ", ")

// MigrateBase moves the base b — in the home, the database of this store — into a database of its own, and answers
// what moved. The database is made from the template, stood first when it is missing and the role may; open opens
// it as the base's requests will (the configuration's OpenDatabase); homeURL is the home's connection string, read
// by the template's standing alone and never kept. The move is one request: the base's rows are read in the home's
// transaction while no write reaches them, written into the new database in one transaction of its own, and
// verified there — the counts by table, one concept read — before the home, in its transaction, forgets them, names
// the database in the registry and writes its audit row. The row is the audit's: action, actor and detail as the
// caller gave them, and it stands in BOTH logs under ONE number, the home's next — so the base's counter starts
// above the home's head at the move, and no number is used twice in either log.
//
// A failure before the home's commit leaves the home as it was, and the database that was made is dropped — unless
// it cannot be, which the error names. The cleanup is bounded (unmakeBound) and takes no end from the move's context:
// a live server completes it after the caller went away, and one that stopped answering ends the move's error with
// the database that stands. A database is dropped only on the proof that a move made it for THIS base: its
// comment carries the mark a move writes on the database it makes. A database that stands registered for no base and
// carries that mark naming the base — an earlier run that did not end — is dropped before the move: nothing was ever
// routed into it. One of the planned name that carries no mark, or another base's, is refused with ErrDatabaseTaken
// and never dropped. A base that already names a database is refused with ErrMoved and nothing of it is touched.
func (s *Store) MigrateBase(ctx context.Context, b *store.Bundle, homeURL string, open store.OpenDatabase, audit store.AuditRow) (*store.BaseMigration, error) {
	name := store.DatabaseName(b.ID, b.Slug)
	// The attempt tells this run's database from one an earlier run of the same base left.
	attempt := time.Now().UTC().Format(time.RFC3339Nano)
	role, may, err := createDatabaseRight(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("move the base %s: %w", b.Slug, err)
	}
	if !may {
		return nil, fmt.Errorf("move the base %s: %w: the role %s; an administrator runs ALTER ROLE %s CREATEDB", b.Slug, errNoCreatedB, role, role)
	}
	moved := &store.BaseMigration{Bundle: b.Slug, Database: name}
	// A base that names a database was moved: it is left, and nothing below runs.
	var has sql.Null[string]
	if err := s.db.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = $1`, b.ID).Scan(&has); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("move the base %s: %w", b.Slug, store.ErrNotFound)
		}
		return nil, fmt.Errorf("move the base %s: %w", b.Slug, mapErr(err))
	}
	if has.Valid {
		return nil, fmt.Errorf("move the base %s: %w: it names the database %s", b.Slug, store.ErrMoved, has.V)
	}
	stray, err := hasDatabase(ctx, s.db, name)
	if err != nil {
		return nil, fmt.Errorf("move the base %s: %w", b.Slug, err)
	}
	if stray {
		if moved.Stray, err = s.dropUnregistered(ctx, name, b.ID, ""); err != nil {
			return nil, fmt.Errorf("move the base %s: %w", b.Slug, err)
		}
	}
	stands, err := hasDatabase(ctx, s.db, store.TemplateDatabase)
	if err != nil {
		return nil, fmt.Errorf("move the base %s: %w", b.Slug, err)
	}
	if !stands {
		if err := standTemplate(ctx, Source{URL: homeURL}, s.db, uint(s.dim)); err != nil {
			return nil, fmt.Errorf("move the base %s: %w", b.Slug, err)
		}
	}
	if err := createDatabase(ctx, s.db, name, store.TemplateDatabase); err != nil {
		return nil, fmt.Errorf("move the base %s: %w", b.Slug, err)
	}
	// The database carries its mark before a row is written into it. A database cannot be made in a transaction, so
	// the two stand one statement apart: a run that ends between them leaves a database with no mark, which no move
	// drops — it is refused by name, and a person decides. The home's rows are whole then.
	if err := markMove(ctx, s.db, name, b.ID, attempt); err != nil {
		return nil, fmt.Errorf("move the base %s: the database %s was made and could not be marked; it stands, registered for no base, and no move drops it — %w", b.Slug, name, err)
	}
	// What was made is taken back when the move fails after it: a database registered for no base, on its mark. The
	// cleanup stands on a context of its own (unmakeBound): the move's end does not reach it, and it is bounded.
	unmake := func(what error) error {
		if err := unmakeMove(ctx, s, name, b.ID, attempt); err != nil {
			return errors.Join(what, err)
		}
		return what
	}
	own, err := open(ctx, name)
	if err != nil {
		return nil, unmake(fmt.Errorf("move the base %s: %w", b.Slug, err))
	}
	defer func() { _ = own.Close() }()
	dst, ok := own.(*Store)
	if !ok {
		return nil, unmake(fmt.Errorf("move the base %s: the database's store is not the store on PostgreSQL", b.Slug))
	}
	if err := s.moveBase(ctx, b, name, dst, audit, moved); err != nil {
		return nil, unmake(fmt.Errorf("move the base %s: %w", b.Slug, err))
	}
	s.wakeFeed()
	return moved, nil
}

// unmakeBound is how long the cleanup of a move takes at most. It runs on a context of its own: the end of the move's
// context does not reach it, so a live server completes it after the caller went away, and a server that stopped
// answering ends it — the move answers its own error with the database that stands.
var unmakeBound = 30 * time.Second

// unmakeMove is the cleanup of a move that failed after it made its database: the database is dropped as
// dropUnregistered drops one, on the mark of this attempt, and the error names it when it stands.
func unmakeMove(ctx context.Context, s *Store, name, bundleID, attempt string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), unmakeBound)
	defer cancel()
	if _, err := s.dropUnregistered(cleanup, name, bundleID, attempt); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("the database %s it made stands, registered for no base: the cleanup did not end in %s: %w", name, unmakeBound, err)
		}
		return fmt.Errorf("the database %s it made stands, registered for no base: %w", name, err)
	}
	return nil
}

// holdBase is the write's side of a base's move: the first statement of every transaction that writes a base's rows
// in the home. The registry's row is taken FOR SHARE and read, and the share stands to the transaction's end — a
// move takes the row FOR UPDATE first, so it waits for the write, and the write's rows are in its copy. A write that
// comes while a move holds the row waits here, and reads the row again under READ COMMITTED when the move has
// committed: it names a database then, and the write answers ErrMoved and nothing of it is written — the caller
// sends the write to the store the row names. A base whose row does not stand answers ErrNotFound.
func holdBase(ctx context.Context, tx *sql.Tx, id string) error {
	var named *string
	err := tx.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = $1 FOR SHARE`, id).Scan(&named)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return mapErr(err)
	}
	if named != nil {
		return fmt.Errorf("%w: it names the database %s", store.ErrMoved, *named)
	}
	return nil
}

// holdConceptBase is holdBase for a write that knows a concept and not its base: the registry's row of the base
// the concept stands in is found and taken FOR SHARE by one statement, and nothing of the concept is locked. A
// concept that stands in no base answers ErrNotFound — the write's own answer for one that is gone.
func holdConceptBase(ctx context.Context, tx *sql.Tx, conceptID int64) error {
	var named *string
	err := tx.QueryRowContext(ctx, `SELECT b.database FROM bundles b JOIN concepts c ON c.bundle_id = b.id
		WHERE c.id = $1 FOR SHARE OF b`, conceptID).Scan(&named)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return mapErr(err)
	}
	if named != nil {
		return fmt.Errorf("%w: it names the database %s", store.ErrMoved, *named)
	}
	return nil
}

// holdConceptsBase is holdConceptBase for a write that names many concepts and none of their bases — the counts of
// one answer. The registry's row of every base they stand in is taken FOR SHARE by one statement, in whatever order
// the server reads them: the shares agree with one another, and a move holds one row alone, so no two such
// statements stand in a cycle. A base that names a database answers ErrMoved before anything is written; a concept
// that stands in no base is left out, as the write's own join leaves it out.
func holdConceptsBase(ctx context.Context, tx *sql.Tx, conceptIDs []int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT b.database FROM bundles b JOIN concepts c ON c.bundle_id = b.id
		WHERE c.id = ANY($1) FOR SHARE OF b`, conceptIDs)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var named *string
		if err := rows.Scan(&named); err != nil {
			return mapErr(err)
		}
		if named != nil {
			return fmt.Errorf("%w: it names the database %s", store.ErrMoved, *named)
		}
	}
	return mapErr(rows.Err())
}

// LockBaseMoves takes the home's lock of the bases' moves and answers what releases it. The caller holds it from
// before it first reads the registry to the end of its run, a dry run's too, so that the registry it reads is as the
// run before left it: a stray's detection, the copy, the registration and the cleanup of a failure all stand of one
// run at a time, and no run drops the database another is writing. A second run waits here.
func (s *Store) LockBaseMoves(ctx context.Context) (func(), error) {
	conn, pid, err := lockAdvisory(ctx, s.db, movesLock)
	if err != nil {
		return nil, fmt.Errorf("the lock of the bases' move: %w", err)
	}
	return func() { unlock(ctx, conn, pid, s.db, movesLock) }, nil
}

// moveMark is what a move writes as the comment of the database it makes: the mark by which a later run knows a
// database it may drop. The comment is the mark, the base's id and the attempt, the last apart by a colon.
const moveMark = "capsa-migrate:"

// markMove writes the mark of a move on the database it made: the base's id and the attempt.
func markMove(ctx context.Context, q execer, name, bundleID, attempt string) error {
	quoted, err := quoteDatabase(name)
	if err != nil {
		return err
	}
	// The comment is a literal in the statement — the statement takes no parameter —, quoted as SQL quotes a
	// string: the mark, the base's id and the attempt of this move.
	mark := "'" + strings.ReplaceAll(moveMark+bundleID+":"+attempt, "'", "''") + "'"
	if _, err := q.ExecContext(ctx, `COMMENT ON DATABASE `+quoted+` IS `+mark); err != nil {
		return fmt.Errorf("mark the database %s: %w", name, mapErr(err))
	}
	return nil
}

// moveOf is what the comment of a database says of the move that made it: the base's id and the attempt. stands is
// false for a database that is not there; marked is false for one whose comment carries no mark of a move.
func moveOf(ctx context.Context, q querier, name string) (bundleID, attempt string, stands, marked bool, err error) {
	var comment sql.Null[string]
	err = q.QueryRowContext(ctx, `SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1`, name).Scan(&comment)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, false, nil
	}
	if err != nil {
		return "", "", false, false, fmt.Errorf("the comment of the database %s: %w", name, mapErr(err))
	}
	// The mark is a prefix and the base's id ends at the first colon after it: an id has none, and an attempt has.
	rest, marked := strings.CutPrefix(comment.V, moveMark)
	if !comment.Valid || !marked {
		return "", "", true, false, nil
	}
	bundleID, attempt, _ = strings.Cut(rest, ":")
	return bundleID, attempt, true, true, nil
}

// dropUnregistered drops a database the registry names for no base, and says whether it did — on the proof that a
// move made it for this base: the database's comment carries the mark of a move naming bundleID. A run's cleanup
// names its attempt too and drops what that attempt alone made; before a move no attempt is named, and a stray of
// any attempt of the base is dropped — the database of an earlier run that did not end, into which nothing was
// routed. A database with no mark, or another base's, is refused with ErrDatabaseTaken and never dropped. The caller
// holds the lock of the bases' moves (LockBaseMoves).
func (s *Store) dropUnregistered(ctx context.Context, name, bundleID, attempt string) (bool, error) {
	var named bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM bundles WHERE database = $1)`, name).Scan(&named); err != nil {
		return false, mapErr(err)
	}
	if named {
		return false, nil
	}
	made, madeAttempt, stands, marked, err := moveOf(ctx, s.db, name)
	if err != nil || !stands {
		return false, err
	}
	if !marked || made != bundleID || (attempt != "" && madeAttempt != attempt) {
		return false, fmt.Errorf("%w: the database %s is not dropped", store.ErrDatabaseTaken, name)
	}
	if err := dropDatabase(ctx, s.db, name); err != nil {
		return false, err
	}
	return true, nil
}

// moveBase is the move itself once the base's database stands and dst is its store: the home's transaction, the
// copy, the verification and the home's forgetting. It answers with the transaction rolled back when it fails.
//
// The base is held against writes from the first statement: its row is taken FOR UPDATE, as a deletion of the base
// takes it, and then the tables that hold a base's rows are locked under SHARE, which every INSERT, UPDATE and
// DELETE and every row lock of another transaction waits for. The row comes first: every write of the base's rows
// holds the row FOR SHARE while it runs (holdBase), so the move holding the tables while it waited for a share of
// the row would stand in a cycle with a write that passed its share and asked a table. A write that passed its share
// before the move ends while the move waits at the row — and is in the copy; one that comes after waits there and
// reads the row as the move left it. Every write that stood in flight has ended when the tables are granted, so the
// rows the copy reads are the base's whole.
func (s *Store) moveBase(ctx context.Context, b *store.Bundle, name string, dst *Store, audit store.AuditRow, moved *store.BaseMigration) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = tx.Rollback() }()
	var named *string
	if err := tx.QueryRowContext(ctx, `SELECT database FROM bundles WHERE id = $1 FOR UPDATE`, b.ID).Scan(&named); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		return mapErr(err)
	}
	if named != nil {
		return fmt.Errorf("%w: it names the database %s", store.ErrMoved, *named)
	}
	if _, err := tx.ExecContext(ctx, `LOCK TABLE `+heldTables+` IN SHARE MODE`); err != nil {
		return fmt.Errorf("hold the base against writes: %w", mapErr(err))
	}
	// The audit lock, held to the commit: no row of any log in the home takes a number meanwhile, so the one read
	// now is the one the move's row takes in both.
	head, err := nextAuditNumber(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := baseRowCounts(ctx, tx, b.ID)
	if err != nil {
		return err
	}

	dconn, err := dst.db.Conn(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = dconn.Close() }()
	dtx, err := dconn.BeginTx(ctx, nil)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = dtx.Rollback() }()
	if _, err := copyBase(ctx, conn, tx, b.ID, dconn); err != nil {
		return err
	}
	if err := setBaseSequences(ctx, dtx); err != nil {
		return err
	}
	// Verified before the home forgets: the counts by table, and one concept answered from there.
	there, err := baseRowCounts(ctx, dtx, b.ID)
	if err != nil {
		return err
	}
	if !maps.Equal(rows, there) {
		return fmt.Errorf("the database holds another count than the home: %v and %v", countsLine(rows), countsLine(there))
	}
	if rows["concepts"] > 0 {
		var path string
		if err := dtx.QueryRowContext(ctx, `SELECT path FROM concepts WHERE bundle_id = $1 ORDER BY id LIMIT 1`, b.ID).Scan(&path); err != nil {
			return fmt.Errorf("a concept read from the database: %w", mapErr(err))
		}
	}
	detail := map[string]any{"slug": b.Slug, "database": name, "rows": rows}
	if err := migrateRow(ctx, dtx, head, audit, b, detail); err != nil {
		return err
	}
	if err := dtx.Commit(); err != nil {
		return fmt.Errorf("the commit of the base's database: %w", mapErr(err))
	}

	// The home forgets: the base's concepts with all that hangs under them — its assets among them —, its blobs, its
	// review's marks, its acronyms and its connections with their secrets — which hang under the base alone — and the audit rows
	// that moved — every one below the move's number, which are the ones the copy read. The base's own row stays: the
	// registry's.
	// The move's row is written before the old ones are forgotten: auditRow takes one past the greatest number
	// standing, and the base's rows are often the home's head — once they are gone the row would take a lower
	// number than the one the base's database wrote.
	if _, err := tx.ExecContext(ctx, `DELETE FROM concepts WHERE bundle_id = $1`, b.ID); err != nil {
		return fmt.Errorf("the home forgets the base: %w", mapErr(err))
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE bundle_id = $1`, b.ID); err != nil {
		return fmt.Errorf("the home forgets the connections: %w", mapErr(err))
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM blobs WHERE bundle_id = $1`, b.ID); err != nil {
		return fmt.Errorf("the home forgets the blobs: %w", mapErr(err))
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM review_marks WHERE bundle_id = $1`, b.ID); err != nil {
		return fmt.Errorf("the home forgets the review's marks: %w", mapErr(err))
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM acronyms WHERE bundle_id = $1`, b.ID); err != nil {
		return fmt.Errorf("the home forgets the acronyms: %w", mapErr(err))
	}
	if _, err := tx.ExecContext(ctx, `UPDATE bundles SET database = $2 WHERE id = $1`, b.ID, name); err != nil {
		return fmt.Errorf("the registry names the database: %w", mapErr(err))
	}
	if err := auditRow(ctx, tx, audit, &store.Bundle{ID: b.ID, Slug: b.Slug}, b.Slug, detail); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_log WHERE bundle_id = $1 AND seq < $2`, b.ID, head); err != nil {
		return fmt.Errorf("the home forgets the base's audit rows: %w", mapErr(err))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("the commit of the home: %w", mapErr(err))
	}
	moved.Rows, moved.Head = rows, head
	return nil
}

// migrateRow is an audit row under a number given — the one the home's log takes too: a move's row, and a base's
// making's (StartOwnBase), in the base's database, on the base's own transaction. It is the row auditRow writes in
// the home, by the one statement (insertAuditRow); the number is the home's transaction's, read on the home's log
// under the audit's lock (nextAuditNumber) and never on this log's — auditRow reads its own there.
func migrateRow(ctx context.Context, tx *sql.Tx, seq int64, a store.AuditRow, b *store.Bundle, detail map[string]any) error {
	raw, err := json.Marshal(detail) //nolint:errchkjson // identifiers and counts
	if err != nil {
		return fmt.Errorf("the audit detail: %w", err)
	}
	data, err := json.Marshal(auditData{Token: a.TokenID, Actor: a.Actor, Bundle: b.Slug, Detail: raw}) //nolint:errchkjson // as auditRow's
	if err != nil {
		return fmt.Errorf("the audit detail: %w", err)
	}
	return insertAuditRow(ctx, tx, seq, a.Action, &b.ID, b.Slug, true, data)
}

// baseTableNames is the tables that hold a base's rows, in baseTables' order.
func baseTableNames() []string {
	names := make([]string, len(baseTables))
	for i, t := range baseTables {
		names[i] = t.name
	}
	return names
}

// countsLine is a count by table as one line, tables in name order: for an error, where the counts are named.
func countsLine(rows map[string]int64) string {
	keys := slices.Sorted(maps.Keys(rows))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + strconv.FormatInt(rows[k], 10)
	}
	return strings.Join(parts, " ")
}
