package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/svetlovtech/capsa/internal/store"
)

// Error is the server's refusal of a statement, by its code alone. The server's message never travels with it: a
// message can quote a literal of the statement — an input that failed a cast, a value too long — and content must
// reach no door, no log line and no stderr.
type Error struct {
	// SQLState is the server's five characters of the error, "unknown" when the driver answered none.
	SQLState string
	// Constraint is the name of the index or the constraint that refused the statement, "" when none did.
	Constraint string
	// err is the driver's error, kept for errors.Is and errors.As and never printed.
	err error
}

func (e *Error) Error() string {
	if e.Constraint != "" {
		return "postgres: the server answered SQLSTATE " + e.SQLState + " at " + e.Constraint
	}
	return "postgres: the server answered SQLSTATE " + e.SQLState
}

func (e *Error) Unwrap() error { return e.err }

// ErrNotBuilt: the store on PostgreSQL does not answer this method yet.
var ErrNotBuilt = errors.New("the store on PostgreSQL does not answer this method yet")

// notBuilt is every stub's answer: ErrNotBuilt, naming the method asked for.
func notBuilt(method string) error {
	return fmt.Errorf("%s: %w", method, ErrNotBuilt)
}

// uniqueViolation is the SQLSTATE of a unique index refusing a value (23505).
const uniqueViolation = "23505"

// pgError is the driver's answer for a server's error. Its message is never read.
type pgError interface {
	SQLState() string
}

// mapErr makes the store's own error of a failed statement; nil stays nil. A call that was cut off answers the
// context's error. A unique violation is store.UniqueViolationError, naming the index that refused the value, as
// on HelixDB. Everything else is an Error by its code: the class is what the service may tell apart, and the
// message is dropped here, at the one boundary that saw it.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	out := &Error{SQLState: "unknown", err: err}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		out.SQLState = pe.Code
		out.Constraint = pe.ConstraintName
		if pe.Code == uniqueViolation {
			return &store.UniqueViolationError{Index: pe.ConstraintName, Err: out}
		}
	}
	return out
}
