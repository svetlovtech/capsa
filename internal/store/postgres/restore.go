package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/svetlovtech/capsa/internal/store"
)

// The loading of the archive backup.go writes.

var (
	// ErrNotEmpty: the target of a restore holds a table of its own. A restore goes into an empty database alone, and
	// nothing is written.
	ErrNotEmpty = errors.New("the database is not empty")
	// The audit row of a restore names the command and its own action.
	restoreActor  = "cli:restore"
	restoreAction = "backup.restore"
)

// createLedger makes the table of the ledger as Apply makes it. Its rows are not written here: they come with the data.
const createLedger = `CREATE TABLE schema_migrations (
	version    integer PRIMARY KEY,
	name       text NOT NULL,
	checksum   text NOT NULL,
	applied_at timestamptz NOT NULL DEFAULT now()
)`

// RestoreOptions is what a restore is told beside its targets.
type RestoreOptions struct {
	// PerBase is CAPSA_DATABASE_PER_BASE. With it off an archive that holds a base's own database is refused, naming
	// the database: the server reads every base from the home, and the base would stand there empty.
	PerBase bool
}

// Restore loads the archive in file into the databases the configuration names — one for each database of the
// archive, by its name — and into every base's database the archive holds, and answers the archive's manifest.
//
// A database of the archive that the configuration names is today's target. One it does not name and whose entry
// says base is a base's: its target is the home's server, under the archive's name, and it is asked what the home
// is — empty, with the two extensions. Another database is refused, naming it.
//
// Nothing is written before every target is read to be empty (ErrNotEmpty) and to have the two extensions, and
// before the archive's ledger is held against the migrations this capsa carries: a ledger past the last of them was
// made by a newer capsa and is refused naming the two versions (LedgerAheadError); a migration of another family is
// refused naming its version, since its file cannot be run. An archive that holds a base's own database is refused
// where CAPSA_DATABASE_PER_BASE is off.
//
// Then each database is made in one transaction, under the ledger's lock: the schema as the backup's ledger had it
// — the files the ledger holds, and no row, for the rows come with the data —, the tables parents first, the
// sequences set again, and one audit row. The rows of every table are counted against the manifest's before the
// commit, and a mismatch takes everything back. A ledger older than this capsa's is left as it stands: the next
// start moves it forward, as it does for any database.
//
// Databases are restored one after the other — the home's first —, so a failure at the second of two leaves the
// first restored: the error names both.
func Restore(ctx context.Context, file *os.File, targets []Source, opt RestoreOptions) (Manifest, error) {
	a, err := ReadArchive(file)
	if err != nil {
		return Manifest{}, err
	}
	fsys, err := Schema()
	if err != nil {
		return Manifest{}, err
	}
	known, err := Load(fsys)
	if err != nil {
		return Manifest{}, err
	}
	if len(targets) == 0 {
		return Manifest{}, errors.New("no database is named to restore into")
	}
	byName := make(map[string]Source, len(targets))
	for _, t := range targets {
		byName[t.Name] = t
	}
	opened := make([]*sql.DB, 0, len(a.Manifest.Databases))
	defer func() {
		for _, db := range opened {
			_ = db.Close()
		}
	}()
	migs := make([][]Migration, 0, len(a.Manifest.Databases))
	for _, d := range a.Manifest.Databases {
		src, err := targetOf(&d, byName, targets[0], opt)
		if err != nil {
			return Manifest{}, err
		}
		held, err := heldMigrations(&d, known)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", d.Name, err)
		}
		migs = append(migs, held)
		db, err := Open(src.URL)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", d.Name, err)
		}
		opened = append(opened, db)
		if err := requireEmpty(ctx, db); err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", d.Name, err)
		}
	}
	for i, d := range a.Manifest.Databases {
		err := restoreDatabase(ctx, file, opened[i], &d, a.Bytes[i], a.Sequences[i], migs[i], a.Manifest.SHA256)
		switch {
		case err == nil:
		case i == 0:
			return Manifest{}, fmt.Errorf("%s: %w", d.Name, err)
		default:
			return Manifest{}, fmt.Errorf("%s: %w (the databases before it in the archive were restored: %s)", d.Name, err,
				strings.Join(namesOf(a.Manifest.Databases[:i]), ", "))
		}
	}
	return a.Manifest, nil
}

// targetOf is where a database of the archive is restored: one the configuration names is today's target, by its
// name; one it does not name and whose entry says base is a base's — the home's server, under the archive's name.
// Another is refused, naming it: the archive holds a database the configuration names nowhere. The first target
// is the home.
func targetOf(d *DatabaseBackup, byName map[string]Source, home Source, opt RestoreOptions) (Source, error) {
	if src, ok := byName[d.Name]; ok {
		return src, nil
	}
	if !d.Base {
		return Source{}, fmt.Errorf("the archive holds the database %s, and the configuration names none so", d.Name)
	}
	if !opt.PerBase {
		return Source{}, fmt.Errorf("the archive holds the database %s of a base, and CAPSA_DATABASE_PER_BASE is off: with it off the server reads every base from the home",
			d.Name)
	}
	url, err := InDatabase(home.URL, d.Name)
	if err != nil {
		return Source{}, fmt.Errorf("the database %s of a base: %w", d.Name, err)
	}
	return Source{Name: d.Name, URL: url}, nil
}

