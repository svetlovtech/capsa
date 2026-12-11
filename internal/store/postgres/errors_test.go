package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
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
	assert.Nil(t, errors.Unwrap(mapped), "nothing unwraps to the driver's error")
	require.NotErrorIs(t, mapped, err)
	require.False(t, errors.As(mapped, &pe), "the detail of a PgError quotes the refused value: it is not reachable")
	wrapped := fmt.Errorf("list chunks: %w", mapped)
	for name, form := range map[string]string{
		"its own":      mapped.Error(),
		"printed":      fmt.Sprintf("%v %s %+v %q", mapped, mapped, mapped, mapped),
		"wrapped":      wrapped.Error(),
		"wrapped wide": fmt.Sprintf("%+v", wrapped),
	} {
		assert.NotContains(t, form, literal, name)
	}

	// A unique violation keeps the index's name and the code: what tells it apart. The value the server quotes in
	// its detail stays there.
	ctx := t.Context()
	_, err = db.ExecContext(ctx, `CREATE TABLE refused (k text UNIQUE)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO refused (k) VALUES ($1)`, literal)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO refused (k) VALUES ($1)`, literal)
	require.Error(t, err)
	var unique *store.UniqueViolationError
	after := mapErr(err)
	require.ErrorAs(t, after, &unique)
	assert.Equal(t, "refused_k_key", unique.Index)
	// The chain is walked by hand, since that is what it holds: the typed violation, the store's own error, nothing.
	inner := errors.Unwrap(unique)
	var ownViolation *Error
	require.ErrorAs(t, inner, &ownViolation, "the typed violation unwraps to the store's own error alone")
	assert.Nil(t, errors.Unwrap(inner), "and that to nothing")
	assert.False(t, errors.As(after, &pe))
	assert.NotContains(t, fmt.Sprintf("%v %+v", after, after), literal)
}

// A call that was cut off answers the context's error itself: a caller that waits on errors.Is still knows it.
func TestACallThatWasCutOffAnswersTheContextsError(t *testing.T) {
	_, db := storeOnItsDatabase(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := db.ExecContext(ctx, `SELECT pg_sleep(5)`)
	require.ErrorIs(t, err, context.Canceled)
	mapped := mapErr(err)
	assert.Same(t, err, mapped, "the context's error itself, not one of the package's own")
	assert.ErrorIs(t, mapped, context.Canceled)
	var own *Error
	assert.False(t, errors.As(mapped, &own))
}
