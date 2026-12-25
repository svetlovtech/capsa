package postgres_test

import (
	"context"
	"errors"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The stand's template is brought to the head of the migrations once a binary, before any test: this package's
// tests stand on internal/testdb's server and cannot import internal/teststore, so they name the store's open
// themselves. Every database a test takes is a copy of the template, and the store's open on a copy applies
// nothing — a test about what the open leaves, or what a migration brings, takes testdb.BarePG's database.
func init() {
	testdb.OnTemplate(func(ctx context.Context, dsn string) error {
		db, err := postgres.Open(dsn)
		if err != nil {
			return err
		}
		s, err := postgres.New(ctx, db)
		if s == nil {
			return errors.Join(err, db.Close())
		}
		return errors.Join(err, s.Close())
	})
}
