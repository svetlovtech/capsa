// Package teststore gives a test the binary's store on an empty PostgreSQL database of its own.
//
// It stands beside internal/testdb because internal/store/postgres's own tests use testdb's server,
// and a factory here would close a cycle through it.
package teststore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The stand's template is brought to the head of the migrations once a test binary, before any test: this package
// can open the store on it, and internal/testdb cannot — the store's own tests stand on that package. Every
// database a test takes is a copy of the template, and the store's open on a copy applies nothing.
func init() {
	testdb.OnTemplate(bringTemplate)
}

// bringTemplate stands the template as the product stands its own: the store opened on it once, which applies the
// ledger, and closed before a copy is made of it — the server refuses one from a template a session holds.
func bringTemplate(ctx context.Context, dsn string) error {
	db, err := postgres.Open(dsn)
	if err != nil {
		return fmt.Errorf("teststore: the template's address: %w", err)
	}
	s, err := postgres.New(ctx, db)
	if s == nil {
		return errors.Join(err, db.Close())
	}
	return errors.Join(err, s.Close())
}

// Store gives the test the binary's store on an empty PostgreSQL database of its own: the ledger applied and
// the two extensions in it, both carried by the stand's template the database is a copy of. The database is
// dropped when the test ends.
func Store(tb testing.TB) store.Store {
	tb.Helper()
	s, _, _ := StoreOnDB(tb)
	return s
}

// StoreOnDSN is Store on the database a connection string names: what a start of capsa opens on that
// address, for a test that points the CLI's configuration at one database and reads it here.
func StoreOnDSN(tb testing.TB, dsn string) store.Store {
	tb.Helper()
	db, err := postgres.Open(dsn)
	if err != nil {
		tb.Fatalf("teststore: the address: %v", err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	s, err := postgres.New(tb.Context(), db)
	if err != nil {
		tb.Fatalf("teststore: the store on PostgreSQL: %v", err)
	}
	return s
}

// StoreDim is Store at a width of the test's: the vector index of the store is built there, as a start builds it
// at the provider's.
func StoreDim(tb testing.TB, dim uint) store.Store {
	tb.Helper()
	s, _, _ := StoreOnDB(tb, dim)
	return s
}

// StoreOnDB is Store, with the database it serves open beside it and the connection string that reaches
// it: for a test that seeds or reads the schema the store's own statements work on, or that opens the
// door the configuration opens. The width is the test's; zero builds none — and a width of the test's own
// replaces the index of the vector search with one at it, as a start does when the model was switched.
func StoreOnDB(tb testing.TB, dim ...uint) (store.Store, *sql.DB, string) {
	tb.Helper()
	p := testdb.NewPG(tb)
	db := p.DB(tb)
	var (
		s   store.Store
		err error
	)
	if len(dim) > 0 && dim[0] != 0 {
		s, err = postgres.NewDim(tb.Context(), db, dim[0])
	} else {
		s, err = postgres.New(tb.Context(), db)
	}
	if err != nil {
		tb.Fatalf("teststore: the store on PostgreSQL: %v", err)
	}
	return s, db, p.URL
}
