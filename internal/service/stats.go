package service

// The installation's counts, the experiment's dashboard: bundles and their indexing state, the query log's aggregates, and the tokens

import (
	"context"
	"fmt"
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
	// did not make, waiting to be made again by the worker or `capsa index`.
	// Zero without a provider.
	StaleEmbeddings int `json:"stale_embeddings"`
	// NearWaiting counts the concepts that wait for their near edges: made by
	// the worker's pass or by `capsa index`, from the vectors already stored.
	NearWaiting int64 `json:"near_waiting"`
	// Resends is what this process's write sender counted: the requests it
	// took, the sends that followed a transaction conflict, and the writes that
	// ended in ErrConflict. A counter of the process, never of the graph.
	Resends store.ResendStats `json:"resends"`
	// Reads is one bundle's two counts, when `capsa stats --slug` names it
	// (BundleReadCounts); absent from the installation's dashboard.
	Reads *BundleReadCounts `json:"bundle_reads,omitempty"`
}

// Stats returns the aggregates. It folds a small page of the query log
// first (foldQueryLogAt), so the statistics are read off the counters.
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	st, err := s.installation(ctx)
	if err != nil {
		return nil, err
	}
	return st, nil
}

// StatsOf is Stats with the two counts of one bundle's concepts beside its
// other counts (BundleReadsOf). A bundle that is not there answers ErrNoBundle.
func (s *Service) StatsOf(ctx context.Context, slug string) (*Stats, error) {
	st, err := s.installation(ctx)
	if err != nil {
		return nil, err
	}
	reads, err := s.BundleReadsOf(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("stats: %w", err)
	}
	st.Reads = reads
	return st, nil
}

// installation is what the whole installation holds: the aggregates Stats and StatsOf read before either answers.
func (s *Service) installation(ctx context.Context) (*Stats, error) {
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
	waiting, err := s.NearWaiting(ctx)
	if err != nil {
		return nil, err
	}
	return &Stats{Bundles: bundles, Queries: queries, Tokens: len(tokens), StaleEmbeddings: stale, NearWaiting: waiting,
		Resends: s.repo.Resends()}, nil
}
