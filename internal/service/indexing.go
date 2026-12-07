package service

// The indexing: how many chunks wait for the configured identity, per bundle and over the whole installation, the embedding of one concept's chunks, and the pass that embeds the pending ones — the worker's and `capsa index`'s.

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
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

// indexProbe is how many chunks one by one a failed batch is retried before
// the provider is taken for down — the episodes queue's rule
// (embedEpisodeProbe). It is what tells one text a model cannot take from a
// model that cannot take any: the first texts alone are tried, and if none
// is stored the provider is down and the rest are not tried, since against
// an endpoint that times out every text alone would cost three timeouts.
const indexProbe = embedEpisodeProbe

// IndexResult is what an attempt to embed the pending chunks did. A chunk
// the provider refused is not an error of the attempt: it stays pending, as
// an unembedded chunk does, and the next pass tries it again.
type IndexResult struct {
	// Embedded is how many chunks were stored.
	Embedded int `json:"embedded"`
	// Failed is how many chunks the provider refused — each tried alone,
	// once its batch failed — and First says why the first of them was. When
	// the attempt gave up on the provider, these are the ones it had tried
	// alone before it did: a fact the error does not carry.
	Failed int   `json:"failed,omitempty"`
	First  error `json:"-"`
	// FailedPaths are the concepts whose chunks were refused, each once, in
	// the listing's order: identifiers for a log line, never a text.
	FailedPaths []string `json:"-"`
}

// Class is why the first refused chunk was refused: one of the classes the
// client names its failures by (embed.Classify), "" when nothing was. A
// class and never a message — First carries the message, for a log line.
func (r *IndexResult) Class() embed.FailureClass { return embed.Classify(r.First) }

// refuse counts a chunk the provider would not take.
func (r *IndexResult) refuse(c *store.PendingChunk, err error) {
	r.Failed++
	if r.First == nil {
		r.First = err
	}
	// The listing is in concept order, so a concept's refused chunks are
	// neighbours: the path is named once.
	if n := len(r.FailedPaths); n == 0 || r.FailedPaths[n-1] != c.Path {
		r.FailedPaths = append(r.FailedPaths, c.Path)
	}
}

// add sums another step's outcome into r.
func (r *IndexResult) add(o IndexResult) {
	r.Embedded += o.Embedded
	r.Failed += o.Failed
	if r.First == nil {
		r.First = o.First
	}
	// A concept's chunks can straddle two batches: its path once.
	if n := len(r.FailedPaths); n > 0 && len(o.FailedPaths) > 0 && r.FailedPaths[n-1] == o.FailedPaths[0] {
		o.FailedPaths = o.FailedPaths[1:]
	}
	r.FailedPaths = append(r.FailedPaths, o.FailedPaths...)
}

// IndexPending embeds up to batch chunks that still have no embedding, the
// first in order — one step of IndexPass, and the worker's and the CLI's way
// to finish what a write or an import left pending. A batch the provider
// refuses is tried again one chunk at a time, at most indexProbe before the
// provider is taken for down: a chunk the model cannot embed — alone, after
// the client's split narrowed the batch to it — does not hold the others
// back. They are stored, it stays pending, and the result counts it under
// Failed. The error is nil unless the attempt ended before the batch was
// through: no provider, the provider not embedding (nothing stored once
// indexProbe texts were tried alone), the caller's context over, or a store
// failure; the refused chunks are still counted and named.
func (s *Service) IndexPending(ctx context.Context, batch int) (IndexResult, error) {
	step, err := s.indexBatch(ctx, batch, store.ChunkKey{})
	return step.result, err
}

// indexStep is one step of a pass: what it did, how many chunks it was
// given, and where the pass resumes.
type indexStep struct {
	result IndexResult
	// listed is how many chunks the step was given: fewer than the batch is
	// the end of the pending chunks.
	listed int
	// last is the key of the last chunk listed.
	last store.ChunkKey
}

