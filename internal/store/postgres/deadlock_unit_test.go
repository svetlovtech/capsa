package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A race is known by its code, in the driver's error and in the package's own — every statement but the create
// lane's insert answers the second, which keeps the code alone. A deadlock is a race: the statement was the
// victim of a cycle the server broke, and nothing was written.
func TestARaceIsKnownByItsCodeInBothFormsOfTheError(t *testing.T) {
	forms := []struct {
		name string
		make func(code, constraint string) error
	}{
		{"the driver's", func(code, constraint string) error { return &pgconn.PgError{Code: code, ConstraintName: constraint} }},
		{"the package's own", func(code, constraint string) error { return &Error{SQLState: code, Constraint: constraint} }},
	}
	cases := []struct {
		name, code, constraint string
		race                   bool
	}{
		{"a deadlock", deadlockDetected, "", true},
		{"a bundle gone", foreignKeyViolation, "", true},
		{"the key taken", uniqueViolation, "concepts_by_key", true},
		{"another unique index", uniqueViolation, "tokens_by_name", false},
		{"another refusal", "22P02", "", false},
	}
	for _, form := range forms {
		for _, c := range cases {
			t.Run(c.name+", "+form.name, func(t *testing.T) {
				assert.Equal(t, c.race, race(fmt.Errorf("upsert concept: %w", form.make(c.code, c.constraint))))
			})
		}
	}
	// A typed violation unwraps to the package's own error: its index is what tells it apart.
	assert.False(t, race(&store.UniqueViolationError{Index: "tokens_by_name", Err: &Error{SQLState: uniqueViolation, Constraint: "tokens_by_name"}}))
	// What is no server's refusal is no race: a write that moved on says so by its own error.
	assert.False(t, race(nil))
	assert.False(t, race(context.Canceled))
	assert.False(t, race(fmt.Errorf("upsert concept: %w", errWriteAgain)))
	assert.False(t, race(errors.New("upsert concept: the task of the handoff is not there")))
}

// The contract's sentence on the rounds names the deadlock among them: a write answers 40P01 by the round again.
func TestTheContractNamesTheDeadlockAmongTheRounds(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "postgresql.md"))
	require.NoError(t, err)
	contract := strings.Join(strings.Fields(string(raw)), " ")
	for _, says := range []string{
		"is sent again the same way: the server answers 40P01 and nothing of the write stands; after the fourth round the write answers the deadlock.",
		"take their round again under the same bound.",
	} {
		assert.Contains(t, contract, says, "docs/postgresql.md, «The one write»")
	}
}
