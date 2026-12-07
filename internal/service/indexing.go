package service

// The indexing: how many chunks wait for the configured identity, per bundle and over the whole installation, and the embedding of one concept's

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/embed"
)

// StaleEmbeddings is how many chunks of the whole installation carry a
// vector the configured model did not make — another model's (not ranked),
// or of no recorded model (ranked as if the configured model made it) —
// waiting to be made again by the worker or `capsa index`. Zero without a
// provider.
func (s *Service) StaleEmbeddings(ctx context.Context) (int, error) {
	n, err := s.repo.CountStaleEmbeddings(ctx, "", s.chunkIdentity())
	if err != nil {
		return 0, fmt.Errorf("stale embeddings: %w", err)
	}
	return n, nil
}

// IndexingRow is one bundle's row of the indexing: its concepts, its
// chunks, and among them the ones with a vector of the configured identity
// and the ones pending for it.
type IndexingRow struct {
	Slug     string `json:"slug"`
	Concepts int64  `json:"concepts"`
	Chunks   int64  `json:"chunks"`
	Indexed  int64  `json:"indexed"`
	Pending  int64  `json:"pending"`
}

// IndexingRows is the indexing of each bundle, a row a bundle, by slug: the
// listing's one request. Its groupCounts walk every chunk of the graph —
// 75 ms at 1,003 chunks (the report of step U1g) — so a screen asks it on a
// refresh, never on a poll.
func (s *Service) IndexingRows(ctx context.Context) ([]IndexingRow, error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]IndexingRow, 0, len(bundles))
	for i := range bundles {
		b := &bundles[i]
		rows = append(rows, IndexingRow{Slug: b.Slug, Concepts: b.Concepts, Chunks: b.Chunks, Indexed: b.Indexed, Pending: int64(b.Pending)})
	}
	return rows, nil
}

// IndexingTotals is the strip's «chunks indexed of all» without the rows:
// every chunk, and those with a vector of the configured identity among
// them — the total less the ones pending for it, the rule of the listing's
// rows. Two counts over the label, a request each, for the poll: never a
// count of the whole label beside a filtered one (two in one request once
// came back under each other's names — not understood, so not asked; the
// report of step U1g has the numbers), and never a counter a write keeps.
func (s *Service) IndexingTotals(ctx context.Context) (indexed, total int64, err error) {
	total, err = s.repo.CountChunks(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("indexing totals: %w", err)
	}
	pending, err := s.repo.CountPendingChunks(ctx, "", s.chunkIdentity())
	if err != nil {
		return 0, 0, fmt.Errorf("indexing totals: %w", err)
	}
	return total - int64(pending), total, nil
}

// Indexing is the rows with the totals added up off them.
func (s *Service) Indexing(ctx context.Context) (rows []IndexingRow, indexed, total int64, err error) {
	if rows, err = s.IndexingRows(ctx); err != nil {
		return nil, 0, 0, err
	}
	for i := range rows {
		total += rows[i].Chunks
		indexed += rows[i].Indexed
	}
	return rows, indexed, total, nil
}

// indexConcept embeds the pending chunks of one concept. The vectors are
// stored under the version the chunks were cut from: a write that moved the
// concept on while the provider answered makes them a no-op, and that
// write's own indexing stores its own.
func (s *Service) indexConcept(ctx context.Context, conceptID int64) error {
	if s.embed == nil {
		return ErrNoEmbeddings
	}
	// This concept's pending chunks and no others: the whole installation's
	// listing used to be read and opened here, on every put, for the chunks
	// of one concept to be picked out of it.
	pending, err := s.repo.ListPendingChunksOf(ctx, conceptID, s.chunkIdentity())
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	var ords []int
	var texts []string
	for i := range pending {
		ords, texts = append(ords, pending[i].Ord), append(texts, s.chunkInput(&pending[i]))
	}
	if len(ords) == 0 {
		return nil
	}
	vecs, err := s.embed.Embed(ctx, texts, embed.Document)
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	if _, err := s.repo.SetChunkEmbeddings(ctx, conceptID, pending[0].Version, s.chunkIdentity(), ords, vecs); err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	return nil
}
