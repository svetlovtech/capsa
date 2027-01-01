package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/svetlovtech/capsa/internal/store"
)

// The loading of the archive backup.go writes.

var (
	// ErrNotEmpty: the target of a restore holds a table of its own. A restore goes into an empty database alone, and
	// nothing is written.
	errNotEmpty = errors.New("the database is not empty")
	// ErrNoCreatedB: the role may not make a database (CREATEDB) that a restore has to make for a base of the archive,
	// and the archive is refused with nothing written. The error names the grant an administrator runs.
	errNoCreatedB = errors.New("the role may not make a database")
	// ErrNoTemplate: the template a base's database is made from is missing and the role may not stand it — a start,
	// the making of a base and a restore stand it from template0 and the two extensions —, and the archive is refused
	// with nothing written. The error names the statements an administrator runs.
	errNoTemplate = errors.New("the template database is missing")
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
	// Width is the vectors' width, the configured model's: the template a restore stands when it is missing is
	// opened once at it, as a start opens every database, and its index of the vector search is built at it.
	Width uint
	// FileStore is the installation's file store, where the bytes of the blobs the archive's part carries go
	// before any row is loaded. An archive with a part and no store is refused, with nothing written.
	FileStore store.BlobFileStore
}

// Restore loads the archive in file into the databases the configuration names — one for each database of the
// archive, by its name — and into every base's database the archive holds, and answers the archive's manifest.
//
// A database of the archive that the configuration names is today's target. One it does not name and whose entry
// says base is a base's: its target is the home's server, under the archive's name, and it is asked what the home
// is — empty, with the two extensions. Another database is refused, naming it.
//
// Nothing is written before every target is read to be empty (errNotEmpty) and to have the two extensions, and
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
// Databases are restored one after the other — the home's first —, so a failure at a later one leaves the ones
// before it restored, a database the run made as one that stood before it, and the error names every database by
// its state. What the run made and did not restore is taken back: there the server is as it found it.
func Restore(ctx context.Context, file *os.File, targets []Source, opt RestoreOptions) (Manifest, error) {
	a, err := readArchive(file)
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
	home := targets[0]
	srcs := make([]Source, 0, len(a.Manifest.Databases))
	for i := range a.Manifest.Databases {
		src, err := targetOf(&a.Manifest.Databases[i], byName, home, opt)
		if err != nil {
			return Manifest{}, err
		}
		srcs = append(srcs, src)
	}
	homeDB, err := Open(home.URL)
	if err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", home.Name, err)
	}
	opened = append(opened, homeDB)
	// Every ledger is held against this capsa's migrations first: nothing of the archive is replayable or nothing is.
	migs := make([][]migration, 0, len(a.Manifest.Databases))
	for i := range a.Manifest.Databases {
		held, err := heldMigrations(&a.Manifest.Databases[i], known)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", a.Manifest.Databases[i].Name, err)
		}
		migs = append(migs, held)
	}
	lacking, err := lackingOf(ctx, homeDB, a.Manifest.Databases)
	if err != nil {
		return Manifest{}, err
	}
	pools := make([]*sql.DB, len(a.Manifest.Databases))
	// Every database that stands is read to be empty before anything is made.
	for i := range a.Manifest.Databases {
		if slices.Contains(lacking, a.Manifest.Databases[i].Name) {
			continue
		}
		db, err := Open(srcs[i].URL)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", a.Manifest.Databases[i].Name, err)
		}
		opened = append(opened, db)
		pools[i] = db
		if err := requireEmpty(ctx, db); err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", a.Manifest.Databases[i].Name, err)
		}
	}
	// The part of the blobs goes into the file store before any row: a row whose column is NULL promises its file
	// there.
	if err := restoreBlobs(ctx, file, a, opt.FileStore); err != nil {
		return Manifest{}, err
	}
	made, err := makeLacking(ctx, home, homeDB, lacking, opt)
	if err != nil {
		return Manifest{}, err
	}
	// What the run made and restored stands, as a database that stood before the run does: the error of a failure
	// at a later database names it among the restored, and what becomes of it is the operator's. What the run made
	// and did not restore is taken back: there the server is as it found it.
	restored := make(map[string]bool, len(made))
	loaded := false
	defer func() {
		if loaded {
			return
		}
		for _, name := range made {
			if restored[name] {
				continue
			}
			_ = dropDatabase(context.WithoutCancel(ctx), homeDB, name)
		}
	}()
	for _, name := range lacking {
		i := slices.IndexFunc(a.Manifest.Databases, func(d databaseBackup) bool { return d.Name == name })
		db, err := Open(srcs[i].URL)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", name, err)
		}
		opened = append(opened, db)
		pools[i] = db
		if err := requireEmpty(ctx, db); err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	for i, d := range a.Manifest.Databases {
		err := restoreDatabase(ctx, file, pools[i], &d, a.Bytes[i], a.Sequences[i], migs[i], a.Manifest.SHA256)
		switch {
		case err == nil:
			restored[d.Name] = true
		case i == 0:
			return Manifest{}, fmt.Errorf("%s: %w", d.Name, err)
		default:
			return Manifest{}, fmt.Errorf("%s: %w (restored and standing: %s; not restored: %s)", d.Name, err,
				strings.Join(namesOf(a.Manifest.Databases[:i]), ", "), strings.Join(namesOf(a.Manifest.Databases[i:]), ", "))
		}
	}
	loaded = true
	return a.Manifest, nil
}

