package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/svetlovtech/capsa/internal/store"
)

// Error is the server's refusal of a statement, by its code alone. The server's message never travels with it: a
// message can quote a literal of the statement — an input that failed a cast, a value too long, the refused value in
// the detail of a unique violation — and content must reach no door, no log line and no stderr. The driver's error
// is not kept and nothing unwraps to it, so no walk down a chain reaches the message or the detail.
type Error struct {
	// SQLState is the server's five characters of the error, "unknown" when the driver answered none.
	SQLState string
	// Constraint is the name of the index or the constraint that refused the statement, "" when none did.
	Constraint string
}

func (e *Error) Error() string {
	if e.Constraint != "" {
		return "postgres: the server answered SQLSTATE " + e.SQLState + " at " + e.Constraint
	}
	return "postgres: the server answered SQLSTATE " + e.SQLState
}

// uniqueViolation is the SQLSTATE of a unique index refusing a value (23505).
const uniqueViolation = "23505"

// mapErr makes the store's own error of a failed statement; nil stays nil. An error the package made already —
// an *Error, or the unique violation that wraps one — is answered as it is: a second pass would lower the state
// the first pass found to unknown. A call that was cut off answers the context's error itself, so errors.Is still
// knows it. A unique violation is store.UniqueViolationError, naming the index that refused the value.
// Everything else is an Error by its code: the class is what the
// service may tell apart, and the message is dropped here, at the one boundary that saw it.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*Error](err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	out := &Error{SQLState: "unknown"}
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok {
		out.SQLState = pe.Code
		out.Constraint = pe.ConstraintName
		if pe.Code == uniqueViolation {
			return &store.UniqueViolationError{Index: pe.ConstraintName, Err: out}
		}
	}
	return out
}
