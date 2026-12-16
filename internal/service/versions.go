package service

// The versions' retention: the worker's pass over every database

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// VersionPrune is one database's count of a pass of the versions' retention: the slug of the base its database
// holds — "" on the home's, where many stand — and how many versions went.
type VersionPrune struct {
	Slug  string `json:"slug"`
	Count int    `json:"count"`
}

// PruneVersions is the versions' retention, the journal's twin: on the home's store and then on the store of every
// base that has a database, one statement on each, deleting at most store.VersionPrunePage versions a database —
// of every concept the versions under its newest keep. It answers each database's count where more than none went,
// and whether a statement came back full: versions may still stand to go, and the worker's next pass goes on. No
// audit row and no counter is written: a deleted version was not a change. keep under 1 keeps every version — the
// default — and asks nothing of any store.
func (s *Service) PruneVersions(ctx context.Context, keep int) (gone []VersionPrune, more bool, err error) {
	if keep < 1 {
		return nil, false, nil
	}
	err = s.walkRegistry(ctx, "versions", func(ctx context.Context, repo store.Store, row store.BundleDatabase) error {
		n, err := repo.PruneVersions(ctx, keep, store.VersionPrunePage)
		if err != nil {
			name := row.Bundle.Slug
			if row.Database == "" {
				name = "the home"
			}
			return fmt.Errorf("%s: %w", name, err)
		}
		if n > 0 {
			gone = append(gone, VersionPrune{Slug: row.Bundle.Slug, Count: n})
		}
		more = more || n == store.VersionPrunePage
		return nil
	})
	return gone, more, wrap("the versions' prune", err)
}
