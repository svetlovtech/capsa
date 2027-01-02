package postgres

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	// The driver of every statement: pgx under database/sql, as the tests' server opens a database.
	"github.com/jackc/pgx/v5/stdlib"
)

// driver is pgx registered under database/sql.
const driver = "pgx"

// ErrNotURL: the connection string is not in the URL form (postgres://user:password@host:port/database). The
// keyword form is not read: one form is one thing to check. It is also the door's word for a string the
// driver itself cannot read — the opens answer it at their parse, and the transport check for a string whose
// hosts would need a verified transport — never the driver's error, which quotes the string.
var ErrNotURL = errors.New("is not a connection string in the URL form (postgres://user:password@host:port/database)")

// ErrPasswordInQuery: the connection string carries a password in its query. A password has one place in a
// connection string, the user information, as the keyword form is not read at all: one form is one thing to
// check. capsa quotes an address by its scheme and its host alone, so neither place is ever shown.
var ErrPasswordInQuery = errors.New("carries a password in its query: the password goes into the user information (postgres://user:password@host:port/database)")

// passwordQueries are the query parameters the driver reads a password from: the role's, and the one of the
// client key's. Both are secrets, and a password has one place: the user information.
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

// ErrTransportUnverified: the connection string names a host that needs a verified transport and asks for none.
// A peer that strips the TLS offer reads the role's password and the knowledge in the clear, and sslmode=require
// verifies no one.
var ErrTransportUnverified = errors.New("names a host that is neither a loopback address, a private address nor a single-label name: on such a host the transport must be verified — sslmode=verify-full or verify-ca, with sslrootcert naming the certificate of the root that signed the server's certificate")

// CheckTransport says whether every host the driver would dial for a connection string is reached with a
// transport verified as a public host needs: verify-full or verify-ca answers nil, and so does a host that
// needs none — a loopback or a private address, a single-label name, a socket on this machine. The string is
// read the way the driver reads it, by its own parser and not by Go url's: the query's last sslmode stands
// and ssl=true is its alias for require, the query's host stands over the authority's, and a comma-separated
// authority is a list of hosts, each judged alone. A string CheckURL refuses is not its business: it answers
// nil for a host it cannot read. A string the driver's parser refuses is judged by what its own reading still
// names: hosts that need no verified transport — a loopback address whatever its port and userinfo stand as —
// answer nil, and the door's open refuses the string at its parse as it does for every one the driver cannot
// read; hosts that would need a verified transport answer ErrNotURL, the configuration refusing before
// anything is constructed. Nothing is echoed: one carries a password.
func CheckTransport(dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return nil //nolint:nilerr // a string CheckURL refuses is not this check's business: it answers nil for a host it cannot read
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		if !lenientExempt(u) {
			return ErrNotURL // the driver's own error quotes the string, and one carries a password
		}
		return nil // a host the string's own reading needs no verified transport for: the door's open reports the string's fault
	}
	destinations := append([]*pgconn.FallbackConfig{{
		Host:      cfg.Host,
		Port:      cfg.Port,
		TLSConfig: cfg.TLSConfig,
	}}, cfg.Fallbacks...)
	for _, d := range destinations {
		if network, _ := pgconn.NetworkAddress(d.Host, d.Port); network == "unix" {
			continue
		}
		if transportExempt(d.Host) {
			continue
		}
		if !transportVerified(d.TLSConfig) {
			return ErrTransportUnverified
		}
	}
	return nil
}

// transportExempt says whether a host needs no verified transport: a loopback or a private address, or a
// single-label name, which never leaves the host or the site. The brackets of an IPv6 literal the query's
// host may carry, and the final dot of a root name, are cut before the address is read.
func transportExempt(host string) bool {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || addr.IsPrivate()
	}
	return !strings.Contains(host, ".")
}

// lenientExempt says whether every host a string's own reading names needs no verified transport, asked of a
// string the driver's parser refuses: the query's host stands over the authority's, its last value over the
// ones before it, and a comma separates hosts. A piece naming a socket on this machine is exempt before any
// name is read. The door's open refuses a string the driver cannot read, so a host judged here never dials:
// the answer decides only whether the configuration refuses it first.
func lenientExempt(u *url.URL) bool {
	if query, ok := u.Query()["host"]; ok {
		// A piece of the query's host is the address whole: the driver reads no port beside it, so a bare
		// IPv6 literal stands as it is written.
		for piece := range strings.SplitSeq(query[len(query)-1], ",") {
			if strings.HasPrefix(piece, "/") { // a socket directory: a connection that never leaves the machine
				continue
			}
			if !transportExempt(piece) {
				return false
			}
		}
		return true
	}
	// The authority: a comma separates hosts, and a piece's address is read wherever the lenient reading's
	// port part stops — a loopback authority no matter what its port and userinfo stand as.
	for piece := range strings.SplitSeq(u.Host, ",") {
		if !transportExempt(authorityAddress(piece)) {
			return false
		}
	}
	return true
}

// authorityAddress is the address of a piece of the authority, whose port part a lenient reading stops at
// no digit: a bracketed literal's address stands between its brackets, one of a bare host before its first
// colon.
func authorityAddress(host string) string {
	if strings.HasPrefix(host, "[") {
		if end := strings.IndexByte(host, ']'); end >= 0 {
			return host[1:end]
		}
	}
	address, _, _ := strings.Cut(host, ":")
	return address
}

