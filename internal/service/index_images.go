package service

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// The pictures' step of the indexing pass (docs/files.md §8): a picture's chunk is one, of an empty text, and is
// never sent to the text's path. Its vector is the model's image path's — a document's vector, stored as a text's
// is, under the concept's version and with the model that made it.

// imageUnembeddedReason says whether err is the model's or the store's refusal of one picture — a reason for it
// to stand without a vector — and names it. A failure that names none (a timeout, a provider away, a caller whose
// time is over) is no reason: the picture waits for the next pass. Nor is a refusal the client would ask again —
// a rate limit, refused at every attempt and still retryable: a later pass asks, and the picture waits for it.
func imageUnembeddedReason(err error) (string, bool) {
	switch {
	case errors.Is(err, embed.ErrImageType):
		return store.AssetUnembeddedType, true
	case errors.Is(err, embed.ErrImageLarge):
		return store.AssetUnembeddedLarge, true
	case errors.Is(err, embed.ErrImageEmpty), errors.Is(err, errAssetBytes), errors.Is(err, store.ErrNotFound):
		return store.AssetUnembeddedNoBytes, true
	case embed.Classify(err) == embed.ClassRefused && !embed.Retryable(err):
		return store.AssetUnembeddedRefused, true
	}
	return "", false
}

// indexImages is the pictures' step of the indexing pass on one database: the chunks of an empty text pending for
// the configured identity, page by page — by the rule of the chunks, so a model that takes pictures lists what a
// model without the capability left —, each read from the file store under its hash, within CAPSA_FILE_MAX_MB,
// and embedded — one request's pictures at a time: a page stops at imagePageEnd, and the rest is listed again from
// the cursor. A model without the capability embeds nothing: every picture pending for it is put at embedded with
// the reason no_capability in one statement, which changes nothing on the ticks that follow. The provider's breaker
// is asked as a text's batch asks it — once a database, and once a page has listed a picture to send: a database
// with none asks nothing and records nothing, and the breaker is left to the search's probe; a probe let through is
// always followed by its record, once, at the step's end — the provider's verdict alone (picturesVerdict): a success
// when the step ended well or the provider answered, the provider's failure when the provider ended it, and the
// step's error when the provider was not asked. A picture
// the model or the store refuses by name stands at embedded with its reason, for the model that judged it, and no
// vector — and is not listed again for that model, so its bytes go to the provider once; a failure that names none
// ends the step there and the pictures wait for the next pass, as a step the breaker refused leaves them. What it
// did is summed into total. The bytes never reach a log line, an error or an answer: a path and a reason alone.
func (s *Service) indexImages(ctx context.Context, repo store.Store, batch int, total *IndexResult) error {
	if s.embed == nil {
		return errNoEmbeddings
	}
	ie, ok := embed.ImageEmbedderOf(s.embed)
	if !ok {
		n, err := repo.MarkImagesUnembedded(ctx, s.chunkIdentity(), store.AssetUnembeddedNoCapability)
		if err != nil {
			return fmt.Errorf("index images: %w", err)
		}
		total.ImagesUnembedded += int(n)
		return nil
	}
	page, err := repo.ListPendingImagesAfter(ctx, batch, s.chunkIdentity(), store.ChunkKey{})
	if err != nil {
		return fmt.Errorf("index images: %w", err)
	}
	if len(page) == 0 {
		return nil
	}
	// The breaker is asked once there is a picture to send — the two lines a write's embedding gained: refused, the
	// pictures stay pending and the step ends here, nothing read and nothing sent; a probe let through is always
	// followed by its record, once, at the step's end — the provider's verdict alone.
	ctx, skip, _ := s.breakers().ask(ctx)
	if skip != nil {
		return fmt.Errorf("index images: %w", skip)
	}
	asked := total.Sent
	err = s.indexImagePages(ctx, repo, ie, page, batch, total)
	s.breakers().record(picturesVerdict(ctx, err, total.Sent > asked))
	return err
}

// picturesVerdict is what the breaker records of the pictures' step: the provider's verdict alone. A step that
// ended well, or failed after the provider answered — a write of the store's, a picture that could not be read —,
// is a success: the provider is not judged by another's failure. A step the provider ended (picturesError)
// carries its failure. A step that ended before the provider was asked, or by the caller's time, is recorded as
// its own error, as it was.
func picturesVerdict(ctx context.Context, err error, asked bool) error {
	switch {
	case err == nil:
		return nil
	case !asked, errors.Is(err, ctx.Err()):
		return err
	}
	if _, failed := errors.AsType[*picturesError](err); failed {
		return err
	}
	return nil
}

