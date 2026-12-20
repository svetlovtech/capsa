package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// HitRead is a hit's counters as the console shows them, and no more: how many times the document was opened, how
// many times a search's answer showed it — by both legs — and use, a direct read weighed like one first place
// (readsOf). The stamps and the rank weight stay on the concept's route.
type HitRead struct {
	Opened int64   `json:"opened"`
	Shown  int64   `json:"shown"`
	Use    float64 `json:"use"`
}

// hitReadOf is a concept's row of reads as a hit carries it.
func hitReadOf(r store.Reads) HitRead {
	return HitRead{Opened: r.Opened, Shown: r.ShownVector + r.ShownWord, Use: readsOf(r).Use}
}

// HitReads is the reads of a search's hits, read after the search: one entry a hit of res — its concept's counters
// (HitRead) and nil where no row stands, a successful read: a concept never read or one gone since the search
// answered. Nothing is written: the shows were the search's own. The token's bundle restriction holds as on every
// read — a hit of a bundle the token may not read answers no row, never an error — and the hits of one bundle are
// one statement of its database, whatever their number.
//
// A read that could not be made is an error, and no hit carries its reads: a bundle gone, a database that cannot be
// opened or a statement that fails is one log line of how many — a count, never a text. The caller says the
// counters are unavailable and keeps the search: «never opened» is said of a successful read alone.
func (s *Service) HitReads(ctx context.Context, tok *store.Token, res *Result) ([]*HitRead, error) {
	out := make([]*HitRead, len(res.Hits))
	// The hits of one bundle, by the bundle's slug and in the answer's order; the slugs in the order they came.
	at := make(map[string][]int, 1)
	var slugs []string
	for i := range res.Hits {
		slug := res.Hits[i].Bundle
		if _, seen := at[slug]; !seen {
			slugs = append(slugs, slug)
		}
		at[slug] = append(at[slug], i)
	}
	for _, slug := range slugs {
		b, err := s.bundle(ctx, slug)
		if err != nil {
			s.logger.Warn("capsa: a hit's reads not answered", "lost", len(at[slug]), "error", err)
			return nil, fmt.Errorf("hit reads: %w", err)
		}
		if visible(tok, b) != nil {
			continue
		}
		repo, err := s.storeOf(ctx, b)
		if err != nil {
			s.logger.Warn("capsa: a hit's reads not answered", "lost", len(at[slug]), "error", err)
			return nil, fmt.Errorf("hit reads: %w", err)
		}
		paths := make([]string, 0, len(at[slug]))
		for _, i := range at[slug] {
			paths = append(paths, res.Hits[i].Path)
		}
		rows, err := repo.PathReads(ctx, b.ID, paths)
		if err != nil {
			s.logger.Warn("capsa: a hit's reads not answered", "lost", len(paths), "error", err)
			return nil, fmt.Errorf("hit reads: %w", err)
		}
		for _, i := range at[slug] {
			if r, ok := rows[res.Hits[i].Path]; ok {
				reads := hitReadOf(r)
				out[i] = &reads
			}
		}
	}
	return out, nil
}
