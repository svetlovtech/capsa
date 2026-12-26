package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The duplicates of a base: the pairs of near documents, read from the near edges the identity made — no model is
// asked, nothing is computed here and nothing is written. A pair is a figure, never a verdict: what is done about
// one is a hand's, one document by one request. Identifiers and figures alone cross this file.

// DuplicatesQuery is one page of a base's duplicates as a door was asked for it. After is where the page before
// stopped — nil for the first page; Limit caps the page at store.NearPairsLimit, and zero is that page.
type DuplicatesQuery struct {
	After *store.NearPairsCursor
	Limit int
}

// DuplicatesPage is one page of a base's duplicates: the pairs in the page's order — the heaviest first —, how many
// pairs stand and how many both ways, Next where the next page starts (nil on the last page), and Identity, false
// when no embeddings provider is configured: the page is then empty, and the screen says why. Identifiers and
// figures alone: no title, no description and no line of a body is in a field of it.
type DuplicatesPage struct {
	Identity bool                   `json:"identity"`
	Pairs    []store.NearPair       `json:"pairs"`
	Total    int64                  `json:"total"`
	Mutual   int64                  `json:"mutual"`
	Next     *store.NearPairsCursor `json:"-"`
}

// DuplicatesOf is one page of a base's duplicates: the pairs of near documents as the near pass left them, in one
// read of the store — a base in a database of its own is read there. A base the token was not given answers as an
// unknown one. Without an identity no edge was ever made, and the page is answered empty without a read.
func (s *Service) DuplicatesOf(ctx context.Context, tok *store.Token, bundle string, q *DuplicatesQuery) (*DuplicatesPage, error) {
	if q.Limit <= 0 || q.Limit > store.NearPairsLimit {
		q.Limit = store.NearPairsLimit
	}
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	model := s.chunkIdentity()
	if model == "" {
		return &DuplicatesPage{Pairs: []store.NearPair{}}, nil
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	page, err := repo.NearPairs(ctx, store.NearPairsQuery{BundleID: b.ID, Model: model, After: q.After, Limit: q.Limit})
	if err != nil {
		return nil, fmt.Errorf("the pairs of near documents: %w", err)
	}
	return &DuplicatesPage{Identity: true, Pairs: page.Pairs, Total: page.Total, Mutual: page.Mutual, Next: page.Next}, nil
}