// IndexPass is one pass over the pending chunks — the worker's, at start and
// at every interval, and `capsa index`'s: IndexPending batch by batch in the
// listing's order, until the end of them. A chunk the provider refused is
// still pending and sits behind the pass, which does not come back to it:
// the next pass tries it again. So one slow chunk costs its pass one attempt
// in one batch, not every batch after it. The error is nil unless the pass
// ended before the end — the provider down, the caller's context over, or a
// store failure — and then the result holds what the pass had done, the
// chunks refused alone counted and named. The pass leaves behind the class
// of its first failure, for the status (ProviderFailure).
func (s *Service) IndexPass(ctx context.Context, batch int) (IndexResult, error) {
	if batch <= 0 {
		batch = 256
	}
	var (
		total IndexResult
		after store.ChunkKey
	)
	for {
		step, err := s.indexBatch(ctx, batch, after)
		total.add(step.result)
		if step.result.Embedded > 0 {
			s.logger.Info("capsa: embedded pending chunks", "count", step.result.Embedded)
		}
		if err != nil || step.listed < batch {
			s.rememberPass(ctx, total, err)
			return total, err
		}
		after = step.last
	}
}

// rememberPass keeps what a finished pass's first failure was — its class,
// never its message: the status answers it (ProviderFailure) until a pass
// embeds everything it tries. A pass the caller cut short is not finished:
// what was kept stays, since the provider was not the one that stopped it —
// unless it refused a chunk before the cut: that refusal was the provider's,
// and its class is kept, for the chunks it left still wait.
func (s *Service) rememberPass(ctx context.Context, pass IndexResult, err error) {
	class := pass.Class()
	if class == "" && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return
	}
	s.providerFailure.Store(class)
}

// ProviderFailure is the class of the last indexing pass's first failure —
// why the embeddings provider did not embed. "" when the last pass embedded
// everything it tried, and until a pass has run in this process: nothing is
// stored, and a restart forgets it. In memory alone, and a class alone: a
// provider's message never reaches the status.
func (s *Service) ProviderFailure() embed.FailureClass {
	class, _ := s.providerFailure.Load().(embed.FailureClass)
	return class
}

// NormalisedWordsPass is one pass over the chunks that have no `text_norm`
// — written while the word search's normalisation was off (CAPSA_FTS_NORM=1
// turns it on), and so invisible to the normalised search — page by page,
// the concepts in key order (page of them at a time), until the end of them:
// `capsa index`'s, before the vectors. It answers how many it made. With the setting off it does nothing: no
// property is written. The error is nil unless the pass ended before the
// end — the caller's context over, or a store failure — and then the count
// is what it had made. Every page's write is awaited, as any request: the
// command that runs the pass may exit right after it.
func (s *Service) NormalisedWordsPass(ctx context.Context, page int) (int, error) {
	if !s.cfg.NormalisedWords {
		return 0, nil
	}
	if page <= 0 {
		page = 256
	}
	total, after := 0, ""
	for {
		made, last, more, err := s.repo.FillTextNorm(ctx, after, page)
		total += made
		if err != nil {
			return total, fmt.Errorf("fill the chunks' normalised words: %w", err)
		}
		if !more {
			return total, nil
		}
		after = last
	}
}

// indexBatch is one step of a pass: the batch of pending chunks after
// after, in the listing's order.
func (s *Service) indexBatch(ctx context.Context, batch int, after store.ChunkKey) (indexStep, error) {
	if s.embed == nil {
		return indexStep{}, ErrNoEmbeddings
	}
	if batch <= 0 {
		batch = 256
	}
	pending, err := s.repo.ListPendingChunksAfter(ctx, batch, s.chunkIdentity(), after)
	if err != nil {
		return indexStep{}, wrap("list pending chunks", err)
	}
	step := indexStep{listed: len(pending)}
	if len(pending) == 0 {
		return step, nil
	}
	last := pending[len(pending)-1]
	step.last = store.ChunkKey{ConceptID: last.ConceptID, Ord: last.Ord}
	texts := make([]string, len(pending))
	for i := range pending {
		texts[i] = s.chunkInput(&pending[i])
	}
	vecs, batchErr := s.embed.Embed(ctx, texts, embed.Document)
	if batchErr == nil {
		n, err := s.storeVectors(ctx, pending, vecs)
		step.result.Embedded = n
		return step, err
	}
	err = s.embedAlone(ctx, pending, texts, batchErr, &step)
	return step, err
}

