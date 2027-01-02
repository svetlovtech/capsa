package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// StaleEmbeddings is how many chunks of the whole installation carry a vector the configured model did
// not make, waiting to be made again by the worker or `capsa index`: one count a database, the home's
// first, and the sum. Zero without a provider.
func (s *Service) StaleEmbeddings(ctx context.Context) (int, error) {
	n, err := sum(ctx, s, "stale_embeddings", func(ctx context.Context, repo store.Store) (int, error) {
		return repo.CountStaleEmbeddings(ctx, "", s.chunkIdentity())
	})
	return n, wrap("stale embeddings", err)
}

// PendingChunks is how many chunks of every bundle wait for a vector of the configured identity: one count over
// the chunks of a database, by what they wait for — the home's first, and the sum over every database.
func (s *Service) PendingChunks(ctx context.Context) (int, error) {
	n, err := sum(ctx, s, "pending_chunks", func(ctx context.Context, repo store.Store) (int, error) {
		return repo.CountPendingChunks(ctx, "", s.chunkIdentity())
	})
	return n, wrap("pending chunks", err)
}

// IndexingRow is one bundle's row of the indexing: its concepts, its chunks, and among them the ones
// with a vector of the configured identity and the ones pending for it; and its edges, the links
// that leave its concepts — a row's figure, which the totals do not add up.
type IndexingRow struct {
	Slug     string `json:"slug"`
	Concepts int64  `json:"concepts"`
	Chunks   int64  `json:"chunks"`
	Indexed  int64  `json:"indexed"`
	Pending  int64  `json:"pending"`
	// Links is the bundle's edges, as the listing counts them: a link that leaves one of its concepts,
	// whoever made it. A near edge of meaning is not a link and is not counted.
	Links int64 `json:"links"`
}

// IndexingRows is the indexing of each bundle, a row a bundle, by slug: one request a database — `ListBundles`,
// whose counts walk every chunk — so a screen asks it on a refresh, never on a poll.
func (s *Service) IndexingRows(ctx context.Context) ([]IndexingRow, error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]IndexingRow, 0, len(bundles))
	for i := range bundles {
		b := &bundles[i]
		rows = append(rows, IndexingRow{Slug: b.Slug, Concepts: b.Concepts, Chunks: b.Chunks, Indexed: b.Indexed, Pending: int64(b.Pending), Links: b.Links})
	}
	return rows, nil
}

// IndexingTotals is the totals without the rows: every chunk, and those with a vector of the configured
// identity among them. Two counts a database — the home's first, and the sums over every database —, a
// request each, and never a counter a write keeps.
func (s *Service) IndexingTotals(ctx context.Context) (indexed, total int64, err error) {
	var pending int64
	err = s.walkDatabases(ctx, "indexing_totals", func(ctx context.Context, repo store.Store, _ string) error {
		n, err := repo.CountChunks(ctx)
		if err != nil {
			return fmt.Errorf("count the chunks: %w", err)
		}
		p, err := repo.CountPendingChunks(ctx, "", s.chunkIdentity())
		if err != nil {
			return fmt.Errorf("count the pending chunks: %w", err)
		}
		total += n
		pending += int64(p)
		return nil
	})
	return total - pending, total, wrap("indexing totals", err)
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

// indexConcept embeds the pending chunks of one concept — a write's own embedding, under the provider's breaker
// as a search's query is: refused while it stands open, the concept is stored and its chunks stay pending, the
// state of a write without a provider, and the worker's pass makes them once the breaker closes; the outcome is
// the breaker's — a failure that can change opens it, a success closes it. The vectors are stored under the version
// the chunks were cut from: a write that moved the concept on while the provider answered makes them a no-op.
// It waits one request's time for each request the chunks take (embedBounded), and no longer: a provider that
// answers nothing in it is the breaker's failure, and the chunks stay pending as they do without a provider.
// It runs on the store the concept was written to (repo): a concept's id is its database's alone.
func (s *Service) indexConcept(ctx context.Context, repo store.Store, conceptID int64) error {
	if s.embed == nil {
		return errNoEmbeddings
	}
	pending, err := repo.ListPendingChunksOf(ctx, conceptID, s.chunkIdentity())
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	if len(pending) == 0 {
		return nil
	}
	texts := make([]string, len(pending))
	for i := range pending {
		texts[i] = s.chunkInput(&pending[i])
	}
	// The breaker is asked once there is something to embed: a probe let through is always followed by its record.
	ctx, skip, _ := s.breakers().ask(ctx)
	if skip != nil {
		return fmt.Errorf("index concept: %w", skip)
	}
	vecs, err := s.embedBounded(ctx, len(texts), func(ctx context.Context) ([][]float32, error) {
		return s.embed.Embed(ctx, texts, embed.Document)
	})
	s.breakers().record(err)
	if err != nil {
		return fmt.Errorf("index concept: %w", err)
	}
	_, _, err = s.storeVectors(ctx, repo, pending, vecs)
	return wrap("index concept", err)
}

// embedBounded asks the provider for vectors under one request's time for each request the texts take — a
// request takes WarmChunk, the client's own batch — and names whose end a failed call had. A write waits no
// longer than that for its vectors, and a text the pass asks alone as long: the chunks a call did not answer
// stay pending for the worker. A provider that names no time is asked under the caller's context alone. A call
// that ran out of the time while the caller's context stands is the provider's failure — a request had its whole
// time and nothing came back in it — and reads as a request's own timeout (embed.TimedOut); a call the caller's
// own end cut is the caller's, as it was.
func (s *Service) embedBounded(ctx context.Context, texts int, ask func(context.Context) ([][]float32, error)) ([][]float32, error) {
	timeout, ok := embed.TimeoutOf(s.embed)
	if !ok {
		return ask(ctx)
	}
	requests := max(1, (texts+WarmChunk-1)/WarmChunk)
	bounded, cancel := context.WithTimeout(ctx, timeout*time.Duration(requests))
	defer cancel()
	vecs, err := ask(bounded)
	if err != nil && bounded.Err() != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil, outOfTimeError{err: embed.TimedOut(err)}
	}
	return vecs, err
}