// transportVerified says whether a TLS configuration the driver built checks the server's certificate: nil
// is no TLS at all; the skip with no callback of its own is require, allow or prefer — encryption without a
// verdict. verify-ca keeps the skip and verifies the chain in VerifyPeerCertificate, verify-full leaves the
// skip off (pgconn v5.13.0, configTLS, read 2026-12-29).
func transportVerified(tc *tls.Config) bool {
	if tc == nil {
		return false
	}
	return !tc.InsecureSkipVerify || tc.VerifyPeerCertificate != nil
}

// maxOpenConns is how many connections a store's pool opens at once: set where the pool is opened, never in a query.
// A statement beyond it waits for one to end, as it would wait for the server to take it. The ceiling is the
// image's max_connections, 100: the pools of one process are the home's and at most sixteen stores of bases, and
// seventeen times four stands at 68 — the rest is a person's psql's and another process's. Measured before it was
// written (the suite's heaviest tests, 2026-12-12): a search and a pass opened three connections at most in a
// store of a base.
const maxOpenConns = 4

// Open opens the database a connection string names, in the URL form. Nothing is sent until a statement is. The
// driver's error is never echoed: it quotes the string, and one carries a password. The pool is bounded
// (maxOpenConns).
func Open(dsn string) (*sql.DB, error) {
	if err := CheckURL(dsn); err != nil {
		return nil, err
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, ErrNotURL
	}
	db.SetMaxOpenConns(maxOpenConns)
	return db, nil
}

// OpenWithNotices is Open with the server's notices read: a pool of it hands each to the store's reader, which
// logs over logger the notice of an index build whose graph no longer fits its memory (logBuildNotice) and keeps
// no other — as a pool opened by Open keeps them all. The string is read by the driver here, at the open — not at
// the first statement — and its error is the same ErrNotURL: the driver's quotes the string, and one carries a
// password.
func OpenWithNotices(dsn string, logger *slog.Logger) (*sql.DB, error) {
	if err := CheckURL(dsn); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, ErrNotURL
	}
	cfg.OnNotice = logBuildNotice(logger)
	db := sql.OpenDB(stdlib.GetConnector(*cfg))
	db.SetMaxOpenConns(maxOpenConns)
	return db, nil
}

// ErrDatabaseName: a database's name is not as capsa writes one — 1 to 63 runes of a-z, 0-9 and _, a letter the
// first: the server's own bound on a name (NAMEDATALEN less its end, PostgreSQL 17), and what a statement may carry
// quoted with no other character to escape.
var errDatabaseName = errors.New("is not a database's name: 1 to 63 runes of a-z, 0-9 and _, a letter the first")

// maxDatabaseName is the longest name a database takes: the server truncates an identifier to NAMEDATALEN - 1.
const maxDatabaseName = 63

// CheckDatabaseName says whether a database may be named in a statement capsa writes: the template's name and the
// name of a base's database (store.DatabaseName), which travels in no parameter.
func checkDatabaseName(name string) error {
	if name == "" || len(name) > maxDatabaseName || name[0] < 'a' || name[0] > 'z' || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return errDatabaseName
	}
	return nil
}

// quoteDatabase is a database's name in a statement, quoted: the name is checked first, and a quote inside one is
// doubled — though the check lets none through.
func quoteDatabase(name string) (string, error) {
	if err := checkDatabaseName(name); err != nil {
		return "", fmt.Errorf("%q %w", name, err)
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`, nil
}

// InDatabase is the connection string of another database on the server a connection string names: the same role,
// host and parameters, with the database in its path. A parameter of the query that names a database goes: the
// driver reads the query after the path, and one left there would stand over the database asked. Nothing is
// echoed: one carries a password.
func InDatabase(dsn, database string) (string, error) {
	if err := checkDatabaseName(database); err != nil {
		return "", fmt.Errorf("the database %w", err)
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", ErrNotURL
	}
	u.Path, u.RawPath = "/"+database, ""
	u.RawQuery = withoutDatabaseQuery(u.RawQuery)
	return u.String(), nil
}

// databaseQueries are the query parameters the driver reads a database's name from — `dbname` is libpq's spelling of
// `database`. They are read after the path's and stand over it (pgx v5.13.0, pgconn/parse_url.go, read 2026-12-12).
var databaseQueries = map[string]bool{"dbname": true, "database": true}

// withoutDatabaseQuery is a URL's query without the parameters that name its database: every other pair as it was
// written.
func withoutDatabaseQuery(query string) string {
	kept := make([]string, 0, strings.Count(query, "&")+1)
	for pair := range strings.SplitSeq(query, "&") {
		if namesDatabase(pair) {
			continue
		}
		kept = append(kept, pair)
	}
	return strings.Join(kept, "&")
}

// namesDatabase says whether a pair of a URL's query names the database: its key as the driver reads one — before
// the first =, percent-decoded, the spaces about it gone.
func namesDatabase(pair string) bool {
	key, _, _ := strings.Cut(pair, "=")
	name, err := url.QueryUnescape(strings.Trim(key, " "))
	return err == nil && databaseQueries[name]
}

// Close releases the store's connections to the database: a process's end.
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