// embedAlone is what a step does with a batch the provider refused, the
// chunks asked for one at a time — unless the caller's time is over, or the
// batch was one text, tried alone already: its chunk is refused. A provider
// that is down fails the first few too, and the pass gives up on it; one
// that answers stores what it takes, and the rest are refused. The step
// holds what was stored and what was refused.
func (s *Service) embedAlone(ctx context.Context, pending []store.PendingChunk, texts []string, batchErr error, step *indexStep) error {
	if ctx.Err() != nil {
		// The caller's own time is over: nothing more is tried.
		return fmt.Errorf("embed pending chunks: %w", ctx.Err())
	}
	if len(pending) == 1 {
		// The batch was that one text, and it failed: tried alone already.
		// This is the steady state of a chunk the model cannot take, once all
		// the others have their vectors — every pass finds it, alone, and
		// refuses it once, not twice.
		step.result.refuse(&pending[0], batchErr)
		return fmt.Errorf("embed pending chunks: %w", batchErr)
	}
	// The batch failed and the caller has time: one chunk at a time.
	for i := range pending {
		if i >= indexProbe && step.result.Embedded == 0 {
			return fmt.Errorf("embed pending chunks: %w", batchErr)
		}
		if err := s.embedChunk(ctx, &pending[i], texts[i], step); err != nil {
			return err
		}
	}
	if step.result.Embedded == 0 {
		// Nothing was stored, one by one either: the provider is not
		// embedding, whatever it said. What it refused alone stays counted.
		return fmt.Errorf("embed pending chunks: %w", batchErr)
	}
	return nil
}

// embedChunk asks the provider for one chunk alone and stores its vector; a
// chunk the provider refuses is counted as refused, and the step goes on to
// the next. The error is the caller's time over, or the store's.
func (s *Service) embedChunk(ctx context.Context, chunk *store.PendingChunk, text string, step *indexStep) error {
	one, err := s.embed.Embed(ctx, []string{text}, embed.Document)
	if ctx.Err() != nil {
		return fmt.Errorf("embed pending chunks: %w", ctx.Err())
	}
	if err != nil {
		step.result.refuse(chunk, err)
		return nil
	}
	n, err := s.storeVectors(ctx, []store.PendingChunk{*chunk}, one)
	if err != nil {
		return err
	}
	step.result.Embedded += n
	return nil
}

// storeVectors stores the vectors of the chunks, per concept: its ords with
// their vectors, and the version its chunks were cut from — the store takes
// a vector only under that version. Returns how many were stored.
func (s *Service) storeVectors(ctx context.Context, pending []store.PendingChunk, vecs [][]float32) (int, error) {
	if len(vecs) != len(pending) {
		// A provider answers one vector per text or an error (Provider); one
		// that answers less is refused here, not read past its end.
		return 0, fmt.Errorf("store embeddings: %d vectors for %d chunks", len(vecs), len(pending))
	}
	byConcept := map[int64][]int{}
	vecsBy := map[int64][][]float32{}
	versionBy := map[int64]int{}
	for i, p := range pending {
		byConcept[p.ConceptID] = append(byConcept[p.ConceptID], p.Ord)
		vecsBy[p.ConceptID] = append(vecsBy[p.ConceptID], vecs[i])
		versionBy[p.ConceptID] = p.Version
	}
	n := 0
	for conceptID, ords := range byConcept {
		stored, err := s.repo.SetChunkEmbeddings(ctx, conceptID, versionBy[conceptID], s.chunkIdentity(), ords, vecsBy[conceptID])
		if err != nil {
			return n, fmt.Errorf("store embeddings: %w", err)
		}
		n += stored // a concept written again meanwhile kept its old vectors out: those chunks are the new write's to embed
	}
	return n, nil
}
