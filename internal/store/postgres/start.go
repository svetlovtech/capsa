package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// The two extensions the schema needs. An administrator installs each once in the database: CREATE EXTENSION is a
// superuser's, and capsa never runs it — it verifies, and names what is missing with the command.
const (
	VectorExt     = "vector"
	TextSearchExt = "pg_textsearch"
	// PreloadLine is what the server's configuration names to load pg_textsearch's library. It is a server-start
	// parameter: the line is followed by a restart.
	PreloadLine = "shared_preload_libraries = 'pg_textsearch'"
	// libraryNotLoaded is the server's code when pg_textsearch's library is not loaded. A function of the extension
	// loads the library at its first call, and the library refuses to start there.
	libraryNotLoaded = "55000"
)

// neededExtensions is the order a missing extension is named in.
var neededExtensions = []string{VectorExt, TextSearchExt}

// ExtensionMissingError: an extension the schema needs is not installed in the database.
type ExtensionMissingError struct {
	// Name is the extension's: vector or pg_textsearch.
	Name string
}

// Command is what an administrator runs in the database, once.
func (e *ExtensionMissingError) Command() string { return "CREATE EXTENSION " + e.Name + ";" }

func (e *ExtensionMissingError) Error() string {
	s := fmt.Sprintf("the extension %s is not installed in this database, and capsa installs nothing: an administrator runs %s in it, once", e.Name, e.Command())
	if e.Name == TextSearchExt {
		// The command is refused by the server until the library loads: the line is named, or the command is run for nothing.
		s = fmt.Sprintf("%s — after %s is on the server and the server has restarted, since the server refuses the command until then", s, PreloadLine)
	}
	return s
}

// LibraryNotLoadedError: pg_textsearch is installed in the database, but the server was started without its
// library — a restart lost the line.
type LibraryNotLoadedError struct{}

func (e *LibraryNotLoadedError) Error() string {
	return fmt.Sprintf("pg_textsearch is installed in this database, but the server did not load its library: put %s in the server's configuration (postgresql.conf, or -c on the postgres command line) and restart the server", PreloadLine)
}

// Facts is what a database answered about itself at a start: identifiers and versions, never an address.
type Facts struct {
	// Version is the server's number, as SHOW server_version answers it.
	Version string
	// Extensions maps each extension the schema needs that is installed to its version. A missing one has no entry.
	Extensions map[string]string
	// Preloaded says pg_textsearch's library is loaded. It is read only when the extension is installed, so a
	// missing one leaves it false.
	Preloaded bool
}

// Inspect reads what a database is, without changing it: the server's version, the two extensions with their
// versions, and whether pg_textsearch's library is loaded. A missing extension is a fact here, not an error: Require
// refuses it. An error is the server's, by its code alone.
func Inspect(ctx context.Context, db *sql.DB) (Facts, error) {
	var f Facts
	if err := db.QueryRowContext(ctx, `SHOW server_version`).Scan(&f.Version); err != nil {
		return Facts{}, mapErr(err)
	}
	f.Extensions = make(map[string]string, len(neededExtensions))
	rows, err := db.QueryContext(ctx, extCatalogue)
	if err != nil {
		return Facts{}, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, version string
		if err := rows.Scan(&name, &version); err != nil {
			return Facts{}, mapErr(err)
		}
		f.Extensions[name] = version
	}
	if err := rows.Err(); err != nil {
		return Facts{}, mapErr(err)
	}
	if len(f.Extensions) < len(neededExtensions) {
		return f, nil
	}
	// The library cannot be asked about by an ordinary role: the setting that names it is a superuser's to read. A
	// call of the extension's function is asked instead, with a constant: it loads the library, or is refused.
	var probe string
	err = db.QueryRowContext(ctx, `SELECT to_bm25query('capsa')::text`).Scan(&probe)
	switch {
	case err == nil:
		f.Preloaded = true
	case stateOf(err) == libraryNotLoaded:
		f.Preloaded = false
	default:
		return Facts{}, mapErr(err)
	}
	return f, nil
}

// extCatalogue reads the two extensions' versions from the catalogue, which every role may read.
const extCatalogue = `SELECT extname, extversion FROM pg_extension WHERE extname IN ('` + VectorExt + `', '` + TextSearchExt + `')`

// stateOf is the server's code of an error, "unknown" when the driver answered none.
func stateOf(err error) string {
	pe, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return "unknown"
	}
	return pe.Code
}

// Require is what a start asks of a database: the two extensions installed, and pg_textsearch's library loaded.
// What is missing is capsa's own error, naming what an administrator does. Nothing is installed here.
func Require(ctx context.Context, db *sql.DB) error {
	facts, err := Inspect(ctx, db)
	if err != nil {
		return err
	}
	return facts.Require()
}

// Require refuses a fact a start cannot run with: a missing extension first, in the order of the two, then a
// library not loaded.
func (f Facts) Require() error {
	for _, name := range neededExtensions {
		if _, installed := f.Extensions[name]; !installed {
			return &ExtensionMissingError{Name: name}
		}
	}
	if !f.Preloaded {
		return &LibraryNotLoadedError{}
	}
	return nil
}
