package service

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// listingStore is the store a fake of the tests embeds: the interface itself, with the two reads a search's
// listing makes. A fake that stands for a database with nothing behind it answers them with no rows and no
// counts — the interface alone would answer a nil pointer; a fake wrapped around a store of its own asks it.
type listingStore struct {
	store.Store
}

func (s listingStore) ConceptMeta(ctx context.Context, keys []string) ([]store.ConceptMeta, error) {
	if s.Store == nil {
		return nil, nil
	}
	return s.Store.ConceptMeta(ctx, keys)
}

func (s listingStore) LinkCounts(ctx context.Context, keys []string) ([]store.LinkCount, error) {
	if s.Store == nil {
		return nil, nil
	}
	return s.Store.LinkCounts(ctx, keys)
}
