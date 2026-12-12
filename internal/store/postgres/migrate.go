package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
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
// what hangs under it, as the foreign keys ask. Every other table is the installation's and stays in the home. No
// column is listed here: a copy reads a table's columns from the catalog, so a column a migration adds is moved with
// its table.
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

// copyBaseTable carries one table's rows of the base — in the driver's binary form, so no text, no vector and no
// number is decoded on the way — and answers how many were written. An error ends the copy, and the error of the side
// that wrote is answered over the error of the side that only followed it to its end.
func copyBaseTable(ctx context.Context, home, dst *sql.Conn, t baseTable) (int64, error) {
	columns, err := tableColumns(ctx, home, t.name)
	if err != nil {
		return 0, err
	}
	list := strings.Join(columns, ", ")
	base := `current_setting('` + baseSetting + `')`
	read := `COPY (SELECT ` + list + ` FROM ` + t.name + ` WHERE ` + strings.ReplaceAll(t.where, "$1", base) + `) TO STDOUT (FORMAT BINARY)`
	write := `COPY ` + t.name + ` (` + list + `) FROM STDIN (FORMAT BINARY)`

	pr, pw := io.Pipe()
	readErr := make(chan error, 1)
	go func() {
		err := home.Raw(func(dc any) error {
			c, ok := dc.(*stdlib.Conn)
			if !ok {
				return errors.New("the driver's connection is not pgx's")
			}
			if _, err := c.Conn().PgConn().CopyTo(ctx, pw, read); err != nil {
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
	var rows int64
	err = dst.Raw(func(dc any) error {
		c, ok := dc.(*stdlib.Conn)
		if !ok {
			return errors.New("the driver's connection is not pgx's")
		}
		tag, err := c.Conn().PgConn().CopyFrom(ctx, pr, write)
		if err != nil {
			return mapErr(err)
		}
		rows = tag.RowsAffected()
		return nil
	})
	// A side that failed lets the other end: the pipe is closed to it with the error.
	if err != nil {
		_ = pr.CloseWithError(err)
	}
	if readErr := <-readErr; readErr != nil && err == nil {
		err = readErr
	}
	if err != nil {
		return 0, fmt.Errorf("copy %s: %w", t.name, err)
	}
	return rows, nil
}

// setBaseSequences puts every identity sequence of the tables a copy wrote one past the greatest id they hold in the
// database it runs in — a COPY takes an id as written and moves no sequence —, or back to its first number when the
// table is empty. The next row written there takes a number no moved row has.
func setBaseSequences(ctx context.Context, tx *sql.Tx) error {
	columns, err := identityColumns(ctx, tx)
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

// identityColumns is every identity column of the tables that hold a base's rows: the table and the column, in the
// order of the tables' names.
func identityColumns(ctx context.Context, q querier) ([][2]string, error) {
	names := make([]string, len(baseTables))
	for i, t := range baseTables {
		names[i] = t.name
	}
	rows, err := q.QueryContext(ctx, `SELECT c.relname, a.attname FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relname = ANY($1::text[]) AND a.attnum > 0 AND NOT a.attisdropped AND a.attidentity <> ''
		ORDER BY c.relname`, names)
	if err != nil {
		return nil, fmt.Errorf("the identity columns of a base's tables: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out [][2]string
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return nil, fmt.Errorf("the identity columns of a base's tables: %w", mapErr(err))
		}
		out = append(out, [2]string{table, column})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the identity columns of a base's tables: %w", mapErr(err))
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
