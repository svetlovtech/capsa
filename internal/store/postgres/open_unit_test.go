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
		assert.ErrorIs(t, err, ErrDatabaseName, "%q is refused", name)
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
	assert.ErrorIs(t, err, ErrDatabaseName)
}
