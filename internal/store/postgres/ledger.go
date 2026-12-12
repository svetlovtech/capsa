// Package postgres is capsa's store on PostgreSQL. It holds the schema's ledger: Apply brings a database to the
// schema of the migrations a binary carries, and refuses a ledger written by a newer capsa or an applied migration
// whose file changed. The contract is in docs/postgresql.md.
package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// ledgerLock is the number of the advisory lock every Apply takes: the processes that apply a schema wait for one another.
const ledgerLock int64 = 52110377

// unlockTimeout bounds the release of the lock, which runs with a context of its own: a call that was cancelled must not keep the lock.
const unlockTimeout = 30 * time.Second

// endWait bounds the wait for the server's process to be gone after it was told to end: the lock goes with it.
const endWait = 5 * time.Second

// migrationFile is the shape of a migration's name: four digits, an underscore, a name of small letters and digits joined by underscores, and .sql.
var migrationFile = regexp.MustCompile(`^(\d{4})_([a-z0-9]+(?:_[a-z0-9]+)*)\.sql$`)

// sqlStater is what the driver answers for a server's error: its code. The message is never read, since it may quote a file's text.
type sqlStater interface {
	SQLState() string
}

// Migration is one file of the schema, NNNN_name.sql.
type Migration struct {
	// Version is the file's number.
	Version int
	// Name is the file's name without its number and its suffix.
	Name string
	// Checksum is the SHA-256 of the file's bytes, in hex.
	Checksum string
	// sql is the file's text. It is never printed and never reaches an error.
	sql string
}

// String is the file's name without its suffix.
func (m Migration) String() string {
	return fmt.Sprintf("%04d_%s", m.Version, m.Name)
}

// LedgerAheadError: the database's ledger holds a migration past the one this binary carries at the same place,
// so a newer capsa made the database.
type LedgerAheadError struct {
	// Applied is the version the ledger holds.
	Applied int
	// Known is the version this binary carries at the ledger's place: 0 when it carries none there.
	Known int
}

func (e *LedgerAheadError) Error() string {
	if e.Known == 0 {
		return fmt.Sprintf("the schema ledger holds version %d, past the last migration of this capsa: the database was made by a newer capsa, so upgrade capsa", e.Applied)
	}
	return fmt.Sprintf("the schema ledger holds version %d where this capsa carries version %d: the database was made by a newer capsa, so upgrade capsa", e.Applied, e.Known)
}

// MigrationChangedError: a migration is applied in the database, and the file this binary carries is not the one that was applied.
type MigrationChangedError struct {
	Version int
	Name    string
	// Detail says what differs. It never carries the text of a file.
	Detail string
}

func (e *MigrationChangedError) Error() string {
	return fmt.Sprintf("the applied migration %04d_%s is not the file this capsa carries: %s", e.Version, e.Name, e.Detail)
}

// MigrationFailedError: the server refused a migration, so its transaction took back every trace of it, and nothing after it was applied.
type MigrationFailedError struct {
	Version int
	Name    string
	// SQLState is the server's code of the error, "unknown" when the driver answered none.
	SQLState string
}

func (e *MigrationFailedError) Error() string {
	return fmt.Sprintf("the migration %04d_%s failed (SQLSTATE %s) and left nothing of itself; nothing after it was applied", e.Version, e.Name, e.SQLState)
}

// appliedRow is one row of schema_migrations.
type appliedRow struct {
	version  int
	name     string
	checksum string
}

// Load reads the migrations of a directory in the order of their numbers: each file NNNN_name.sql, numbered from
// 0001. A file of another shape, two files of one number or no file at all is an error that names the file, never its text.
func Load(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("the migrations: %w", err)
	}
	var out []Migration
	named := map[int]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		version, name, ok := parseName(entry.Name())
		if !ok {
			return nil, fmt.Errorf("the migrations: %s is not named NNNN_name.sql", entry.Name())
		}
		if other, twice := named[version]; twice {
			return nil, fmt.Errorf("the migrations: %04d_%s and %04d_%s have one number", version, other, version, name)
		}
		named[version] = name
		body, err := fs.ReadFile(fsys, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("the migrations: %s: %w", entry.Name(), err)
		}
		out = append(out, Migration{Version: version, Name: name, Checksum: checksum(body), sql: string(body)})
	}
	if len(out) == 0 {
		return nil, errors.New("the migrations: no file to apply")
	}
	slices.SortFunc(out, func(a, b Migration) int { return a.Version - b.Version })
	return out, nil
}