// picturesError is the pictures' step ended by the provider's own failure — the batch and the pictures alone
// refused, nothing stored. It stands in the step's error under its wraps, and the breaker records the step's error
// for its sake alone; a failure of the store's after the provider answered is never wrapped in it.
type picturesError struct{ err error }

func (e *picturesError) Error() string { return "embed pictures: " + e.err.Error() }
func (e *picturesError) Unwrap() error { return e.err }

// indexImagePages embeds the pages of pictures from the first one listed to the end of them: a page stops at
// imagePageEnd before a byte is read, and the rest is listed again from the last picture taken.
func (s *Service) indexImagePages(ctx context.Context, repo store.Store, ie embed.ImageEmbedder, page []store.PendingImage, batch int, total *IndexResult) error {
	for {
		take := imagePageEnd(page)
		if take > 0 {
			if err := s.indexImagePage(ctx, repo, ie, page[:take], total); err != nil {
				return fmt.Errorf("index images: %w", err)
			}
		}
		var after store.ChunkKey
		switch {
		case take < len(page):
			// The page stopped at its bound: the rest is listed again from the last picture taken.
			after = store.ChunkKey{ConceptID: page[take-1].ConceptID, Ord: page[take-1].Ord}
		case len(page) < batch:
			return nil
		default:
			after = store.ChunkKey{ConceptID: page[len(page)-1].ConceptID, Ord: page[len(page)-1].Ord}
		}
		next, err := repo.ListPendingImagesAfter(ctx, batch, s.chunkIdentity(), after)
		if err != nil {
			return fmt.Errorf("index images: %w", err)
		}
		page = next
	}
}

// imagePageEnd is where a page of pictures stops before a byte is read: at embed.ImageBatch pictures, or where the
// next one's data URI would take a request past embed.ImageBatchBase64 — never before one, which is then refused by
// name. A page is the pass's batch and a picture is read whole and held until its batch returns: unbounded, the two
// would hold every picture of the page at once.
func imagePageEnd(page []store.PendingImage) int {
	var size int64
	end := 0
	for end < len(page) && end < embed.ImageBatch {
		n := embed.ImageRequestBytes(page[end].Size)
		if end > 0 && size+n > embed.ImageBatchBase64 {
			break
		}
		size += n
		end++
	}
	return end
}

// indexImagePage embeds one page of pictures. Each is read first: one the store or the bound refuses by name is put
// at embedded with its reason and is not sent. The rest go as a batch; a batch the provider refused is asked for one
// picture at a time — at most indexProbe with nothing stored before the provider is taken for down —, and one
// refused alone stands with its reason, or stays pending when the failure names none. As a text's: nothing stored
// one by one and a failure that named no reason ends the step with it, a picturesError — the provider's own,
// which the breaker hears alone — and the pictures wait. A page where every failure named its reason is a page of
// judgements, done.
func (s *Service) indexImagePage(ctx context.Context, repo store.Store, ie embed.ImageEmbedder, page []store.PendingImage, total *IndexResult) error {
	var kept []store.PendingChunk
	var images []embed.Image
	for i := range page {
		p := &page[i]
		img, err := s.imageOf(ctx, p)
		if err != nil {
			reason, ok := imageUnembeddedReason(err)
			if !ok {
				return err
			}
			c := pendingImageChunk(p)
			if err := s.imageUnembedded(ctx, repo, &c, reason, total); err != nil {
				return err
			}
			continue
		}
		kept = append(kept, pendingImageChunk(p))
		images = append(images, img)
	}
	if len(images) == 0 {
		return nil
	}
	total.Sent += len(images) // the page's pictures, once: asked for alone below, they are not counted again
	vecs, batchErr := ie.EmbedImage(ctx, images)
	if ctx.Err() != nil {
		return fmt.Errorf("embed pictures: %w", ctx.Err())
	}
	if batchErr == nil {
		n, err := s.storeImages(ctx, repo, kept, vecs)
		total.Images += n
		return err
	}
	stored := 0
	var unnamed error // the last failure that named no reason: its picture stays pending
	for i := range kept {
		if ctx.Err() != nil {
			return fmt.Errorf("embed pictures: %w", ctx.Err())
		}
		one, err := ie.EmbedImage(ctx, images[i:i+1])
		if ctx.Err() != nil {
			return fmt.Errorf("embed pictures: %w", ctx.Err())
		}
		if err != nil {
			if reason, ok := imageUnembeddedReason(err); ok {
				if err := s.imageUnembedded(ctx, repo, &kept[i], reason, total); err != nil {
					return err
				}
				continue
			}
			total.refuse(&kept[i], err)
			unnamed = err
			if i+1 >= indexProbe && stored == 0 {
				return &picturesError{err}
			}
			continue
		}
		n, err := s.storeImages(ctx, repo, kept[i:i+1], one)
		if err != nil {
			return err
		}
		total.Images += n
		stored += n
	}
	if stored == 0 && unnamed != nil {
		return &picturesError{unnamed}
	}
	return nil
}

