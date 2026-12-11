package capsa

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// InspectDatabase reads what the database a connection string names is, and changes nothing: no table is made and
// no migration runs. It answers what a start verifies — the server's version, the two extensions with their
// versions, whether pg_textsearch's library is loaded — and what the ledger says against the migrations this
// binary carries. A missing extension is a fact here, as at the store's: `capsa doctor` and `capsa config check`
// refuse it in their own words. A ledger a newer capsa wrote, or an applied migration whose file changed, is the
// door's refusal, reached by its type, and the versions read before it stand in the state. A database that does
// not answer is said as a start says it; no error carries the address, and the caller names the setting.
func InspectDatabase(ctx context.Context, dsn string) (postgres.Facts, postgres.State, error) {
	db, err := postgres.Open(dsn)
	if err != nil {
		return postgres.Facts{}, postgres.State{}, err //nolint:wrapcheck // capsa's own error, in a person's words; the caller names the setting
	}
	defer func() { _ = db.Close() }()
	reach, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	facts, err := postgres.Inspect(reach, db)
	if err != nil {
		return postgres.Facts{}, postgres.State{}, doorWord(err)
	}
	schema, err := postgres.Schema()
	if err != nil {
		return facts, postgres.State{}, fmt.Errorf("the ledger cannot be read against the schema this binary carries: %w", err)
	}
	// The ledger is read in the time the server's answer is: the same bound, set anew.
	reach, cancel = context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	state, err := postgres.ReadState(reach, db, schema)
	return facts, state, doorWord(err)
}
