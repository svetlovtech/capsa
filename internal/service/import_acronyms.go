package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/acronym"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The table of the acronyms at an import: the pairs the text of each concept the import wrote holds — read by the
// patterns of internal/acronym, no model in it — replace the rows the concept gave before, one request a concept,
// after the last write of the concepts and before the prune, the relink and the row. A failure ends the run as a
// failed import: its row says complete:false, and the same command finishes the work. The table is a derived thing:
// writing it is no change, so a run that stores nothing and changes no row writes no row for it.

// storeAcronyms makes the table's part of the import for the concepts stored.
func (r *importRun) storeAcronyms(ctx context.Context, stored []*okf.Concept) error {
	for _, c := range stored {
		if _, err := r.repo.PutAcronyms(ctx, r.bundle.ID, c.ID, acronymPairs(c)); err != nil {
			return fmt.Errorf("import bundle: %s: the acronyms: %w", c.ID, err)
		}
	}
	return nil
}

// acronymPairs is the pairs a concept's text holds — its title before its body — as the store takes them.
func acronymPairs(c *okf.Concept) []store.AcronymPair {
	pairs := acronym.Pairs(c.Title + "\n" + c.Body)
	out := make([]store.AcronymPair, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, store.AcronymPair{Acronym: p.Acronym, LongForm: p.LongForm})
	}
	return out
}