// pendingImageChunk is the picture's chunk as its vector is stored by: its concept, its ordinal and the version the
// vector is stored under.
func pendingImageChunk(p *store.PendingImage) store.PendingChunk {
	return store.PendingChunk{ConceptID: p.ConceptID, Ord: p.Ord, Version: p.Version, Path: p.Path}
}

// imageOf reads a picture's bytes from the file store, by the hash alone, within CAPSA_FILE_MAX_MB. What the model
// would refuse is refused before a byte is read: a type it does not take, a row whose size is over the file store's
// bound or over the request's — its base64 alone —, and a stream that flows past the bound is refused whole. The
// media type is the row's — what the reader of the bytes named them at the upload, never a client's alone.
func (s *Service) imageOf(ctx context.Context, p *store.PendingImage) (embed.Image, error) {
	bound := s.FileMaxBytes()
	switch {
	case !embed.TakesImageType(p.MediaType):
		return embed.Image{}, embed.ErrImageType
	case p.Size > bound:
		return embed.Image{}, embed.ErrImageLarge
	case p.Size > 0 && embed.ImageRequestBytes(p.Size) > embed.ImageBatchBase64:
		return embed.Image{}, embed.ErrImageLarge
	}
	fs, err := s.assetStore()
	if err != nil {
		return embed.Image{}, err
	}
	rc, err := fs.Open(ctx, p.SHA256)
	if err != nil {
		return embed.Image{}, fmt.Errorf("open the picture %s: %w", p.Path, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, bound+1))
	if err != nil {
		return embed.Image{}, fmt.Errorf("read the picture %s: %w", p.Path, err)
	}
	if len(data) == 0 {
		return embed.Image{}, embed.ErrImageEmpty
	}
	if int64(len(data)) > bound {
		return embed.Image{}, embed.ErrImageLarge
	}
	if embed.ImageRequestBytes(int64(len(data))) > embed.ImageBatchBase64 {
		return embed.Image{}, embed.ErrImageLarge
	}
	return embed.Image{MediaType: p.MediaType, Data: data}, nil
}

// storeImages stores each picture's vector — as a text's is stored, under the version, with the model that made it
// — and, in the same transaction, stamps its asset embedded: the reason cleared, the stamp written. It answers how
// many were stored: never under what was committed, for the stamp cannot fail apart from the vector. A concept
// written again meanwhile took nothing — its old chunk's vector is the new write's to embed, and its asset's state
// is that write's.
func (s *Service) storeImages(ctx context.Context, repo store.Files, chunks []store.PendingChunk, vecs [][]float32) (int, error) {
	if len(vecs) != len(chunks) {
		return 0, fmt.Errorf("store embeddings: %d vectors for %d pictures", len(vecs), len(chunks))
	}
	stored := 0
	for i, c := range chunks {
		took, err := repo.SetImageVector(ctx, c.ConceptID, c.Version, s.chunkIdentity(), c.Ord, vecs[i])
		if err != nil {
			return stored, fmt.Errorf("store embeddings: %w", err)
		}
		if took {
			stored++
		}
	}
	return stored, nil
}

// imageUnembedded puts a picture's asset at embedded with the reason it stands without a vector for the model, and
// counts it when the row changed: the path and the reason are the line, never a byte. The judgement is written under
// the version the pass read: a concept written again since is not judged, and nothing is counted. A state the store
// writes not ends the step with its error: the judgement is the step's work, and a pass that could not record it does
// not answer that it did. What was judged before it stands counted.
func (s *Service) imageUnembedded(ctx context.Context, repo store.Files, c *store.PendingChunk, reason string, total *IndexResult) error {
	changed, err := repo.SetAssetUnembedded(ctx, c.ConceptID, reason, s.chunkIdentity(), c.Version)
	if err != nil {
		return fmt.Errorf("set the state of %s: %w", c.Path, err)
	}
	if changed {
		total.ImagesUnembedded++
		s.logger.Info("capsa: a picture stands without a vector", "path", c.Path, "reason", reason)
	}
	return nil
}
