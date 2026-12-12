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
	// did not make, waiting to be made again by the worker or `capsa index`.
	// Zero without a provider.
	StaleEmbeddings int `json:"stale_embeddings"`
	// NearWaiting counts the concepts that wait for their near edges: made by
	// the worker's pass or by `capsa index`, from the vectors already stored.
	NearWaiting int64 `json:"near_waiting"`
	// WordsWaiting counts the chunks that wait for their normalised words — written while the word search's
	// normalisation (CAPSA_FTS_NORM) was off and not reached by the worker's pass or `capsa index` yet; found
	// through their text meanwhile. Zero with the setting off, when no pass runs.
	WordsWaiting int64 `json:"words_waiting"`
	// Resends is what this process's write sender counted: the requests it
	// took, the sends that followed a transaction conflict, and the writes that
	// ended in ErrConflict. A counter of the process, never of what is stored.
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
	waiting, err := s.NearWaiting(ctx)
	if err != nil {
		return nil, err
	}
	words, err := s.waitingNormalisedWords(ctx)
	if err != nil {
		return nil, err
	}
	return &Stats{Bundles: bundles, Queries: queries, Tokens: len(tokens), StaleEmbeddings: stale, NearWaiting: waiting,
		WordsWaiting: words, Resends: s.repo.Resends()}, nil
}

// waitingNormalisedWords is how many chunks wait for their normalised words, in every database — one count a
// database, the home's first, and the sum; with the setting off none does — no search reads the column — and nothing
// is asked of a database.
func (s *Service) waitingNormalisedWords(ctx context.Context) (int64, error) {
	if !s.cfg.NormalisedWords {
		return 0, nil
	}
	return sum(ctx, s, "words_waiting", func(ctx context.Context, repo store.Store) (int64, error) {
		return int64of(repo.CountChunksWithoutNorm(ctx))
	})
}

// int64of is a count the store answers as an int, as the sum reads it.
func int64of(n int, err error) (int64, error) {
	return int64(n), err
}
