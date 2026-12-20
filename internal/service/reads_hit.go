package service

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// HitReads is the reads of a search's hits, read after the search: one entry a hit of res — its concept's reads as the
// concept's route answers them (readsOf), and nil where no row stands: a concept never read, one gone since the
// search answered, or a hit of a bundle the token may not read. Nothing is written: the shows were the search's own.
// The token's bundle restriction holds as on every read — a hit outside it answers no row, never an error — and a
// bundle gone, a database that cannot be opened or a read that fails leaves its hits without their reads and is one
// log line of how many: an answer is not lost for a count. The hits of one bundle are one statement of its database,
// whatever their number.
func (s *Service) HitReads(ctx context.Context, tok *store.Token, res *Result) []*Reads {
	out := make([]*Reads, len(res.Hits))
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
		if err != nil || visible(tok, b) != nil {
			continue
		}
		repo, err := s.storeOf(ctx, b)
		if err != nil {
			s.logger.Warn("capsa: a hit's reads not answered", "lost", len(at[slug]))
			continue
		}
		paths := make([]string, 0, len(at[slug]))
		for _, i := range at[slug] {
			paths = append(paths, res.Hits[i].Path)
		}
		rows, err := repo.PathReads(ctx, b.ID, paths)
		if err != nil {
			s.logger.Warn("capsa: a hit's reads not answered", "lost", len(paths), "error", err)
			continue
		}
		for _, i := range at[slug] {
			if r, ok := rows[res.Hits[i].Path]; ok {
				reads := readsOf(r)
				out[i] = &reads
			}
		}
	}
	return out
}