// restoreBlobs writes the part of the blobs — the bytes of every blob the archive's databases keep in a file
// store — into the file store of the configuration, each checked against its sum as it is written. An archive
// with no part writes nothing; one with a part and no file store set is refused, with nothing written.
func restoreBlobs(ctx context.Context, file *os.File, a *archive, files store.BlobFileStore) error {
	p := a.Manifest.Blobs
	if p == nil {
		return nil
	}
	if files == nil {
		return fmt.Errorf("the archive holds the bytes of %d blobs and no file store is set (CAPSA_FILES_DIR or CAPSA_S3_BUCKET): "+
			"the bases would stand without their files", len(p.Files))
	}
	off := a.Blobs.Off
	for _, f := range p.Files {
		h := sha256.New()
		if err := files.Put(ctx, f.SHA256, f.Size, io.TeeReader(io.NewSectionReader(file, off, f.Size), h)); err != nil {
			return fmt.Errorf("the blob %s: %w", f.SHA256, err)
		}
		if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
			return fmt.Errorf("the blob %s: %w", f.SHA256, errDamaged)
		}
		off += f.Size
	}
	return nil
}

// lackingOf is every base's database of the archive that the home's server does not have, in the archive's order.
func lackingOf(ctx context.Context, homeDB *sql.DB, databases []databaseBackup) ([]string, error) {
	var bases []string
	for _, d := range databases {
		if d.Base {
			bases = append(bases, d.Name)
		}
	}
	if len(bases) == 0 {
		return nil, nil
	}
	stands, err := databasesOf(ctx, homeDB)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(bases, func(name string) bool { return stands[name] }), nil
}

// makeLacking makes, before anything is loaded, every base's database the home's server lacks (lackingOf): from
// the template — a copy of its files, the two extensions with them — and emptied of the tables the copy holds, for
// a restore goes into an empty database and makes the schema from the archive's ledger. The role is asked first
// what the making needs, CREATEDB and then the template: each that is missing is the refusal that names what an
// administrator runs, as the making of a base refuses. A template that is missing is stood first, as a start
// stands it, by a role that may. What was made is taken back when the making fails half-way, and a take-back
// that fails is answered beside the cause. It names the databases it made, the template it stood among them.
func makeLacking(ctx context.Context, home Source, homeDB *sql.DB, lacking []string, opt RestoreOptions) (made []string, err error) {
	if len(lacking) == 0 {
		return nil, nil
	}
	takeBack := func(what error) error {
		var left []string
		for _, name := range made {
			if dropErr := dropDatabase(context.WithoutCancel(ctx), homeDB, name); dropErr != nil {
				what = errors.Join(what, fmt.Errorf("the database %s it made stands: %w", name, dropErr))
				left = append(left, name)
			}
		}
		made = left
		return what
	}
	role, may, err := createDatabaseRight(ctx, homeDB)
	if err != nil {
		return nil, err
	}
	if !may {
		return nil, fmt.Errorf("%w: the role %s; an administrator runs ALTER ROLE %s CREATEDB", errNoCreatedB, role, role)
	}
	templateStands, err := hasDatabase(ctx, homeDB, store.TemplateDatabase)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", store.TemplateDatabase, err)
	}
	if !templateStands {
		if err := standTemplate(ctx, home, homeDB, opt.Width); err != nil {
			return nil, err
		}
		made = append(made, store.TemplateDatabase)
	}
	for _, name := range lacking {
		if err := createDatabase(ctx, homeDB, name, store.TemplateDatabase); err != nil {
			return made, takeBack(fmt.Errorf("the database %s of a base: %w", name, err))
		}
		made = append(made, name)
		dsn, err := InDatabase(home.URL, name)
		if err == nil {
			err = emptyTheCopy(ctx, dsn)
		}
		if err != nil {
			return made, takeBack(fmt.Errorf("the database %s of a base: %w", name, err))
		}
	}
	return made, nil
}

