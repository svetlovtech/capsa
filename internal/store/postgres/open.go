package postgres

import (
	"context"
	"database/sql"
	"errors"
	"net/url"

	"github.com/jackc/pgx/v5"
	// The driver of every statement: pgx under database/sql, as the tests' server opens a database.
	"github.com/jackc/pgx/v5/stdlib"
)

// driver is pgx registered under database/sql.
const driver = "pgx"

// ErrNotURL: the connection string is not in the URL form (postgres://user:password@host:port/database). The
// keyword form is not read: one form is one thing to check.
var ErrNotURL = errors.New("is not a connection string in the URL form (postgres://user:password@host:port/database)")

// ErrPasswordInQuery: the connection string carries a password in its query. capsa hides the password of a
// URL's userinfo and shows a query as it is, so a password goes into the userinfo alone.
var ErrPasswordInQuery = errors.New("carries a password in its query: capsa hides the password of a URL's userinfo and shows its query as it is, so the password goes into the userinfo (postgres://user:password@host:port/database)")

// passwordQueries are the query parameters the driver reads a password from: the role's, and the one of the
// client key's. Both are secrets, and capsa shows a query as it is.
var passwordQueries = []string{"password", "sslpassword"}

// CheckURL says whether a connection string is in the form capsa opens: the URL form, with no password in its
// query. Nothing is echoed: one carries a password.
func CheckURL(dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return ErrNotURL
	}
	query := u.Query()
	for _, key := range passwordQueries {
		if _, inQuery := query[key]; inQuery {
			return ErrPasswordInQuery
		}
	}
	return nil
}

// Open opens the database a connection string names, in the URL form. Nothing is sent until a statement is. The
// driver's error is never echoed: it quotes the string, and one carries a password.
func Open(dsn string) (*sql.DB, error) {
	if err := CheckURL(dsn); err != nil {
		return nil, err
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, ErrNotURL
	}
	return db, nil
}

// OpenWithNotices is Open with the server's notices read: a pool of it hands each to the store's reader, which
// logs the notice of an index build whose graph no longer fits its memory (logBuildNotice) and keeps no other —
// as a pool opened by Open keeps them all. The string is read by the driver here, at the open — not at the first
// statement — and its error is the same ErrNotURL: the driver's quotes the string, and one carries a password.
func OpenWithNotices(dsn string) (*sql.DB, error) {
	if err := CheckURL(dsn); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, ErrNotURL
	}
	cfg.OnNotice = logBuildNotice
	return sql.OpenDB(stdlib.GetConnector(*cfg)), nil
}

// Close releases the store's connections to the database: a process's end. The statements sent unawaited are not
// waited for.
func (s *Store) Close() error {
	return s.db.Close() //nolint:wrapcheck // the driver's own error; no content and no address is in it
}

// Ping asks the store's database for one answer: the door's own probe, /readyz and a start's wait answer it.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return mapErr(err)
	}
	return nil
}
