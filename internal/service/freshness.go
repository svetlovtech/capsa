package service

// The freshness of the documents: what share of them stand past their `stale_after` — measured from the rows of
// every database a base of the caller's lives in, as the trends are: the home asked once, every other database
// in turn, one statement a store, and the token's restriction each statement's filter.

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// FreshnessBases is how many bases the answer names: the first by share, the greatest first. A base beyond them
// is counted in the answer's numbers and is not named.
const FreshnessBases = 20

// BaseFreshness is one base as the freshness answers it: its four numbers — the documents, the stale, the
// malformed and the share — under its slug and its title, as the registry keeps them.
type BaseFreshness struct {
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Documents int      `json:"documents"`
	Stale     int      `json:"stale"`
	Malformed int      `json:"malformed"`
	Share     *float64 `json:"share"`
}

// FreshnessView is the answer of the freshness: of the documents the token may read — a Task is not one —, how
// many stand past their stale_after and how many carry one that could not be read; the share of the stale among
// them, four decimals at the most, null when there is no document; and the bases, the first FreshnessBases by
// share, beside the count of every base with a document. One clock stood over every count.
type FreshnessView struct {
	Documents  int             `json:"documents"`
	Stale      int             `json:"stale"`
	Malformed  int             `json:"malformed"`
	Share      *float64        `json:"share"`
	Bases      []BaseFreshness `json:"bases"`
	BasesTotal int             `json:"bases_total"`
}

// Freshness measures the documents the token may read as they stand at now. The home's store is asked once, and
// with the setting of a database a base off it answers whole. With the setting on, every base of the caller's
// that lives in a database of its own is asked there, in turn — a batch of stores held at a time, as the trends
// hold theirs, strict: a database that cannot be opened ends the answer with its error, for a share counted
// without a base is a number nobody can tell. The counts sum by base; the names are the registry's, read in the
// home. A base whose row the registry does not hold is counted and is not named.
func (s *Service) Freshness(ctx context.Context, tok *store.Token, now time.Time) (*FreshnessView, error) {
	if tok == nil {
		return nil, fmt.Errorf("the freshness: %w", ErrForbidden)
	}
	byBase := map[string]store.FreshnessCounts{}
	add := func(rows []store.FreshnessCounts) {
		for _, c := range rows {
			sum := byBase[c.BundleID]
			sum.Documents += c.Documents
			sum.Stale += c.Stale
			sum.Malformed += c.Malformed
			byBase[c.BundleID] = sum
		}
	}
	home, err := s.repo.Freshness(ctx, now, tok.BundleIDs)
	if err != nil {
		return nil, fmt.Errorf("the freshness: %w", err)
	}
	add(home)
	if s.baseStores == nil {
		return s.named(ctx, tok, byBase)
	}
	dbs, err := s.storesOfEveryBase(ctx, tok)
	if err != nil {
		return nil, err
	}
	others := make([]store.BundleDatabase, 0, len(dbs.rows))
	for i := range dbs.rows {
		if dbs.rows[i].Database == "" {
			// A base of the caller's lives in the home: its documents are the home's, counted once.
			continue
		}
		others = append(others, dbs.rows[i])
	}
	for start := 0; start < len(others); start += maxHeldStores {
		batch, err := s.holdTrends(ctx, others[start:min(start+maxHeldStores, len(others))])
		if err != nil {
			return nil, fmt.Errorf("the freshness: %w", err)
		}
		for _, repo := range batch.repos {
			part, err := repo.Freshness(ctx, now, tok.BundleIDs)
			if err != nil {
				batch.release()
				return nil, fmt.Errorf("the freshness: %w", err)
			}
			add(part)
		}
		batch.release()
	}
	return s.named(ctx, tok, byBase)
}

// named is the counts under the registry's names, as the route answers them.
func (s *Service) named(ctx context.Context, tok *store.Token, byBase map[string]store.FreshnessCounts) (*FreshnessView, error) {
	names, err := s.namesOf(ctx, byBase)
	if err != nil {
		return nil, err
	}
	return freshView(byBase, names), nil
}

// namesOf is the registry's names of the bases the count holds — a base by its id, with its slug and its title —,
// read in the home a page at a time until every one of them is named. A base the count never held is not named,
// whatever the registry says of it.
func (s *Service) namesOf(ctx context.Context, byBase map[string]store.FreshnessCounts) (map[string]store.Bundle, error) {
	out := map[string]store.Bundle{}
	for after := ""; len(out) < len(byBase); {
		page, next, err := s.repo.BundlesAfter(ctx, after, databasesPage)
		if err != nil {
			return nil, fmt.Errorf("the registry: %w", err)
		}
		for _, b := range page {
			if _, counted := byBase[b.ID]; counted {
				out[b.ID] = b
			}
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
	return out, nil
}

// freshShare is the stale's share of the documents, four decimals at the most: nil when there is no document — a
// share of nothing is not 0 and not 1.
func freshShare(stale, documents int) *float64 {
	if documents == 0 {
		return nil
	}
	share := math.Round(float64(stale)/float64(documents)*1e4) / 1e4
	return &share
}

// freshView is the counts as the route answers them: the sums over every base, the bases named in the registry —
// the first FreshnessBases by share, the greatest first, by slug among equals —, and the count of every base.
func freshView(byBase map[string]store.FreshnessCounts, names map[string]store.Bundle) *FreshnessView {
	out := &FreshnessView{Bases: []BaseFreshness{}}
	rows := make([]BaseFreshness, 0, len(byBase))
	for id, c := range byBase {
		out.Documents += c.Documents
		out.Stale += c.Stale
		out.Malformed += c.Malformed
		out.BasesTotal++
		b, named := names[id]
		if !named {
			continue
		}
		rows = append(rows, BaseFreshness{Slug: b.Slug, Title: b.Title, Documents: c.Documents, Stale: c.Stale, Malformed: c.Malformed,
			Share: freshShare(c.Stale, c.Documents)})
	}
	slices.SortFunc(rows, func(a, b BaseFreshness) int {
		if *a.Share != *b.Share {
			if *a.Share > *b.Share {
				return -1 // the greatest first
			}
			return 1
		}
		return strings.Compare(a.Slug, b.Slug)
	})
	out.Bases = rows[:min(len(rows), FreshnessBases)]
	out.Share = freshShare(out.Stale, out.Documents)
	return out
}