// standTemplate stands the template a restore found missing as a start stands it: made from template0, with the
// two extensions, and opened once at the width given — which brings it to the head of the migrations — and closed
// before a copy is made of it, for the server refuses a copy from a template another session holds. A role that
// may not reads errNoTemplate with the statements an administrator runs and the cause beside them; what was made
// of the template is dropped, since a copy of it would carry no extension.
func standTemplate(ctx context.Context, home Source, homeDB *sql.DB, width uint) error {
	refusal := func(cause error) error {
		return errors.Join(fmt.Errorf("%w: the role may not stand it; an administrator runs %s — %s", errNoTemplate,
			store.TemplateStatements, store.TemplateOwnership), cause)
	}
	if err := createDatabase(ctx, homeDB, store.TemplateDatabase, "template0"); err != nil {
		return refusal(fmt.Errorf("it was not made: %w", err))
	}
	dsn, err := InDatabase(home.URL, store.TemplateDatabase)
	if err == nil {
		err = CreateExtensions(ctx, dsn)
	}
	if err == nil {
		var db *sql.DB
		if db, err = Open(dsn); err == nil {
			var st *Store
			st, err = NewDim(ctx, db, width)
			if st == nil {
				_ = db.Close()
			} else {
				err = errors.Join(err, st.Close())
			}
		}
	}
	if err == nil {
		return nil
	}
	what := refusal(fmt.Errorf("what was made of it fell short: %w", err))
	if dropErr := dropDatabase(context.WithoutCancel(ctx), homeDB, store.TemplateDatabase); dropErr != nil {
		return errors.Join(what, fmt.Errorf("the template %s it made stands: %w", store.TemplateDatabase, dropErr))
	}
	return what
}

