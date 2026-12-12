package postgres

import (
	"net/url"
	"testing"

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

// A name is quoted for a statement only as capsa writes one.
func TestQuoteDatabase(t *testing.T) {
	q, err := quoteDatabase("b_team_runet_core_da1b528")
	require.NoError(t, err)
	assert.Equal(t, `"b_team_runet_core_da1b528"`, q)
	_, err = quoteDatabase(`b_x"; DROP DATABASE capsa; --`)
	assert.ErrorIs(t, err, ErrDatabaseName)
}
