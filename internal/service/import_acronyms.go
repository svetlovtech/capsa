package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/acronym"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The table of the acronyms at an import: the pairs the text of each concept the import wrote holds — read by the
// patterns of internal/acronym, no model in it — replace the rows the concept gave before, one request a concept,
// after the last write of the concepts and before the prune, the relink and the row. A failure ends the run as a
// failed import: its document says complete:false, and its row says so when the run changed something — a run that
// changed nothing writes none — and the same command finishes the work. The table is a derived thing: writing it is no
// change. Each write names the version the concept's own write left it at, so the pairs of a text never land over a
// newer write of the concept: one that overtook the import leaves the table as it stands, for `capsa index` to make.

// writtenConcept is a concept the import stored, with the version its write left it at.
type writtenConcept struct {
	c       *okf.Concept
	version int
}

// storeAcronyms makes the table's part of the import for the concepts stored.
func (r *importRun) storeAcronyms(ctx context.Context, stored []writtenConcept) error {
	if len(stored) == 0 {
		return nil
	}
	bundle := r.bundle
	if fresh(bundle) {
		// A first import's bundle is a draft until a stored concept made it — another request's, may be, when that
		// request created the slug first: the table hangs under the bundle that stands, never under the draft's id.
		b, err := r.s.storedDraft(ctx, r.slug, bundle)
		if err != nil {
			return err
		}
		bundle = b
	}
	for _, s := range stored {
		_, err := r.repo.PutAcronyms(ctx, bundle.ID, s.c.ID, s.version, acronymPairs(s.c))
		if errors.Is(err, store.ErrNotFound) {
			// Trashed, or purged, by another request between the concept's write and this one: its rows are nobody's
			// to make here — a restore brings the concept back, and `capsa index` its pairs — and the import goes on.
			continue
		}
		if err != nil {
			return fmt.Errorf("import bundle: %s: the acronyms: %w", s.c.ID, err)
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