// outOfTimeError is a call that ran out of the time the service gave it in a request's place, kept under the
// indexing's own hand: its text is the provider's timeout's own, and the breaker and the classes read through it.
type outOfTimeError struct{ err error }

func (e outOfTimeError) Error() string { return e.err.Error() }

func (e outOfTimeError) Unwrap() error { return e.err }

// indexProbe is how many chunks one by one a failed batch is retried before the provider is taken for
// down: it tells one text a model cannot take from a model that cannot take any.
const indexProbe = 8

// defaultBatch is how many chunks a pass asks of a database at once when its caller names no figure: a
// batch of the pending chunks and a page of the chunks that wait for their normalised words.
const defaultBatch = 256

// IndexResult is what an attempt to embed the pending chunks did. A chunk the provider refused is not
// an error of the attempt: it stays pending, and the next pass tries it again.
type IndexResult struct {
	// Sent is how many distinct chunks the pass handed the provider: a batch's texts, each once however many
	// times a refused batch asked for its own alone, and a page's pictures. Counted as it is handed, whatever
	// became of its vector — stored, refused, or lost to a write that moved the concept on meanwhile: a text
	// handed over has left this host. It is the import's `embeddings.sent`, and stands in no document here.
	Sent int `json:"-"`
	// Embedded is how many chunks were stored.
	Embedded int `json:"embedded"`
	// AnotherWidth is how many of the stored took the place of a vector at a width other than the store's: a
	// change of the width under one model, made again. Absent when none.
	AnotherWidth int `json:"at_another_width,omitempty"`
	// Failed is how many chunks the provider refused, each tried alone, and First
	// says why the first of them was: a fact the error does not carry.
	Failed int   `json:"failed,omitempty"`
	First  error `json:"-"`
	// FailedPaths are the concepts whose chunks were refused, each once: identifiers for a log line, never a text.
	FailedPaths []string `json:"-"`
	// Images is how many pictures were stored — by the model's image path, as a text's vector is.
	Images int `json:"images,omitempty"`
	// ImagesUnembedded is how many pictures were put at embedded without a vector in this pass, by a reason
	// (store.AssetUnembedded): the model takes none, or refused one by name, or the store holds not its bytes. The
	// counter of `capsa stats` (image_unembedded) says how many stand so, a figure a reason.
	ImagesUnembedded int `json:"images_unembedded,omitempty"`
}

// Class is why the first refused chunk was refused: one of the classes the client names its failures
// by (embed.Classify), "" when nothing was. A class and never a message.
func (r *IndexResult) class() embed.FailureClass { return embed.Classify(r.First) }

// refuse counts a chunk the provider would not take.
func (r *IndexResult) refuse(c *store.PendingChunk, err error) {
	r.Failed++
	if r.First == nil {
		r.First = err
	}
	// The listing is in concept order, so a concept's refused chunks are neighbours.
	if n := len(r.FailedPaths); n == 0 || r.FailedPaths[n-1] != c.Path {
		r.FailedPaths = append(r.FailedPaths, c.Path)
	}
}