// namesOf is the names of the databases, in the archive's order.
func namesOf(databases []DatabaseBackup) []string {
	out := make([]string, 0, len(databases))
	for _, d := range databases {
		out = append(out, d.Name)
	}
	return out
}

// heldMigrations is what makes the schema of a database of the archive: the files this capsa carries for the rows
// of its ledger, ascending, of a ledger a restore can replay (replayable).
func heldMigrations(d *DatabaseBackup, known []Migration) ([]Migration, error) {
	applied := make([]appliedRow, 0, len(d.Ledger))
	for _, row := range d.Ledger {
		applied = append(applied, appliedRow{version: row.Version, name: row.Name, checksum: row.Checksum})
	}
	held, err := replayable(applied, known)
	if err != nil {
		return nil, fmt.Errorf("the backup's ledger: %w", err)
	}
	var out []Migration
	for _, m := range known {
		if held[m.Version] {
			out = append(out, m)
		}
	}
	return out, nil
}

// replayable sets the rows of a ledger against the migrations this capsa carries, and answers the versions it holds.
// The ledger is read as a start reads it — a newer capsa's or a changed file is refused — and then a row whose file
// this capsa does not carry is refused too: a start leaves such a row as it is, but no schema can be made from it.
// A restore asks it of an archive's ledger, and a backup of the database it reads: nothing is published that a
// restore would refuse.
func replayable(applied []appliedRow, known []Migration) (map[int]bool, error) {
	if _, err := pendingMigrations(applied, known); err != nil {
		return nil, err
	}
	carrying := make(map[int]bool, len(known))
	for _, m := range known {
		carrying[m.Version] = true
	}
	held := make(map[int]bool, len(applied))
	for _, row := range applied {
		switch {
		case !carrying[row.version]:
			return nil, fmt.Errorf("the ledger holds version %d (%s), a migration this capsa does not carry: the schema cannot be made from it",
				row.version, row.name)
		case held[row.version]:
			return nil, fmt.Errorf("the ledger holds version %d twice", row.version)
		}
		held[row.version] = true
	}
	return held, nil
}

// requireEmpty refuses a database that holds a table of its own, before anything is written, and asks of it what a
// start asks: the two extensions and pg_textsearch's library.
func requireEmpty(ctx context.Context, db *sql.DB) error {
	if err := Require(ctx, db); err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = conn.Close() }()
	return emptyTarget(ctx, conn)
}

// sequenceNames is the sequences of the schema, in name order.
func sequenceNames(ctx context.Context, q querier, schema string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind = 'S' ORDER BY c.relname`, schema)
	if err != nil {
		return nil, fmt.Errorf("the sequences: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("the sequences: %w", mapErr(err))
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the sequences: %w", mapErr(err))
	}
	return out, nil
}

// emptyTarget reads the catalog: a table of any kind, outside the server's and the extensions' own, is ErrNotEmpty
// and names the first.
func emptyTarget(ctx context.Context, q querier) error {
	rels, err := relations(ctx, q)
	if err != nil {
		return err
	}
	for _, r := range rels {
		if r.extension || slices.Contains(systemSchemas, r.schema) {
			continue
		}
		return fmt.Errorf("%w: it holds the table %s.%s", ErrNotEmpty, r.schema, r.name)
	}
	return nil
}

// restoreDatabase makes one database from its part of the archive, in one transaction.
func restoreDatabase(ctx context.Context, file *os.File, db *sql.DB, d *DatabaseBackup, tables []tableBytes, seqs []sequence,
	migs []Migration, digest string,
) error {
	// The ledger's lock: a start that opens this database waits here, and finds the ledger as it stands.
	conn, pid, err := lockLedger(ctx, db)
	if err != nil {
		return err
	}
	defer unlock(ctx, conn, pid, db)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("the transaction of the restore: %w", mapErr(err))
	}
	defer func() { _ = tx.Rollback() }()
	// Read again under the lock: a start that held it made the schema meanwhile.
	if err := emptyTarget(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, createLedger); err != nil {
		return fmt.Errorf("the table %s: %w", ledgerTable, mapErr(err))
	}
	for _, m := range migs {
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			if ctx.Err() != nil {
				return cutOff(m, ctx.Err())
			}
			return migrationFailed(m, err)
		}
	}
	schema, err := schemaOf(ctx, tx)
	if err != nil {
		return err
	}
	rels, err := relations(ctx, tx)
	if err != nil {
		return err
	}
	carried, err := carriedTables(rels, schema)
	if err != nil {
		return err
	}
	// The archive writes into the tables the schema holds, and into no other a manifest may name.
	if len(carried) != len(d.Tables) || slices.ContainsFunc(d.Tables, func(t TableCount) bool {
		return !slices.Contains(carried, t.Name)
	}) {
		return errors.New("the archive's manifest does not name the tables of the schema it says it was made from")
	}
	order, err := loadOrder(ctx, tx, schema, carried)
	if err != nil {
		return err
	}
	for _, name := range order {
		i := slices.IndexFunc(d.Tables, func(t TableCount) bool { return t.Name == name })
		q := pgx.Identifier{schema, name}.Sanitize()
		rows, err := copyIn(ctx, conn, file, q, tables[i])
		if err != nil {
			return fmt.Errorf("the table %s: %w", name, err)
		}
		if rows != d.Tables[i].Rows {
			return fmt.Errorf("the table %s: the manifest says %d rows and the copy loaded %d", name, d.Tables[i].Rows, rows)
		}
	}
	names, err := sequenceNames(ctx, tx, schema)
	if err != nil {
		return err
	}
	if !slices.Equal(names, d.Sequences) {
		return fmt.Errorf("the archive's manifest does not name the sequences of the schema: %s", strings.Join(names, ", "))
	}
	for _, seq := range seqs {
		// A sequence is named to setval as text — its qualified, quoted name — for an identifier there is read as a column.
		q := pgx.Identifier{schema, seq.Name}.Sanitize()
		if _, err := tx.ExecContext(ctx, `SELECT setval($1::regclass, $2, $3)`, q, seq.Last, seq.Called); err != nil {
			return fmt.Errorf("the sequence %s: %w", seq.Name, mapErr(err))
		}
	}
	var rows int64
	for _, t := range d.Tables {
		var n int64
		q := pgx.Identifier{schema, t.Name}.Sanitize()
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM `+q).Scan(&n); err != nil {
			return fmt.Errorf("counting %s: %w", t.Name, mapErr(err))
		}
		if n != t.Rows {
			return fmt.Errorf("the table %s: the manifest says %d rows and the database holds %d", t.Name, t.Rows, n)
		}
		rows += n
	}
	detail := map[string]any{"sha256": digest, "rows": rows, "tables": len(d.Tables)}
	if err := auditRow(ctx, tx, store.AuditRow{Actor: restoreActor, Action: restoreAction}, nil, "", detail); err != nil {
		return fmt.Errorf("the audit row of the restore: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("the commit of the restore: %w", mapErr(err))
	}
	return nil
}

