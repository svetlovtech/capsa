package service

// The walk over the installation, a pass's and a read's: a pass runs on the home's store first, then on the store of every base
// that has a database; a read that names no base carries the registry's rows and holds their stores a batch at a time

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

// everyBase is the databases a read asks, each once. A read that names a base holds its one store from its first use to
// its last (repos, holds). A read that names no base carries the registry's rows (rows) — a database once, with a base of
// the caller's in it — and holds their stores a batch at a time, never all at once: the registry keeps sixteen open
// and closes the least recently used for a seventeenth, and a read that held every one would hold the pool's
// connections before it asked the first. home says the home's is among the rows: a base of the caller's lives there.
// homeAlone answers the home's store alone, as a read with the setting off always did.
type everyBase struct {
	repos []store.Store
	rows  []store.BundleDatabase
	home  bool
	holds []func()
}

// homeAlone is the databases of a read that asks the home's store alone.
func homeAlone(home store.Store) everyBase {
	return everyBase{repos: []store.Store{home}, home: true}
}

// release lets go of the holds that keep the stores open: the read is over.
func (d *everyBase) release() {
	for _, done := range d.holds {
		done()
	}
}

// databasesPage is how many databases one page of the discovery asks the registry for (BundleDatabases).
const databasesPage = 100

// storesOfEveryBase is the databases of a read that names no base, with the setting on. The registry is read by its
// databases — in the home, a page at a time behind a cursor, and never through the listing, which computes a count
// of every base and refuses past its bound —, and every row, a database with a base of the caller's in it, is kept
// as it came: one database once, whatever bases of the caller's live in it. A base the caller may not read asks for
// none, whatever database it lives in. No store is held here — the read holds them a batch at a time (holdRows). No
// base of the caller's is in the registry: the home's store alone, asked as it always was.
func (s *Service) storesOfEveryBase(ctx context.Context, tok *store.Token) (everyBase, error) {
	rows, err := s.registryDatabases(ctx, tok.BundleIDs)
	if err != nil {
		return everyBase{}, err
	}
	dbs := everyBase{}
	for i := range rows {
		if tok.AllowsBundle(rows[i].Bundle.ID) {
			dbs.rows = append(dbs.rows, rows[i])
			dbs.home = dbs.home || rows[i].Database == ""
		}
	}
	if len(dbs.rows) == 0 {
		return homeAlone(s.repo), nil
	}
	return dbs, nil
}

// holdRows holds the stores of one batch of the registry's rows — eight at most — for a read that names no base:
// each database's store, the home's for a base that lives there, held to the batch's last use; repos and rows answer
// together, a store for the row it was opened for. A database that cannot be opened is left out: the read goes on
// without that base, and the log names it. Another error lets the holds taken go. The read names itself for that line.
func (s *Service) holdRows(ctx context.Context, rows []store.BundleDatabase, read string) (everyBase, error) {
	batch := everyBase{}
	for i := range rows {
		b := &rows[i].Bundle
		repo, done, err := s.holdStore(ctx, b)
		if errors.Is(err, ErrBaseDatabase) {
			s.logger.Warn("capsa: the database of a base cannot be opened, the read over every base goes on without it", "read", read, "base", b.Slug)
			continue
		}
		if err != nil {
			batch.release()
			return everyBase{}, err
		}
		batch.repos = append(batch.repos, repo)
		batch.rows = append(batch.rows, rows[i])
		batch.holds = append(batch.holds, done)
	}
	return batch, nil
}

// WalkSearchStores is how a read that names no base and asks the stores themselves — never through the search —
// reaches the databases the search would ask: the home's alone with the setting off or when no base of the
// caller's is registered, else every database with a base of the caller's in it, the home's among them, each once
// in the registry's order, their stores held a batch at a time as the search holds them. A database that cannot
// be opened is left out, as a read's is. When every database is left out, the home's store answers alone, as the
// search's does and as a read's does when no base of the caller's is registered: run is asked of a store whatever
// comes. An error of run on a database ends the walk with it, after the databases before it were asked. read names
// the caller in the log's line of a database left out.
func (s *Service) WalkSearchStores(ctx context.Context, tok *store.Token, read string, run func(repo store.Store) error) error {
	if s.baseStores == nil {
		return run(s.repo)
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return err
	}
	if len(dbs.rows) == 0 {
		return run(dbs.repos[0])
	}
	asked := false
	for start := 0; start < len(dbs.rows); start += maxHeldStores {
		batch, err := s.holdRows(ctx, dbs.rows[start:min(start+maxHeldStores, len(dbs.rows))], read)
		if err != nil {
			return err
		}
		for _, repo := range batch.repos {
			if err := run(repo); err != nil {
				batch.release()
				return err
			}
			asked = true
		}
		batch.release()
	}
	if !asked {
		return run(s.repo)
	}
	return nil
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

// RefreshSearchStatistics makes the searches' statistics fresh through the store — in the home and in every base's
// database of the registry, one after another, as every pass of a command that changes content —: the two commands
// that change content — `capsa import` and `capsa index` — end with it, and nothing on the server calls it
// (autovacuum is the database's own there). A role that may not run it is store.ErrAnalyzeDenied, in whichever
// database it was refused; a database that cannot be opened is named and left out.
func (s *Service) RefreshSearchStatistics(ctx context.Context) error {
	return wrap("refresh the search statistics", s.walkDatabases(ctx, "refresh_search_statistics", func(ctx context.Context, repo store.Store, _ string) error {
		return repo.RefreshSearchStatistics(ctx)
	}))
}

// DatabaseFailure is a database of the registry a start could not bring to the head: its name and the error of its
// open. Identifiers alone — the opener's error names no address. The server names it in its log and no transport
// hands it on: both fields are out of every JSON shape.
type databaseFailure struct {
	Database string `json:"-"`
	Err      error  `json:"-"`
}

// StartDatabases is the start's walk: every base's database of the registry is brought to the head before the server
// stands, as the home is before it — the sequence of every open, the ledger applied and the index of the vector search
// ensured —, each database once, opened and closed at once, one after another. The registry is read once, in the home;
// with the setting off nothing is asked and nothing fails. A database that could not be opened is answered with its
// error and the walk goes on to the next: the caller names in its log one that is not there, and refuses the start on
// the rest, as the home's own open would.
func (s *Service) StartDatabases(ctx context.Context) (int, []databaseFailure, error) {
	if s.baseStores == nil {
		return 0, nil, nil
	}
	rows, err := s.registryDatabases(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	var (
		opened  int
		failed  []databaseFailure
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
			failed = append(failed, databaseFailure{Database: database, Err: err})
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
