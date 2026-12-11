package service

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// faultService is a service over the binary's store on PostgreSQL, with its
// database open beside it: a test makes one write fail by a trigger on the
// audit log, the store's own words for a row that cannot be written, and
// reads what stood before and what stood after.
func faultService(t *testing.T) (*Service, store.Store, *sql.DB) {
	t.Helper()
	st, db, _ := teststore.StoreOnDB(t)
	svc := New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	return svc, st, db
}

// refuseAudit makes every write of an audit row fail: a write commits with its
// row or not at all, so every write through the service is refused. The trigger
// is dropped when the test ends.
func refuseAudit(t *testing.T, db *sql.DB) {
	t.Helper()
	refuseAuditWhere(t, db, `true`)
}

// allowAudit takes a refusal back: the writes go through again.
func allowAudit(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `DROP TRIGGER IF EXISTS audit_refuse ON audit_log`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `DROP FUNCTION IF EXISTS audit_refuse()`)
	require.NoError(t, err)
}

// refuseAuditWhen refuses the audit row whose row data satisfies the SQL
// condition over NEW, the row that was to be written: one write fails, the
// rest go through.
func refuseAuditWhen(t *testing.T, db *sql.DB, when string) {
	t.Helper()
	refuseAuditWhere(t, db, when)
}

// refuseReadOf takes the table's reads away for the while. The test's role
// owns the tables of its database, and an owner reads what a revoke cannot
// stop: the table is renamed instead, and every read of it answers that it
// is not there.
func refuseReadOf(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `ALTER TABLE `+table+` RENAME TO `+table+`_away`)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		_, _ = db.ExecContext(ctx, `ALTER TABLE IF EXISTS `+table+`_away RENAME TO `+table)
	})
}

// refuseAuditWhere installs the trigger; when selects over NEW.
func refuseAuditWhere(t *testing.T, db *sql.DB, when string) {
	t.Helper()
	allowAudit(t, db)
	_, err := db.ExecContext(t.Context(), `CREATE FUNCTION audit_refuse() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF `+when+` THEN RAISE EXCEPTION 'the audit row is refused'; END IF; RETURN NEW; END $$`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TRIGGER audit_refuse BEFORE INSERT ON audit_log
		FOR EACH ROW EXECUTE FUNCTION audit_refuse()`)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		_, _ = db.ExecContext(ctx, `DROP TRIGGER IF EXISTS audit_refuse ON audit_log`)
		_, _ = db.ExecContext(ctx, `DROP FUNCTION IF EXISTS audit_refuse()`)
	})
}