// loadOrder is the order the tables are loaded in: a parent before every table under a foreign key to it, for a
// copy checks each row's key as it is written; among tables that wait for nothing, the name order. A schema whose
// tables wait for one another cannot be loaded so, and is an error naming them.
func loadOrder(ctx context.Context, tx *sql.Tx, schema string, tables []string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT child.relname, parent.relname
		FROM pg_constraint c
		JOIN pg_class child ON child.oid = c.conrelid
		JOIN pg_class parent ON parent.oid = c.confrelid
		WHERE c.contype = 'f' AND c.connamespace = (SELECT oid FROM pg_namespace WHERE nspname = $1)`, schema)
	if err != nil {
		return nil, fmt.Errorf("the schema's foreign keys: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	waits := make(map[string]map[string]struct{}, len(tables))
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			return nil, fmt.Errorf("the schema's foreign keys: %w", mapErr(err))
		}
		if !slices.Contains(tables, child) || !slices.Contains(tables, parent) {
			continue // a key to a table outside the schema's: not one the loading orders
		}
		if waits[child] == nil {
			waits[child] = make(map[string]struct{})
		}
		waits[child][parent] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the schema's foreign keys: %w", mapErr(err))
	}
	placed := make(map[string]bool, len(tables))
	order := make([]string, 0, len(tables))
	for len(order) < len(tables) {
		grew := false
		for _, name := range tables {
			if placed[name] {
				continue
			}
			if waitsOn(name, waits, placed) {
				continue
			}
			order, placed[name], grew = append(order, name), true, true
		}
		if !grew {
			var left []string
			for _, name := range tables {
				if !placed[name] {
					left = append(left, name)
				}
			}
			return nil, fmt.Errorf("the schema's tables wait for one another under foreign keys, and no order loads them: %s",
				strings.Join(left, ", "))
		}
	}
	return order, nil
}

// waitsOn says whether a table still waits for a parent, under a foreign key, that was not placed.
func waitsOn(name string, waits map[string]map[string]struct{}, placed map[string]bool) bool {
	for parent := range waits[name] {
		if !placed[parent] {
			return true
		}
	}
	return false
}

// copyIn loads one table's bytes of the archive into the table, in the driver's binary form, and answers how many
// rows it wrote. The copy runs on the connection the transaction is open on.
func copyIn(ctx context.Context, conn *sql.Conn, file *os.File, qualified string, b tableBytes) (int64, error) {
	var rows int64
	err := conn.Raw(func(dc any) error {
		c, ok := dc.(*stdlib.Conn)
		if !ok {
			return errors.New("the driver's connection is not pgx's")
		}
		tag, err := c.Conn().PgConn().CopyFrom(ctx, io.NewSectionReader(file, b.Off, b.Len), `COPY `+qualified+` FROM STDIN (FORMAT BINARY)`)
		if err != nil {
			return mapErr(err)
		}
		rows = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("%s: %w", qualified, err)
	}
	return rows, nil
}
