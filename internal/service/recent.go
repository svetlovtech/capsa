package service

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The documents first written over the last days: what the console's Home counts under its open work.

// RecentBundle is the documents of the window in one bundle: its slug and their number.
type RecentBundle struct {
	Bundle   string `json:"bundle"`
	Concepts int    `json:"concepts"`
}

// RecentOne is one of the newest documents of the window: the bundle, the path, the title and the day it was
// first written. Its body is never read.
type RecentOne struct {
	Bundle    string    `json:"bundle"`
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
}

// RecentView is the answer of the recent documents: the window in days, the concepts first written in it over
// every base the caller may read, their count by bundle — the largest first — and the newest of them, the newest
// first. A row carries a title, a path and a day, never a body.
type RecentView struct {
	Days     int            `json:"days"`
	Concepts int            `json:"concepts"`
	ByBundle []RecentBundle `json:"by_bundle"`
	Newest   []RecentOne    `json:"newest"`
}

// Recent is the documents first written over the last days (0: the default; 1 to 31, as the misses bound theirs).
// With the setting of a database a base off, the home's store alone answers, as it always did; with it on, the
// registry is read by its databases and every database is asked in turn — a batch of stores held at a time
// (holdRows), never together —, and the counts and the lists merge. The token's restriction is each statement's
// filter. A Task is not a document and a concept in the trash is not counted. A read that fails ends the answer
// with its error, as one database's does.
func (s *Service) Recent(ctx context.Context, tok *store.Token, days int) (*RecentView, error) {
	days, err := missesDays(days)
	if err != nil {
		return nil, err
	}
	// One instant bounds the window: the day asked, back from now.
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	out := &RecentView{Days: days, ByBundle: []RecentBundle{}, Newest: []RecentOne{}}
	ask := func(repo store.Store) error {
		part, err := repo.RecentConcepts(ctx, since, tok.BundleIDs, store.RecentLimit)
		if err != nil {
			return fmt.Errorf("the recent documents: %w", err)
		}
		out.add(part)
		return nil
	}
	if s.baseStores == nil {
		if err := ask(s.repo); err != nil {
			return nil, err
		}
		out.order()
		return out, nil
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return nil, err
	}
	if len(dbs.rows) == 0 {
		if err := ask(s.repo); err != nil {
			return nil, err
		}
		out.order()
		return out, nil
	}
	for start := 0; start < len(dbs.rows); start += maxHeldStores {
		batch, err := s.holdRows(ctx, dbs.rows[start:min(start+maxHeldStores, len(dbs.rows))], "recent")
		if err != nil {
			return nil, err
		}
		for _, repo := range batch.repos {
			if err := ask(repo); err != nil {
				batch.release()
				return nil, err
			}
		}
		batch.release()
	}
	out.order()
	return out, nil
}

// add folds one database's answer into the view.
func (v *RecentView) add(part *store.RecentConcepts) {
	for _, c := range part.ByBundle {
		i := slices.IndexFunc(v.ByBundle, func(b RecentBundle) bool { return b.Bundle == c.Bundle })
		if i < 0 {
			v.ByBundle = append(v.ByBundle, RecentBundle{Bundle: c.Bundle, Concepts: c.Concepts})
		} else {
			v.ByBundle[i].Concepts += c.Concepts
		}
		v.Concepts += c.Concepts
	}
	for _, n := range part.Newest {
		v.Newest = append(v.Newest, RecentOne{Bundle: n.Bundle, Path: n.Path, Title: n.Title, CreatedAt: n.CreatedAt})
	}
}

// order is the view made one over several databases: the bundles by their count, the largest first, a tie
// keeping the first database's order; the newest by their time, the newest first, cut to the store's limit.
func (v *RecentView) order() {
	slices.SortStableFunc(v.ByBundle, func(a, b RecentBundle) int { return b.Concepts - a.Concepts })
	slices.SortStableFunc(v.Newest, func(a, b RecentOne) int { return b.CreatedAt.Compare(a.CreatedAt) })
	if len(v.Newest) > store.RecentLimit {
		v.Newest = v.Newest[:store.RecentLimit]
	}
}
