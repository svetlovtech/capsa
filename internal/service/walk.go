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
	var rows []store.BundleDatabase
	if s.baseStores != nil {
		var err error
		if rows, err = s.registryDatabases(ctx, nil); err != nil {
			return err
		}
	}
	if err := run(ctx, s.repo, ""); err != nil {
		return err
	}
	for i := range rows {
		b := &rows[i].Bundle
		if b.Database == "" {
			continue // the home's: run was there already
		}
		repo, done, err := s.holdStore(ctx, b)
		if errors.Is(err, ErrBaseDatabase) {
			s.logger.Warn("capsa: the database of a base cannot be opened, the pass over every base goes on without it", "pass", pass, "base", b.Slug)
			continue
		}
		if err != nil {
			return err
		}
		err = run(ctx, repo, b.Database)
		done()
		if err != nil {
			return err
		}
	}
	return nil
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
