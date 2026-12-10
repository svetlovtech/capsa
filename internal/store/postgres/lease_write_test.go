package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The lease rules of a changed write, on the server's clock. AnyLeaseRefuses is the rule of a writer with no token
// of its own (an import): a live lease refuses it, whoever holds it. ExceptLeaseOf is refused by another token's
// lease, ran out or not, and never by the holder's. The leases are made by statements: the tasks' methods are another
// family's.
func TestAChangedWriteIsRefusedByALiveLease(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)

	task := func(path string) int64 {
		c := &store.Concept{BundleID: b.ID, Path: path, Type: okf.TaskType, Status: okf.TaskOpen, Content: path, ContentHash: path}
		res, err := s.UpsertConceptIn(ctx, c, b, "cli", store.WriteOptions{Imported: true})
		require.NoError(t, err)
		return res.ID
	}
	held, ranOut, mine := task("tasks/held"), task("tasks/ran-out"), task("tasks/mine")
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_token = 'holder-token', lease_until = now() + interval '60 seconds'
		WHERE id = ANY($1::bigint[])`, []int64{held, ranOut, mine})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_until = now() - interval '1 second' WHERE id = $1`, ranOut)
	require.NoError(t, err)

	for _, tc := range []struct {
		name    string
		path    string
		id      int64
		option  store.WriteOptions
		refused bool
	}{
		{name: "no token of its own: a live lease refuses", path: "tasks/held", id: held, option: store.WriteOptions{AnyLeaseRefuses: true}, refused: true},
		{name: "no token of its own: a lease that ran out lets it through", path: "tasks/ran-out", id: ranOut, option: store.WriteOptions{AnyLeaseRefuses: true}},
		{name: "another token's lease refuses", path: "tasks/held", id: held, option: store.WriteOptions{ExceptLeaseOf: "importer"}, refused: true},
		{name: "another token's lease that ran out refuses still", path: "tasks/ran-out", id: ranOut, option: store.WriteOptions{ExceptLeaseOf: "importer"}, refused: true},
		{name: "the holder's own lease lets it through", path: "tasks/mine", id: mine, option: store.WriteOptions{ExceptLeaseOf: "holder-token"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, stood int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&before))
			require.NoError(t, db.QueryRowContext(ctx, `SELECT version FROM concepts WHERE id = $1`, tc.id).Scan(&stood))
			// Every write carries a content of its own: an unchanged write takes no lane and no lease judges it.
			c := &store.Concept{BundleID: b.ID, Path: tc.path, Type: okf.TaskType, Status: okf.TaskOpen, Content: tc.name, ContentHash: tc.name}
			o := tc.option
			o.Imported = true
			o.Audit = &store.AuditRow{Actor: "importer", Action: "concept.write"}
			_, err := s.UpsertConceptIn(ctx, c, b, "importer", o)
			var version int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT version FROM concepts WHERE id = $1`, tc.id).Scan(&version))
			var after int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&after))
			if !tc.refused {
				require.NoError(t, err)
				assert.Equal(t, stood+1, version)
				assert.Equal(t, before+1, after, "its row")
				return
			}
			require.ErrorIs(t, err, store.ErrLeaseHeld)
			assert.Equal(t, stood, version, "a refused write writes nothing")
			assert.Equal(t, before, after, "and no row")
		})
	}
}