// parseName reads a migration's number and name from its file's name.
func parseName(file string) (version int, name string, ok bool) {
	parts := migrationFile.FindStringSubmatch(file)
	if parts == nil {
		return 0, "", false
	}
	version, err := strconv.Atoi(parts[1])
	if err != nil || version == 0 {
		return 0, "", false
	}
	return version, parts[2], true
}

// checksum is the SHA-256 of a file's bytes, in hex.
func checksum(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Apply brings db to the schema of the migrations in fsys: every migration that is not applied yet runs in a
// transaction of its own, and its row in schema_migrations is written in the same transaction. A migration that
// fails leaves nothing of itself, and nothing after it is applied. Applying again changes nothing.
//
// It refuses a ledger that holds a migration past the ones fsys carries (LedgerAheadError: a newer capsa made the
// database, so capsa is to be upgraded) and an applied migration whose file is not the one that was applied
// (MigrationChangedError). A migration the server refuses is MigrationFailedError. An error of the server carries
// its code alone (Error): the message may quote a literal of a statement or name the address that was reached.
//
// A role that may not create in its schema opens a schema that stands: the table of the ledger is made when it
// stands not, and then alone. CREATE TABLE IF NOT EXISTS asks the right to create even of a table that stands, so
// it is not asked here.
func Apply(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	known, err := Load(fsys)
	if err != nil {
		return err
	}
	conn, pid, err := lockAdvisory(ctx, db, ledgerLock)
	if err != nil {
		return err
	}
	defer unlock(ctx, conn, pid, db, ledgerLock)
	// Every statement runs on the connection that holds the lock: a pool that holds one connection is not left
	// waiting for a second. The question and the making run there too, so two starts make the table once.
	var there bool
	if err := conn.QueryRowContext(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&there); err != nil {
		return fmt.Errorf("the table schema_migrations: %w", mapErr(err))
	}
	if !there {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE schema_migrations (
			version    integer PRIMARY KEY,
			name       text NOT NULL,
			checksum   text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
			return fmt.Errorf("the table schema_migrations: %w", mapErr(err))
		}
	}
	applied, err := appliedRows(ctx, conn)
	if err != nil {
		return err
	}
	pending, err := pendingMigrations(applied, known)
	if err != nil {
		return err
	}
	for _, m := range pending {
		if err := applyOne(ctx, conn, m); err != nil {
			return err
		}
	}
	return nil
}

// appliedRows reads the ledger: the version, the name and the checksum of every applied migration, in the order of the versions.
func appliedRows(ctx context.Context, conn *sql.Conn) ([]appliedRow, error) {
	rows, err := conn.QueryContext(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("reading schema_migrations: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []appliedRow
	for rows.Next() {
		var r appliedRow
		if err := rows.Scan(&r.version, &r.name, &r.checksum); err != nil {
			return nil, fmt.Errorf("reading schema_migrations: %w", mapErr(err))
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading schema_migrations: %w", mapErr(err))
	}
	return out, nil
}

// pendingMigrations sets the ledger against the migrations this binary carries. A row is judged by the file of
// its own number: the same name and the same checksum, or MigrationChangedError. A row past the last number this
// binary carries is a newer capsa's (LedgerAheadError); a number this binary does not carry, below its last, is
// another family's and is left as it is. What this binary carries and the ledger does not hold is pending, in the
// order of the numbers, whatever number was applied last: two migrations may be written at once, each in a
// build of its own, and the later number may reach a database first.
func pendingMigrations(applied []appliedRow, known []Migration) ([]Migration, error) {
	last := 0
	if len(known) > 0 {
		last = known[len(known)-1].Version
	}
	carried := make(map[int]Migration, len(known))
	for _, m := range known {
		carried[m.Version] = m
	}
	held := make(map[int]bool, len(applied))
	for _, row := range applied {
		m, ok := carried[row.version]
		switch {
		case !ok && row.version > last:
			return nil, &LedgerAheadError{Applied: row.version, Known: last}
		case !ok:
			held[row.version] = true
			continue
		case row.name != m.Name:
			return nil, changed(row, "the file is named "+m.String())
		case row.checksum != m.Checksum:
			return nil, changed(row, "another checksum")
		}
		held[row.version] = true
	}
	var pending []Migration
	for _, m := range known {
		if !held[m.Version] {
			pending = append(pending, m)
		}
	}
	return pending, nil
}

func changed(row appliedRow, detail string) error {
	return &MigrationChangedError{Version: row.version, Name: row.name, Detail: detail}
}

// applyOne runs one migration and writes its row, in one transaction: the server takes both back when either fails.
func applyOne(ctx context.Context, conn *sql.Conn, m Migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		if ctx.Err() != nil {
			return cutOff(m, ctx.Err())
		}
		return fmt.Errorf("the transaction of %s: %w", m, mapErr(err))
	}
	if err := runInLedger(ctx, tx, m); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		// A constraint trigger that waited for the commit raises here: the migration's, by its code alone, and the
		// transaction took everything back.
		if ctx.Err() != nil {
			return cutOff(m, ctx.Err())
		}
		return migrationFailed(m, err)
	}
	return nil
}

// cutOff is a migration whose call ended before the server answered: it left nothing of itself.
func cutOff(m Migration, err error) error {
	return fmt.Errorf("the migration %s was cut off and left nothing of itself: %w", m, err)
}

// runInLedger is a migration inside its transaction. The file's text is sent with no argument, so its statements
// go together and a file of several runs whole.
func runInLedger(ctx context.Context, tx *sql.Tx, m Migration) error {
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		if ctx.Err() != nil {
			return cutOff(m, ctx.Err())
		}
		return migrationFailed(m, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`,
		m.Version, m.Name, m.Checksum); err != nil {
		if ctx.Err() != nil {
			return cutOff(m, ctx.Err())
		}
		return fmt.Errorf("writing the row of %s: %w", m, mapErr(err))
	}
	return nil
}

// migrationFailed keeps the server's code of a refused migration and leaves its message out: it may quote the file's text.
func migrationFailed(m Migration, err error) error {
	code := "unknown"
	var server sqlStater
	if errors.As(err, &server) {
		code = server.SQLState()
	}
	return &MigrationFailedError{Version: m.Version, Name: m.Name, SQLState: code}
}

// lockAdvisory takes the advisory lock of a key on a connection held until unlock — Apply holds the ledger's for the
// whole of it, and a run that moves bases holds its own from before its first read to its end — and answers the
// number of the server's process behind that connection: a lock that cannot be released is released by ending the
// process.
func lockAdvisory(ctx context.Context, db *sql.DB, key int64) (*sql.Conn, int64, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("a connection for the lock: %w", mapErr(err))
	}
	// The process is named before the lock is taken: after it, a failure ends that process, and no connection goes
	// back to the pool with the lock — there it would keep every later taker waiting.
	var pid int64
	if err := conn.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		_ = conn.Close()
		return nil, 0, fmt.Errorf("the lock's connection: %w", mapErr(err))
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		ended, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		endHolder(ended, conn, pid, db)
		cancel()
		return nil, 0, fmt.Errorf("the lock: %w", mapErr(err))
	}
	return conn, pid, nil
}

// unlock releases the lock of the key and the connection. It runs detached from the call's context, so a cancelled
// call does not keep the lock. A release that fails ends the session that holds the lock: no connection goes back to
// the pool with it.
func unlock(ctx context.Context, conn *sql.Conn, pid int64, db *sql.DB, key int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
	defer cancel()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, key); err != nil {
		endHolder(ctx, conn, pid, db)
		return
	}
	_ = conn.Close()
}

// endHolder discards the connection that holds the lock: a session's end releases it. The server's process is
// ended after that, from a connection of the pool: while the held one is out of a pool of one connection there is
// none to take, and the call would wait to the end of its timeout.
func endHolder(ctx context.Context, conn *sql.Conn, pid int64, db *sql.DB) {
	_ = conn.Raw(func(any) error { return sqldriver.ErrBadConn })
	_, _ = db.ExecContext(ctx, `SELECT pg_terminate_backend($1, $2)`, pid, endWait.Milliseconds())
}