// add sums another step's outcome into r.
func (r *IndexResult) add(o IndexResult) { //nolint:gocritic // hugeParam: an IndexResult travels by value, summed as it is
	r.Sent += o.Sent
	r.Embedded += o.Embedded
	r.AnotherWidth += o.AnotherWidth
	r.Failed += o.Failed
	if r.First == nil {
		r.First = o.First
	}
	r.Images += o.Images
	r.ImagesUnembedded += o.ImagesUnembedded
	// A concept's chunks can straddle two batches: its path once.
	if n := len(r.FailedPaths); n > 0 && len(o.FailedPaths) > 0 && r.FailedPaths[n-1] == o.FailedPaths[0] {
		o.FailedPaths = o.FailedPaths[1:]
	}
	r.FailedPaths = append(r.FailedPaths, o.FailedPaths...)
}

// IndexPending embeds up to batch chunks of the home's database that still have no embedding, the first
// in order — one step of IndexPass on one database. A batch the provider refuses is tried again one chunk
// at a time, at most indexProbe before the provider is taken for down; a refused chunk stays pending and
// is counted under Failed. The error is nil unless the attempt ended before the batch was through.
func (s *Service) IndexPending(ctx context.Context, batch int) (IndexResult, error) {
	step, err := s.indexBatch(ctx, s.repo, batch, store.ChunkKey{})
	return step.result, err
}

// indexStep is one step of a pass: what it did, how many chunks it was given, and where the pass resumes.
type indexStep struct {
	result IndexResult
	// listed is how many chunks the step was given: fewer than the batch is the end of the pending chunks.
	listed int
	// last is the key of the last chunk listed.
	last store.ChunkKey
}

// IndexPass is one pass over the pending chunks of every database — the home's first, then every base
// that has a database, one after another (walkDatabases): batch by batch until the end of them there, then the
// pictures' step (indexImages), and the vectors are stored in the database the chunks wait in. A chunk's key is its database's own, so the
// cursor starts again in each. What the pass answers is the sum. A chunk the provider refused is still
// pending behind the pass, and the next pass tries it again. The error is nil unless the pass ended
// before the end; then the result holds what the pass had done.
func (s *Service) IndexPass(ctx context.Context, batch int) (IndexResult, error) {
	if batch <= 0 {
		batch = defaultBatch
	}
	var total IndexResult
	err := s.walkDatabases(ctx, "index", func(ctx context.Context, repo store.Store, _ string) error {
		after := store.ChunkKey{}
		for {
			step, err := s.indexBatch(ctx, repo, batch, after)
			total.add(step.result)
			if step.result.Embedded > 0 {
				s.logger.Info("capsa: embedded pending chunks", "count", step.result.Embedded)
			}
			if err != nil {
				return err
			}
			if step.listed < batch {
				break
			}
			after = step.last
		}
		// The texts are through: the pictures' step, on the same database.
		if err := s.indexImages(ctx, repo, batch, &total); err != nil {
			return err
		}
		if total.Images > 0 {
			s.logger.Info("capsa: embedded pictures", "count", total.Images)
		}
		return nil
	})
	s.rememberPass(ctx, total, err)
	return total, err
}

// rememberPass keeps what a finished pass's first failure was — its class, never its message: the
// status answers it (ProviderFailure) until a pass embeds everything it tries. A pass the caller cut
// short is not finished, unless it refused a chunk before the cut; nor is one the breaker refused.
func (s *Service) rememberPass(ctx context.Context, pass IndexResult, err error) { //nolint:gocritic // hugeParam: an IndexResult travels by value, summed as it is
	class := pass.class()
	if _, refused := errors.AsType[*breakerError](err); refused {
		return
	}
	if class == "" && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return
	}
	s.providerFailure.Store(class)
}

// ProviderFailure is the class of the last indexing pass's first failure: "" when the last pass embedded
// everything it tried, and until a pass has run in this process. In memory alone, and a class alone.
func (s *Service) ProviderFailure() embed.FailureClass {
	class, _ := s.providerFailure.Load().(embed.FailureClass)
	return class
}

// NormalisedWordsPass is one pass over the chunks that have no `text_norm` — written while the word
// search's normalisation (CAPSA_FTS_NORM) was off — until the end of them, in every database: the home's
// first, then every base that has a database, one after another (walkDatabases), and what the pass answers
// is the sum; with the setting off it does nothing. It asks first whether a chunk waits, so a database with
// nothing to make is one statement, at every tick of the worker and however large the database. Every
// page's write is awaited: the command that runs the pass may exit right after it, and two processes may
// each run one — both write the same value.
func (s *Service) NormalisedWordsPass(ctx context.Context, page int) (int, error) {
	if !s.cfg.NormalisedWords {
		return 0, nil
	}
	if page <= 0 {
		page = defaultBatch
	}
	total := 0
	err := s.walkDatabases(ctx, "normalised_words", func(ctx context.Context, repo store.Store, _ string) error {
		n, err := s.normalisedWordsOf(ctx, repo, page)
		total += n
		return err
	})
	return total, err
}

