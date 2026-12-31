package service

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// AcronymsPass makes the table of the acronyms of every bundle on every database from the concepts as they stand,
// the live ones alone: the pass of `capsa index` for a bundle imported before the table was, or written by a way
// that makes none — a concept written in capsa, a write the import kept. Each concept's pairs replace the rows it
// gave, one request a concept — under the version the pass read the concept at: a concept another write overtook
// since is passed by, its pairs the writer's to make, never these of the older text. A concept trashed, or purged,
// since the listing is passed by the same way. A concept whose file does not parse is passed by, as a relink passes
// it. Answers how many pairs stand. No audit row: the table is a derived thing, and nothing here is a change.
func (s *Service) AcronymsPass(ctx context.Context) (int, error) {
	total := 0
	err := s.walkDatabases(ctx, "acronyms", func(ctx context.Context, repo store.Store, _ string) error {
		bundles, err := repo.ListBundles(ctx, s.chunkIdentity())
		if err != nil {
			return fmt.Errorf("the bundles: %w", err)
		}
		for i := range bundles {
			rows, err := repo.ListConceptContents(ctx, bundles[i].Slug)
			if err != nil {
				return fmt.Errorf("the concepts of a bundle: %w", err)
			}
			for _, r := range rows {
				c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content))
				if err != nil {
					continue
				}
				n, err := repo.PutAcronyms(ctx, bundles[i].ID, r.Path, r.Version, acronymPairs(c))
				if errors.Is(err, store.ErrNotFound) {
					// Trashed, or purged, by another request after the listing: its rows are nobody's to make here,
					// and the concepts after it are this pass's.
					continue
				}
				if err != nil {
					return fmt.Errorf("the acronyms of a concept: %w", err)
				}
				total += n
			}
		}
		return nil
	})
	return total, err
}
