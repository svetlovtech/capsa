package postgres

import (
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Another database on the server a connection string names is the same string with the database in its path: the
// role, the password and every parameter as they were. The name is checked first, for it travels in no parameter.
func TestInDatabase(t *testing.T) {
	dsn := "postgres://capsa:p%40ss@127.0.0.1:5432/capsa?sslmode=disable&application_name=capsa"
	other, err := InDatabase(dsn, "b_team_runet_core_da1b528")
	require.NoError(t, err)
	assert.Equal(t, "postgres://capsa:p%40ss@127.0.0.1:5432/b_team_runet_core_da1b528?sslmode=disable&application_name=capsa", other)
	u, err := url.Parse(other)
	require.NoError(t, err)
	password, set := u.User.Password()
	assert.True(t, set)
	assert.Equal(t, "p@ss", password, "the password travels as it was written")

	for _, name := range []string{"capsa_template", "b__da1b528"} {
		_, err := InDatabase(dsn, name)
		assert.NoError(t, err, name)
	}
	for _, name := range []string{"", "Capsa", "b-x", "b_x; DROP DATABASE y", "1abc", "capsa.db", string(make([]byte, 64))} {
		_, err := InDatabase(dsn, name)
		assert.ErrorIs(t, err, errDatabaseName, "%q is refused", name)
		assert.NotContains(t, err.Error(), "p%40ss", "the address is never echoed")
	}
	_, err = InDatabase("u:p@127.0.0.1:5432/capsa", "b_x")
	assert.ErrorIs(t, err, ErrNotURL)
}

// The driver reads a `dbname` or `database` of the query after the path: left in, it names the database over the one
// asked, and the home would be opened for every base. Both go as they are spelled, and the other parameters stand as
// they were written.
func TestInDatabaseTakesTheQuerysDatabaseOut(t *testing.T) {
	// The pair that names the database: the driver's own reading of the string says which it opens.
	for _, query := range []string{
		"dbname=home", "database=home", "dbname=", "db%6Eame=home", "dbname=other&dbname=home", " dbname =home",
		"dbname=home&database=other", "dbname=%68ome",
	} {
		other, err := InDatabase("postgres://capsa@127.0.0.1:5432/home?"+query, "b_x")
		require.NoError(t, err, query)
		cfg, err := pgx.ParseConfig(other)
		require.NoError(t, err, query)
		assert.Equal(t, "b_x", cfg.Database, "the query %q", query)
		assert.Equal(t, "postgres://capsa@127.0.0.1:5432/b_x", other, "the query %q", query)
	}

	// Every other pair stands as it was written, in its order and its spelling.
	for _, tc := range []struct{ query, kept string }{
		{"sslmode=disable&dbname=home&application_name=capsa", "sslmode=disable&application_name=capsa"},
		{"dbname=home&sslmode=require&database=home&options=-c%20search_path%3Dx", "sslmode=require&options=-c%20search_path%3Dx"},
		{"search_path=a%20b&dbname=home", "search_path=a%20b"},
		{"sslmode=disable", "sslmode=disable"},
	} {
		other, err := InDatabase("postgres://capsa@127.0.0.1:5432/home?"+tc.query, "b_x")
		require.NoError(t, err, tc.query)
		assert.Equal(t, "postgres://capsa@127.0.0.1:5432/b_x?"+tc.kept, other, "the query %q", tc.query)
	}

	// A name that only begins like the parameter's is not it.
	other, err := InDatabase("postgres://capsa@127.0.0.1:5432/home?dbnames=home&mydatabase=x", "b_x")
	require.NoError(t, err)
	assert.Equal(t, "postgres://capsa@127.0.0.1:5432/b_x?dbnames=home&mydatabase=x", other)
}

// A name is quoted for a statement only as capsa writes one.
func TestQuoteDatabase(t *testing.T) {
	q, err := quoteDatabase("b_team_runet_core_da1b528")
	require.NoError(t, err)
	assert.Equal(t, `"b_team_runet_core_da1b528"`, q)
	_, err = quoteDatabase(`b_x"; DROP DATABASE capsa; --`)
	assert.ErrorIs(t, err, errDatabaseName)
}

// The transport a connection string asks is verified where the host needs it: on a loopback or a private
// address and on a single-label name the driver's own negotiation stands, on every other host the string
// carries sslmode=verify-full or verify-ca. A string CheckURL refuses is not the check's business.
func TestCheckTransport(t *testing.T) {
	// The driver reads the settings the process's PG* variables stand under the string's, and takes a passfile
	// and TLS material from the home — a root certificate there turns require into verification: the table's
	// verdicts are the string's alone, in a home of no files.
	for _, name := range []string{
		"PGHOST", "PGPORT", "PGDATABASE", "PGSSLMODE", "PGSSLROOTCERT", "PGSSLCERT", "PGSSLKEY",
		"PGSSLNEGOTIATION", "PGSSLSNI", "PGPASSFILE", "PGSERVICE", "PGSERVICEFILE",
	} {
		t.Setenv(name, "")
	}
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(name, t.TempDir())
	}
	tests := []struct {
		name string
		dsn  string
		want error
	}{
		{"verify-full on a public name", "postgres://capsa@db.example.com:5432/capsa?sslmode=verify-full", nil},
		{"verify-ca on a public name", "postgres://capsa@db.example.com:5432/capsa?sslmode=verify-ca", nil},
		{"disable on a public name", "postgres://capsa@db.example.com:5432/capsa?sslmode=disable", ErrTransportUnverified},
		{"require on a public name", "postgres://capsa@db.example.com:5432/capsa?sslmode=require", ErrTransportUnverified},
		{"no sslmode on a public name", "postgres://capsa@db.example.com:5432/capsa", ErrTransportUnverified},
		{"a public name with a final dot", "postgres://capsa@db.example.com.:5432/capsa?sslmode=disable", ErrTransportUnverified},
		{"loopback", "postgres://capsa@127.0.0.1:5432/capsa?sslmode=disable", nil},
		{"loopback of the other family", "postgres://capsa@[::1]:5432/capsa?sslmode=disable", nil},
		{"a loopback read through its mapped form", "postgres://capsa@[::ffff:127.0.0.1]:5432/capsa?sslmode=disable", nil},
		{"a private address", "postgres://capsa@10.0.0.5:5432/capsa?sslmode=disable", nil},
		{"a private address of the site", "postgres://capsa@192.168.1.2:5432/capsa?sslmode=disable", nil},
		{"a private address of the other family", "postgres://capsa@[fd00::1]:5432/capsa?sslmode=disable", nil},
		{"a single-label name", "postgres://capsa@db:5432/capsa?sslmode=disable", nil},
		{"the service's name", "postgres://capsa@postgres:5432/capsa?sslmode=disable", nil},
		{"a socket authority", "postgres:///capsa?sslmode=disable", nil},
		{"a string that is not a URL", "capsa:5432/capsa", nil},
		{"a string the driver itself refuses", "postgres://capsa@db.example.com:70000/capsa?sslmode=require", ErrNotURL},
		// The driver's reading of the query stands over Go url's: the last sslmode of the query is the one
		// it dials, ssl=true is its URI alias for require, and the query's host names the host it dials
		// over the authority's.
		{"the last sslmode of the query stands", "postgres://capsa@db.example.com:5432/capsa?sslmode=verify-full&sslmode=disable", ErrTransportUnverified},
		{"ssl=true after sslmode is the alias of require", "postgres://capsa@db.example.com:5432/capsa?sslmode=verify-full&ssl=true", ErrTransportUnverified},
		{"ssl=true alone is the alias of require", "postgres://capsa@db.example.com:5432/capsa?ssl=true", ErrTransportUnverified},
		{"ssl=true before sslmode is no alias", "postgres://capsa@db.example.com:5432/capsa?ssl=true&sslmode=verify-full", nil},
		{"the query's host stands over a loopback authority", "postgres://capsa@127.0.0.1:5432/capsa?host=db.example.com&sslmode=disable", ErrTransportUnverified},
		{"the query's host stands over an empty authority", "postgres://capsa@/capsa?host=db.example.com&sslmode=disable", ErrTransportUnverified},
		// A comma-separated authority is a list of hosts, each judged alone: a list of exempt hosts needs no
		// verified transport, one public host in it does.
		{"a list of loopback hosts", "postgres://capsa@127.0.0.1,127.0.0.2/capsa?sslmode=disable", nil},
		{"a public host in the list", "postgres://capsa@127.0.0.1,db.example.com/capsa?sslmode=disable", ErrTransportUnverified},
		{"a public host in the list, verified", "postgres://capsa@127.0.0.1,db.example.com/capsa?sslmode=verify-ca", nil},
		// A string the driver's parser refuses is judged by what its own reading still names: a loopback
		// address is read out of an authority whatever its port and userinfo stand as, and a host that would
		// need a verified transport is refused as unreadable — the door's open reports the string at its parse.
		// The first shape is the one a test stand of a loopback database builds by hand: a port field that is
		// the address again.
		{"a loopback address, its port field the address again", "postgres://u:secret@127.0.0.1:127.0.0.1:5432/notes", nil},
		{"a loopback address with a port out of the range", "postgres://u:secret@127.0.0.1:70000/notes?sslmode=disable", nil},
		{"a single-label name with a port out of the range", "postgres://capsa@db:70000/capsa?sslmode=disable", nil},
		{"a public name, its port field the address again", "postgres://capsa@db.example.com:127.0.0.1:5432/capsa?sslmode=require", ErrNotURL},
		{"the query's host stands in a string the driver refuses", "postgres://capsa@127.0.0.1:127.0.0.1:5432/capsa?host=db.example.com&sslmode=disable", ErrNotURL},
		// The fallback reads the query's host the way the driver does: its last value alone, each piece whole
		// — a bare IPv6 literal is the address, no port is read beside it — and a piece naming a socket on
		// this machine is exempt before any name is read.
		{"the query's last host stands in a string the driver refuses", "postgres://capsa@db:70000/capsa?host=db.example.com&host=127.0.0.1&sslmode=disable", nil},
		{"a socket directory as the query's host", "postgres:///capsa?host=/tmp/postgres.sock&port=70000&sslmode=disable", nil},
		{"a bare IPv6 literal as the query's host", "postgres://capsa@db:70000/capsa?host=2001:4860:4860::8888&sslmode=disable", ErrNotURL},
		{"a bracketed IPv6 literal as the query's host", "postgres://capsa@db:70000/capsa?host=[2001:4860:4860::8888]&sslmode=disable", ErrNotURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckTransport(tt.dsn)
			if tt.want == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tt.want)
				if err != nil {
					assert.NotContains(t, err.Error(), tt.dsn, "the address is never echoed: one carries a password")
				}
			}
		})
	}
}
