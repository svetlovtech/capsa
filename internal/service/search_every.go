package service

// The search's walk over the databases: the stores it asks, and the answers of several made one.

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// searchDatabases is the one filter both legs of a search read through, and the stores the search asks, one after
// another. A token restricted to some bundles searches only those, whether or not the request names a bundle: the
// restriction belongs to the filter — BundleIDs is the token's in every database asked —, never to a branch that
// resolves a bundle name.
func (s *search) searchDatabases(ctx context.Context, tok *store.Token, q *Query) (store.Filter, everyBase, error) {
	filter := filterOf(q, tok)
	if !q.Stale.Valid() {
		return filter, everyBase{}, ErrInvalidStale
	}
	if q.Bundle == "" {
		// With the setting off every base is the home's: the search reads the home's, as it always did.
		if !s.perBase {
			return filter, homeAlone(s.repo), nil
		}
		dbs, err := s.bases.storesOfEveryBase(ctx, tok)
		return filter, dbs, err
	}
	b, err := s.bundles.bundle(ctx, q.Bundle)
	if err != nil {
		return filter, everyBase{}, err
	}
	if err := visible(tok, b); err != nil {
		return filter, everyBase{}, err
	}
	repo, done, err := s.stores.holdStore(ctx, b)
	if err != nil {
		return filter, everyBase{}, err
	}
	filter.BundleID = b.ID
	return filter, everyBase{repos: []store.Store{repo}, holds: []func(){done}}, nil
}

// filterOf is the one filter both legs of a search read through, and the listing a retirement by a filter reads: every
// choosing argument of the query as the store's Filter, the token's restriction among them.
func filterOf(q *Query, tok *store.Token) store.Filter {
	return store.Filter{
		Type: q.Type, Tags: q.Tags, TagsAll: q.TagsAll, IncludeNotCurrent: q.IncludeNotCurrent, BundleIDs: tok.BundleIDs,
		PathPrefix: q.PathPrefix, Stale: q.Stale, CreatedAfter: q.CreatedAfter, CreatedBefore: q.CreatedBefore,
		UpdatedAfter: q.UpdatedAfter, UpdatedBefore: q.UpdatedBefore,
		ExcludePathPrefixes: q.ExcludePathPrefixes, Source: q.Source, GeneratedAfter: q.GeneratedAfter, GeneratedBefore: q.GeneratedBefore,
		Where: q.Where,
	}
}

// everyBaseLister is the databases of a read that names no base, with the setting on: the service's
// storesOfEveryBase. The search asks for that one method.
type everyBaseLister interface {
	storesOfEveryBase(ctx context.Context, tok *store.Token) (everyBase, error)
}

// batchHolder holds the stores of one batch of the registry's rows: the service's holdRows. The search asks for
// that one method.
type batchHolder interface {
	holdRows(ctx context.Context, rows []store.BundleDatabase, read string) (everyBase, error)
}

// storeHolder holds the store of a base to the end of a request: the service's holdStore. The search asks for that
// one method.
type storeHolder interface {
	holdStore(ctx context.Context, b *store.Bundle) (store.Store, func(), error)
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

// searchEvery is the search over the databases asked, one after another — never together: each is a load on one
// server. One database — the home's alone, or a base the request names — answers as it always did. Several: their
// stores are held, asked and let go eight at a time, so no request holds the registry's sixteen; each is asked for
// the candidate width, never the limit, with the one filter, and their answers merge into one state (mergeStates)
// before anything is cut. A database whose search fails ends the search with its error, as one database's does. The
// query's vector is the search's one (queryVector): every database is asked by it, and the provider's failure is
// every database's.
func (s *search) searchEvery(ctx context.Context, dbs *everyBase, text string, filter *store.Filter, q *Query, limit int) (searchState, error) {
	if len(dbs.rows) == 0 {
		st, err := s.searchLeg(ctx, dbs.repos[0], text, filter, q, limit, &queryVector{})
		if err != nil {
			return searchState{}, err
		}
		st.repo = dbs.repos[0]
		return st, nil
	}
	qv := &queryVector{}
	var states []searchState
	var rows []store.BundleDatabase
	for start := 0; start < len(dbs.rows); start += maxHeldStores {
		batch, err := s.batches.holdRows(ctx, dbs.rows[start:min(start+maxHeldStores, len(dbs.rows))], "search")
		if err != nil {
			return searchState{}, err
		}
		for i, repo := range batch.repos {
			other, err := s.searchLeg(ctx, repo, text, filter, q, limit, qv)
			if err != nil {
				batch.release()
				return searchState{}, err
			}
			states = append(states, other)
			rows = append(rows, batch.rows[i])
		}
		batch.release()
	}
	if len(states) == 0 {
		// Every database was left out: the home's store alone answers, as when no base of the caller's is registered.
		home := homeAlone(s.repo)
		return s.searchEvery(ctx, &home, text, filter, q, limit)
	}
	return mergeStates(states, rows)
}

// mergeStates is the answer of several databases as one state. The lists merge by the score of the mode that
// answered — the cosines, the words' figures or the fused shares —, best first, a tie keeping the earlier database's
// hit; they are cut once, after this. BM25's figure is each database's own: the order of the words is honest only
// where their statistics are alike. When one leg failed in a database and not in another the answers are of two
// modes, whose scores compare no better than the legs' do: the union answers by the leg that answered in every
// database, as one database answers by the leg that answered in it. A database that lost its vectors and another its
// words is an error, as both legs failing in one database is. rows is the registry's row of each state's database.
func mergeStates(states []searchState, rows []store.BundleDatabase) (searchState, error) {
	for i := 1; i < len(states); i++ {
		if states[i].mode != states[0].mode {
			return byTheLegThatAnsweredEverywhere(states, rows)
		}
	}
	return union(states[0].mode, states, rows, func(st *searchState) []store.Hit { return st.hits }), nil
}

// byTheLegThatAnsweredEverywhere is mergeStates for answers of two modes: the words' when every database answered
// them — a fused answer carries its word leg — and else the vectors'; the reason of the leg that failed is the
// union's.
func byTheLegThatAnsweredEverywhere(states []searchState, rows []store.BundleDatabase) (searchState, error) {
	words, vectors := true, true
	var lostVector, lostWord string
	for i := range states {
		switch states[i].mode {
		case modeFTS:
			vectors = false
			if lostVector == "" {
				lostVector = states[i].fallback
			}
		case ModeVector:
			words = false
			if lostWord == "" {
				lostWord = states[i].fallback
			}
		}
	}
	switch {
	case words:
		return union(modeFTS, states, rows, func(st *searchState) []store.Hit { return st.words }), nil
	case vectors:
		return union(ModeVector, states, rows, func(st *searchState) []store.Hit { return st.vectors }), nil
	}
	return searchState{}, fmt.Errorf("search over several databases: %s; %s", lostVector, lostWord)
}