// normalisedWordsOf is the words' pass on one database: the chunks that wait for their normalised words, page by
// awaited page until the end of them. A database that cannot be opened is left out by the walk.
func (s *Service) normalisedWordsOf(ctx context.Context, repo store.Chunks, page int) (int, error) {
	waiting, err := repo.CountChunksWithoutNorm(ctx)
	if err != nil || waiting == 0 {
		return 0, wrap("count the chunks without normalised words", err)
	}
	total, after := 0, ""
	for {
		made, last, more, err := repo.FillTextNorm(ctx, after, page)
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

// indexBatch is one step of a pass: the batch of pending chunks after the cursor, in the listing's order.
func (s *Service) indexBatch(ctx context.Context, repo store.Store, batch int, after store.ChunkKey) (indexStep, error) {
	if s.embed == nil {
		return indexStep{}, errNoEmbeddings
	}
	if batch <= 0 {
		batch = defaultBatch
	}
	pending, err := repo.ListPendingChunksAfter(ctx, batch, s.chunkIdentity(), after)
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
	// The provider's breaker, as a search's query and a write's embedding ask it: refused, the batch stays pending
	// and the pass ends here — it goes on from this batch once the breaker closes.
	ctx, skip, probe := s.breakers().ask(ctx)
	if skip != nil {
		return step, skip
	}
	// The ask says whether it was the probe — the one request a half-open breaker lets through after its pause:
	// the decision is the ask's own, won by its compare-and-swap, and nothing records a probe but the path that
	// won it.
	step.result.Sent = len(pending) // the batch's chunks, once: asked for alone below, they are not counted again
	// The batch is asked with no bound of the service's own: the client's split is how a chunk the model cannot
	// take is told from the rest — it halves a batch that ran out of the time until the chunk stands alone — and
	// it needs the requests of its leftmost path, each a request's time. A text asked alone has the bound (embedChunk).
	vecs, batchErr := s.embed.Embed(ctx, texts, embed.Document)
	if batchErr == nil {
		// The provider answered: its success is the breaker's record, once — a failure of the store after it is no
		// verdict of the provider's.
		s.breakers().record(nil)
		n, again, err := s.storeVectors(ctx, repo, pending, vecs)
		step.result.Embedded, step.result.AnotherWidth = n, again
		return step, err
	}
	if probe {
		// The caller's cut is the batch's error carrying the caller's own end — a cancel, or the context's
		// deadline once it has run out — and never a refusal the provider answered before the cut landed: that
		// refusal was the provider's, its class stands as the first refusal, and the breaker counts it by its
		// classifier's verdict. The provider's own timeout comes back as a deadline of the exchange's, under a
		// context the caller has not ended: no cut, and its class stands as the one-by-one's did.
		cancelled := (ctx.Err() != nil && errors.Is(batchErr, ctx.Err())) || errors.Is(batchErr, context.Canceled)
		// The probe asks the batch once, as it stands: refused, the step ends here with the batch's error, and
		// the breaker hears it at once. No one by one behind it — a dead provider would be asked indexProbe
		// times more, each up to the timeout, for a verdict the batch already gave. The chunks stay pending, none
		// counted refused: the provider was asked for the batch, not for a chunk of it.
		if cancelled || embed.IsDown(batchErr) {
			// The provider is down, or the caller cut the pass: the failure is recorded — a down one opens the
			// breaker again for a longer pause, a cut leaves the state as it stands — and the probe ends.
			s.breakers().record(batchErr)
		} else {
			// A refusal that is not the provider's down — a 4xx, a chunk the model would not take — is the
			// provider answering: the outage is over, and the breaker stands closed, so the next pass asks the
			// batch on the closed path, where the one-by-one counts the refused chunk and the rest goes on.
			s.breakers().record(nil)
		}
		// The error stands as the first refusal, so the status keeps the class of the pass's end as the
		// one-by-one's first refusal did — the caller's cut short excepted: a pass it ended is not finished,
		// and First says nothing of it.
		if !cancelled {
			step.result.First = batchErr
		}
		return step, fmt.Errorf("embed pending chunks: %w", batchErr)
	}
	err = s.embedAlone(ctx, repo, pending, texts, batchErr, &step)
	// The breaker hears the provider's verdict alone, once the batch's outcome is known: a batch of which anything
	// was stored is a success — the provider answered, and a chunk it would not take is its own case — and a batch
	// of which nothing was stored carries its error.
	if step.result.Embedded > 0 {
		s.breakers().record(nil)
	} else {
		s.breakers().record(batchErr)
	}
	return step, err
}

// embedAlone is what a step does with a batch the provider refused: the chunks asked for one at a
// time, unless the caller's time is over or the batch was one text, tried alone already. A provider
// that answers stores what it takes, and the rest are refused. One chunk refused alone ends no
// step: counted, it stays pending for the next pass, and the step answers nil — the breaker ends a
// provider that is down, at the next ask, by the batch's error the caller records. Nothing stored
// one by one is the batch's error again.
func (s *Service) embedAlone(ctx context.Context, repo store.Store, pending []store.PendingChunk, texts []string, batchErr error, step *indexStep) error {
	if ctx.Err() != nil {
		// The caller's own time is over: nothing more is tried.
		return fmt.Errorf("embed pending chunks: %w", ctx.Err())
	}
	if len(pending) == 1 {
		// The batch was that one text, and it failed: tried alone already, once and not twice. Counted refused,
		// and the step goes on.
		step.result.refuse(&pending[0], batchErr)
		return nil
	}
	// The batch failed and the caller has time: one chunk at a time.
	for i := range pending {
		if i >= indexProbe && step.result.Embedded == 0 {
			return fmt.Errorf("embed pending chunks: %w", batchErr)
		}
		if err := s.embedChunk(ctx, repo, &pending[i], texts[i], step); err != nil {
			return err
		}
	}
	if step.result.Embedded == 0 {
		// Nothing was stored, one by one either: the provider is not embedding. What it refused alone stays counted.
		return fmt.Errorf("embed pending chunks: %w", batchErr)
	}
	return nil
}

// embedChunk asks the provider for one chunk alone — under one request's time (embedBounded), with no attempt
// beyond it — and stores its vector; a chunk the provider refuses, or does not answer in the time, is counted as
// refused, and the step goes on.
func (s *Service) embedChunk(ctx context.Context, repo store.Store, chunk *store.PendingChunk, text string, step *indexStep) error {
	one, err := s.embedBounded(ctx, 1, func(ctx context.Context) ([][]float32, error) {
		return s.embed.Embed(ctx, []string{text}, embed.Document)
	})
	if ctx.Err() != nil {
		return fmt.Errorf("embed pending chunks: %w", ctx.Err())
	}
	if err != nil {
		step.result.refuse(chunk, err)
		return nil
	}
	n, again, err := s.storeVectors(ctx, repo, []store.PendingChunk{*chunk}, one)
	if err != nil {
		return err
	}
	step.result.Embedded += n
	step.result.AnotherWidth += again
	return nil
}

// storeVectors stores the vectors of the chunks, per concept, under the
// version its chunks were cut from: the store takes a vector only under that version.
// It answers how many chunks were stored, and how many of those took the place
// of a vector at another width: counted for a concept whose chunks were all
// stored — a part stored means another pass made the rest meanwhile, and this
// pass cannot say which.
func (s *Service) storeVectors(ctx context.Context, repo store.Chunks, pending []store.PendingChunk, vecs [][]float32) (stored, again int, err error) {
	if len(vecs) != len(pending) {
		// A provider answers one vector per text or an error; one that answers
		// less is refused here, not read past its end.
		return 0, 0, fmt.Errorf("store embeddings: %d vectors for %d chunks", len(vecs), len(pending))
	}
	byConcept := map[int64][]int{}
	vecsBy := map[int64][][]float32{}
	versionBy := map[int64]int{}
	atAnotherWidth := map[int64]int{}
	for i, p := range pending {
		byConcept[p.ConceptID] = append(byConcept[p.ConceptID], p.Ord)
		vecsBy[p.ConceptID] = append(vecsBy[p.ConceptID], vecs[i])
		versionBy[p.ConceptID] = p.Version
		if p.OtherWidth {
			atAnotherWidth[p.ConceptID]++
		}
	}
	for conceptID, ords := range byConcept {
		n, err := repo.SetChunkEmbeddings(ctx, conceptID, versionBy[conceptID], s.chunkIdentity(), ords, vecsBy[conceptID])
		if err != nil {
			return stored, again, fmt.Errorf("store embeddings: %w", err)
		}
		stored += n // a concept written again meanwhile kept its old vectors out: those chunks are the new write's to embed
		if n == len(ords) {
			again += atAnotherWidth[conceptID]
		}
	}
	return stored, again, nil
}
