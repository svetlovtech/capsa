package postgres

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The server's message never travels: it can quote a literal of the statement. A statement that fails on a
// literal answers one of the package's own errors, by its SQLSTATE, and the literal is in no form of it — alone,
// wrapped as a method wraps it, printed verbosely.
func TestAServerMessageNeverTravels(t *testing.T) {
	_, db := storeOnItsDatabase(t)
	const literal = "a-literal-nobody-may-see-7f3a"
	_, err := db.ExecContext(t.Context(), `SELECT '`+literal+`::integer`)
	require.Error(t, err)
	require.ErrorContains(t, err, literal, "the driver's own error quotes the literal: it is the one mapped away")

	// The driver's error is a PgError: the mapped one carries its code and nothing of its message.
	var pe *pgconn.PgError
	require.ErrorAs(t, err, &pe)
	mapped := mapErr(err)
	var own *Error
	require.ErrorAs(t, mapped, &own)
	assert.Equal(t, pe.Code, own.SQLState)
	assert.Regexp(t, `^[0-9A-Z]{5}$`, own.SQLState)
	assert.Empty(t, own.Constraint)
	require.ErrorIs(t, mapped, err, "the driver's error stays reachable for errors.Is and errors.As")
	wrapped := fmt.Errorf("list chunks: %w", mapped)
	for name, form := range map[string]string{
		"its own":      mapped.Error(),
		"printed":      fmt.Sprintf("%v %s %+v %q", mapped, mapped, mapped, mapped),
		"wrapped":      wrapped.Error(),
		"wrapped wide": fmt.Sprintf("%+v", wrapped),
	} {
		assert.NotContains(t, form, literal, name)
	}
}