// databasesOf is the names of the databases of the home's server.
func databasesOf(ctx context.Context, q querier) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT datname FROM pg_database`)
	if err != nil {
		return nil, fmt.Errorf("the server's databases: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]bool, 16)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("the server's databases: %w", mapErr(err))
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the server's databases: %w", mapErr(err))
	}
	return out, nil
}

// emptyTheCopy drops from a database made from the template every table it holds that no extension owns: the copy
// carried the schema at the template's head, and the archive's ledger makes the schema anew. What an extension
// made, and the server's own, stands.
func emptyTheCopy(ctx context.Context, dsn string) error {
	db, err := Open(dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = conn.Close() }()
	rels, err := relations(ctx, conn)
	if err != nil {
		return err
	}
	for _, r := range rels {
		if r.extension || slices.Contains(systemSchemas, r.schema) {
			continue
		}
		if r.kind != "r" || r.partition {
			return fmt.Errorf("the copy of the template holds %s.%s, which is not an ordinary table", r.schema, r.name)
		}
		if _, err := conn.ExecContext(ctx, `DROP TABLE `+pgx.Identifier{r.schema, r.name}.Sanitize()+` CASCADE`); err != nil {
			return fmt.Errorf("the table %s of the copy: %w", r.name, mapErr(err))
		}
	}
	return emptyTarget(ctx, conn)
}

// targetOf is where a database of the archive is restored: one the configuration names is today's target, by its
// name; one it does not name and whose entry says base is a base's — the home's server, under the archive's name.
// Another is refused, naming it: the archive holds a database the configuration names nowhere. The first target
// is the home.
func targetOf(d *databaseBackup, byName map[string]Source, home Source, opt RestoreOptions) (Source, error) {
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
func namesOf(databases []databaseBackup) []string {
	out := make([]string, 0, len(databases))
	for _, d := range databases {
		out = append(out, d.Name)
	}
	return out
}

// heldMigrations is what makes the schema of a database of the archive: the files this capsa carries for the rows
// of its ledger, ascending, of a ledger a restore can replay (replayable).
func heldMigrations(d *databaseBackup, known []migration) ([]migration, error) {
	applied := make([]appliedRow, 0, len(d.Ledger))
	for _, row := range d.Ledger {
		applied = append(applied, appliedRow{version: row.Version, name: row.Name, checksum: row.Checksum})
	}
	held, err := replayable(applied, known)
	if err != nil {
		return nil, fmt.Errorf("the backup's ledger: %w", err)
	}
	var out []migration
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
func replayable(applied []appliedRow, known []migration) (map[int]bool, error) {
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

// emptyTarget reads the catalog: a table of any kind, outside the server's and the extensions' own, is errNotEmpty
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
		return fmt.Errorf("%w: it holds the table %s.%s", errNotEmpty, r.schema, r.name)
	}
	return nil
}

// restoreDatabase makes one database from its part of the archive, in one transaction.
func restoreDatabase(ctx context.Context, file *os.File, db *sql.DB, d *databaseBackup, tables []tableBytes, seqs []sequence,
	migs []migration, digest string,
) error {
	// The ledger's lock: a start that opens this database waits here, and finds the ledger as it stands.
	conn, pid, err := lockAdvisory(ctx, db, ledgerLock)
	if err != nil {
		return err
	}
	defer unlock(ctx, conn, pid, db, ledgerLock)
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
	if len(carried) != len(d.Tables) || slices.ContainsFunc(d.Tables, func(t tableCount) bool {
		return !slices.Contains(carried, t.Name)
	}) {
		return errors.New("the archive's manifest does not name the tables of the schema it says it was made from")
	}
	order, err := loadOrder(ctx, tx, schema, carried)
	if err != nil {
		return err
	}
	for _, name := range order {
		i := slices.IndexFunc(d.Tables, func(t tableCount) bool { return t.Name == name })
		q := pgx.Identifier{schema, name}.Sanitize()
		rows, err := copyIn(ctx, conn, file, q, d.Tables[i], tables[i])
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

// keptErrorReader keeps the error its reader answered: the copy reports it as its own, and the error of the archive
// is named as that. The copy reads in a goroutine of its own and may return before the goroutine ends, so the error
// is kept in an atomic pointer: Read stores it and keptErr loads it — never a bare read of the field.
type keptErrorReader struct {
	io.Reader
	err atomic.Pointer[error]
}

func (r *keptErrorReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		r.err.Store(&err)
	}
	return n, err //nolint:wrapcheck // a reader's error as it is: the copy must read io.EOF as the stream's end
}

// keptErr answers the error its reader answered, and nil where it answered none: io.EOF is the stream's end, not an
// error of the archive.
func (r *keptErrorReader) keptErr() error {
	if kept := r.err.Load(); kept != nil {
		return *kept
	}
	return nil
}

// copyIn loads one table's bytes of the archive into the table, in the driver's binary form, and answers how many
// rows it wrote. The copy runs on the connection the transaction is open on; the bytes are read as the copy wrote
// them, through the compression the manifest names.
func copyIn(ctx context.Context, conn *sql.Conn, file *os.File, qualified string, t tableCount, b tableBytes) (int64, error) {
	r, _, err := tableReader(file, t, b)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", qualified, err)
	}
	rd := &keptErrorReader{Reader: r}
	var rows int64
	rawErr := conn.Raw(func(dc any) error {
		c, ok := dc.(*stdlib.Conn)
		if !ok {
			return errors.New("the driver's connection is not pgx's")
		}
		tag, err := c.Conn().PgConn().CopyFrom(ctx, rd, `COPY `+qualified+` FROM STDIN (FORMAT BINARY)`)
		if err != nil {
			if kept := rd.keptErr(); kept != nil {
				return fmt.Errorf("%w: the table's bytes: %w", errDamaged, kept)
			}
			return mapErr(err)
		}
		rows = tag.RowsAffected()
		return nil
	})
	if rawErr != nil {
		return 0, fmt.Errorf("%s: %w", qualified, rawErr)
	}
	return rows, nil
}
