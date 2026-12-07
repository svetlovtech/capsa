package service

// The installation's counts, the experiment's dashboard: bundles and their indexing state, the query log's aggregates, and the tokens

import (
	"context"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Stats is the experiment's dashboard: bundles and their indexing state, the
// query log aggregates, and the token count.
type Stats struct {
	Bundles []BundleInfo       `json:"bundles"`
	Queries []store.QueryStats `json:"queries"`
	Tokens  int                `json:"tokens"`
	// StaleEmbeddings counts the chunks whose vector the configured model
	// did not make — another model's (not ranked), or of no recorded model
	// (ranked as if the configured model made it) — waiting to be made again
	// by the worker or `capsa index`. Zero without a provider.
	StaleEmbeddings int `json:"stale_embeddings"`
	// Resends is what this process's write sender counted: the requests it
	// took, the sends that followed a transaction conflict (another writer
	// grew the audit counter first), and the writes that ended in ErrConflict.
	// A counter of the process — the server's own through the admin API, a
	// command's own through `capsa stats` — never of the graph.
	Resends store.ResendStats `json:"resends"`
}

// Stats returns the aggregates. It folds a small page of the query log
// first (foldQueryLogAt), so the statistics are read off the counters.
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	s.foldQueryLogAt(ctx, time.Now())
	queries, err := s.repo.QueryStats(ctx)
	if err != nil {
		return nil, wrap("query stats", err)
	}
	tokens, err := s.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	stale, err := s.StaleEmbeddings(ctx)
	if err != nil {
		return nil, err
	}
	return &Stats{Bundles: bundles, Queries: queries, Tokens: len(tokens), StaleEmbeddings: stale, Resends: s.repo.Resends()}, nil
}
