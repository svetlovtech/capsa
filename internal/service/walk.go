package service

// The walk a pass runs over the installation: the home's store first, then the store of every base that has a database

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// registryDatabases reads the registry once, in the home: a row a database that has a base of the caller's — the
// home's among them, the first when a base lives there —, by its databases and never through the listing, which
// computes a count of every base and refuses past its bound. bundleIDs is the caller's restriction, and none named is
// every base's. With no row the answer is empty and no error.
func (s *Service) registryDatabases(ctx context.Context, bundleIDs []string) ([]store.BundleDatabase, error) {
	var rows []store.BundleDatabase
	for after := ""; ; {
		page, next, err := s.repo.BundleDatabases(ctx, bundleIDs, after, databasesPage)
		if err != nil {
			return nil, fmt.Errorf("the registry by its databases: %w", err)
		}
		rows = append(rows, page...)
		if next == "" {
			return rows, nil
		}
		after = next
	}
}

// walkDatabases is how a pass runs over the installation: run on the home's store, then on the store of every base that
// has a database — one after another, never together, each database once in the registry's order. The registry is read
// once, in the home. A store of a base is held while the pass runs on it (holdStore) and let go after: a walk over more
// bases than the registry keeps leaves each to the registry's bound and the idle pass, and closes nothing by hand. A
// database that cannot be opened is named in the log — identifiers alone — and the walk goes on without it. An error of
// the pass on a database ends the walk with it: what the passes before it did stands, and the caller answers it. With
// the setting off the home's store alone is asked and the registry is not read: a pass runs as it always did.
//
// run gets the store and the name of its database — "" the home's.
func (s *Service) walkDatabases(ctx context.Context, pass string, run func(ctx context.Context, repo store.Store, database string) error) error {
	return s.walkRegistry(ctx, pass, func(ctx context.Context, repo store.Store, row store.BundleDatabase) error {
		return run(ctx, repo, row.Database)
	})
}

// walkRegistry is walkDatabases with the registry's row handed to the pass beside the store — the base's slug and
// its database — where a pass names the base in its answer. The home's row is the zero value.
func (s *Service) walkRegistry(ctx context.Context, pass string, run func(ctx context.Context, repo store.Store, row store.BundleDatabase) error) error {
	return s.walk(ctx, pass, false, run)
}

// walkDatabasesAnswering is walkDatabases for a door that answers one caller at once — the webhook's: a
// database of a base that cannot be opened ends the walk with ErrBaseDatabase after what the databases before
// it did, and the door answers 503 — the provider's next notification asks again. A pass goes on without the
// base (walkDatabases); a door must not say yes to a wake that did not stand.
func (s *Service) walkDatabasesAnswering(ctx context.Context, pass string, run func(ctx context.Context, repo store.Store, database string) error) error {
	return s.walk(ctx, pass, true, func(ctx context.Context, repo store.Store, row store.BundleDatabase) error {
		return run(ctx, repo, row.Database)
	})
}

// walk is the walk itself: closedEnds says a database that cannot be opened ends it, instead of being skipped.
func (s *Service) walk(ctx context.Context, pass string, closedEnds bool, run func(ctx context.Context, repo store.Store, row store.BundleDatabase) error) error {
	var rows []store.BundleDatabase
	if s.baseStores != nil {
		var err error
		if rows, err = s.registryDatabases(ctx, nil); err != nil {
			return err
		}
	}
	if err := run(ctx, s.repo, store.BundleDatabase{}); err != nil {
		return err
	}
	for i := range rows {
		b := &rows[i].Bundle
		if b.Database == "" {
			continue // the home's: run was there already
		}
		repo, done, err := s.holdStore(ctx, b)
		if errors.Is(err, ErrBaseDatabase) && !closedEnds {
			s.logger.Warn("capsa: the database of a base cannot be opened, the pass over every base goes on without it", "pass", pass, "base", b.Slug)
			continue
		}
		if err != nil {
			return err
		}
		err = run(ctx, repo, rows[i])
		done()
		if err != nil {
			return err
		}
	}
	return nil
}

// DatabaseFailure is a database of the registry a start could not bring to the head: its name and the error of its
// open. Identifiers alone — the opener's error names no address. The server names it in its log and no transport
// hands it on: both fields are out of every JSON shape.
type DatabaseFailure struct {
	Database string `json:"-"`
	Err      error  `json:"-"`
}

// StartDatabases is the start's walk: every base's database of the registry is brought to the head before the server
// stands, as the home is before it — the sequence of every open, the ledger applied and the index of the vector search
// ensured —, each database once, opened and closed at once, one after another. The registry is read once, in the home;
// with the setting off nothing is asked and nothing fails. A database that could not be opened is answered with its
// error and the walk goes on to the next: the caller names in its log one that is not there, and refuses the start on
// the rest, as the home's own open would.
func (s *Service) StartDatabases(ctx context.Context) (int, []DatabaseFailure, error) {
	if s.baseStores == nil {
		return 0, nil, nil
	}
	rows, err := s.registryDatabases(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	var (
		opened  int
		failed  []DatabaseFailure
		visited = map[string]bool{}
	)
	for i := range rows {
		database := rows[i].Bundle.Database
		if database == "" || visited[database] {
			continue // the home's, brought to the head by the door; or asked already
		}
		visited[database] = true
		st, err := s.cfg.OpenDatabase(ctx, database)
		if err == nil {
			err = st.Close()
		}
		if err != nil {
			failed = append(failed, DatabaseFailure{Database: database, Err: err})
			continue
		}
		opened++
	}
	return opened, failed, nil
}

// sum is a count read through the walk: one statement a database, the home's first, and what it answers is the sum.
// A database that cannot be opened adds nothing.
func sum[T ~int | ~int64](ctx context.Context, s *Service, count string, read func(ctx context.Context, repo store.Store) (T, error)) (T, error) {
	var n T
	err := s.walkDatabases(ctx, count, func(ctx context.Context, repo store.Store, _ string) error {
		m, err := read(ctx, repo)
		n += m
		return err
	})
	return n, err
}
