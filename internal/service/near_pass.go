package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// nearKept is how many near edges an answer carries for one concept.
const nearKept = 3

// NearCursors is where the worker's near pass stands: one cursor a database — the home's under "", a base's
// under the name of its database. A page of one database moves no other's.
type NearCursors map[string]string

// NearPass makes the near edges of the concepts that wait for them in the home's database: at most page, the
// first after the key after — one step of the pass on one database. No provider and no model is asked. A
// concept whose chunks do not all carry the configured identity's vector stays waiting. next is the key the
// next step starts after: "" when the page was short, and the pass then starts again from the beginning.
// The error is nil unless the page ended before its end; the edges made by then stand.
func (s *Service) NearPass(ctx context.Context, after string, page int) (made int, next string, err error) {
	return s.nearPassOn(ctx, s.repo, after, page)
}

// nearPassOn is NearPass on the store given: the database the key is read in.
func (s *Service) nearPassOn(ctx context.Context, repo store.Store, after string, page int) (made int, next string, err error) {
	identity := s.chunkIdentity()
	if identity == "" {
		// Without a provider no vector is the configured identity's: nothing can be made.
		return 0, after, nil
	}
	made, next, err = repo.NearPass(ctx, identity, after, page)
	if err != nil {
		return made, next, wrap("near pass", err)
	}
	return made, next, nil
}

// NearPassAll is the pass to its end in every database — the home's first, then every base that has a database,
// one after another (walkDatabases) —, in each page by page until a page is short: what `capsa index` runs once
// the vectors are made, and what it answers is the sum. It answers how many concepts got their edges; on an error
// the pass ended before its end, and what was made stands.
func (s *Service) NearPassAll(ctx context.Context, page int) (int, error) {
	total := 0
	err := s.walkDatabases(ctx, "near", func(ctx context.Context, repo store.Store, _ string) error {
		for after := ""; ; {
			made, next, err := s.nearPassOn(ctx, repo, after, page)
			total += made
			if err != nil || next == "" {
				return err
			}
			after = next
		}
	})
	return total, err
}

// NearPassEvery is the worker's page of the near pass over every database — the home's first, then every base that
// has a database, one after another (walkDatabases) —, one page a database behind its own cursor in cursors, which
// the pass moves as it goes: a page of one database moves no other's. What it answers is the sum. A page that failed
// starts its database again from the beginning — what it skipped waits still — and the next database is asked all
// the same; the errors are answered joined, a base's under the name of its database. A database that cannot be
// opened keeps its cursor and is named in the log. A nil cursors is one of nothing: the page runs and where it
// stands is not kept.
func (s *Service) NearPassEvery(ctx context.Context, cursors NearCursors, page int) (int, error) {
	if cursors == nil {
		cursors = NearCursors{}
	}
	made := 0
	var errs []error
	err := s.walkDatabases(ctx, "near", func(ctx context.Context, repo store.Store, database string) error {
		n, next, err := s.nearPassOn(ctx, repo, cursors[database], page)
		made += n
		if err != nil {
			if database != "" {
				err = fmt.Errorf("%s: %w", database, err)
			}
			errs = append(errs, err)
			next = ""
		}
		cursors[database] = next
		return nil
	})
	return made, errors.Join(append([]error{err}, errs...)...)
}

// NearWaiting is how many concepts wait for the near pass in every database — the worker's, or `capsa index` —,
// one count a database, the home's first, and the sum.
func (s *Service) NearWaiting(ctx context.Context) (int64, error) {
	n, err := sum(ctx, s, "near_waiting", func(ctx context.Context, repo store.Store) (int64, error) {
		return repo.CountNearWaiting(ctx)
	})
	return n, wrap("near waiting", err)
}

// NearEdges is a concept's near edges as memory_get answers them: the nearest
// first, at most three, those the configured identity made. pending is true
// while they are not made yet. Nothing is asked of a provider. The concept is
// one the caller read through the token's restriction: an edge never leaves
// its bundle.
func (s *Service) NearEdges(ctx context.Context, v *ConceptView) (edges []store.NearEdge, pending bool, err error) {
	edges, pending, err = s.storeOfView(v).NearOf(ctx, v.id, s.chunkIdentity(), nearKept)
	if err != nil {
		return nil, false, wrap("near of "+v.Path, err)
	}
	return edges, pending, nil
}
