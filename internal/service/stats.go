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
	// VectorIdentities counts the chunks that carry a vector, by the identity recorded on them — the model, the
	// recipe and the width as one string (`<model>@v3`): the recipe every stored vector is at, beside the configured
	// one (`stale_embeddings` is their sum under another identity). Over every database, as NearWaiting; empty
	// with no vector stored.
	VectorIdentities map[string]int64 `json:"vector_identities"`
	// NearWaiting counts the concepts that wait for their near edges: made by
	// the worker's pass or by `capsa index`, from the vectors already stored.
	NearWaiting int64 `json:"near_waiting"`
	// WordsWaiting counts the chunks that wait for their normalised words — written while the word search's
	// normalisation (CAPSA_FTS_NORM) was off and not reached by the worker's pass or `capsa index` yet; found
	// through their text meanwhile. Zero with the setting off, when no pass runs.
	WordsWaiting int64 `json:"words_waiting"`
	// BlobsWaiting counts the blobs that still carry their bytes in the column — waiting for the worker's pass or
	// `capsa index` to move them to the file store, and every blob where no file store is set. Over every
	// database, as NearWaiting.
	BlobsWaiting int64 `json:"blobs_waiting"`
	// AssetsUnread counts the assets at read with no chunk — a format no reader took, stored with its
	// facts alone. ImagesUnembedded counts the assets whose chunk is a picture's, of an empty text, with
	// no vector: made by a multimodal model, not a text's. Both over every database, as NearWaiting.
	AssetsUnread     int64 `json:"assets_unread"`
	ImagesUnembedded int64 `json:"image_unembedded"`
	// ImagesUnembeddedBy is that count a reason (store.AssetUnembedded), and "waiting" for a picture the pass has
	// not judged: the detail of the counter.
	ImagesUnembeddedBy map[string]int64 `json:"image_unembedded_by,omitempty"`
	// Blobs is what the databases hold of blobs — how many, and their bytes. A blob no concept cites stays:
	// no prune of blobs is built.
	Blobs store.BlobSizes `json:"blobs"`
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
	s.queryLog.foldQueryLogAt(ctx, time.Now())
	queries, err := s.repo.QueryStats(ctx)
	if err != nil {
		return nil, wrap("query stats", err)
	}
	tokens, err := s.tokens.ListTokens(ctx)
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
	identities, err := s.vectorIdentities(ctx)
	if err != nil {
		return nil, err
	}
	words, err := s.waitingNormalisedWords(ctx)
	if err != nil {
		return nil, err
	}
	blobsWaiting, err := sum(ctx, s, "blobs_waiting", func(ctx context.Context, repo store.Store) (int64, error) {
		return repo.CountBlobsWaiting(ctx)
	})
	if err != nil {
		return nil, wrap("blobs waiting", err)
	}
	unread, err := sum(ctx, s, "assets_unread", func(ctx context.Context, repo store.Store) (int64, error) {
		return repo.CountAssetsUnread(ctx)
	})
	if err != nil {
		return nil, wrap("assets unread", err)
	}
	images, imagesBy, err := s.imagesUnembedded(ctx)
	if err != nil {
		return nil, wrap("images unembedded", err)
	}
	blobs, err := s.blobSizes(ctx)
	if err != nil {
		return nil, err
	}
	return &Stats{Bundles: bundles, Queries: queries, Tokens: len(tokens), StaleEmbeddings: stale, NearWaiting: waiting,
		WordsWaiting: words, VectorIdentities: identities,
		BlobsWaiting: blobsWaiting, AssetsUnread: unread, ImagesUnembedded: images,
		ImagesUnembeddedBy: imagesBy, Blobs: blobs,
		Resends: s.repo.Resends()}, nil
}

// vectorIdentities is the count of the chunks that carry a vector, by the identity recorded on them, over every
// database — the home's first, and the sum.
func (s *Service) vectorIdentities(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	err := s.walkDatabases(ctx, "vector_identities", func(ctx context.Context, repo store.Store, _ string) error {
		m, err := repo.CountVectorIdentities(ctx, "")
		if err != nil {
			return fmt.Errorf("count the vectors by their identity: %w", err)
		}
		for identity, n := range m {
			out[identity] += n
		}
		return nil
	})
	if err != nil {
		return nil, wrap("vector identities", err)
	}
	return out, nil
}

// imagesUnembedded is the count of the pictures without a vector for the configured model over every database — the
// home's first, and the sum — with its detail: the count a reason, and waiting for a picture the pass has not judged.
// One statement a database answers the counter and its detail.
func (s *Service) imagesUnembedded(ctx context.Context) (total int64, by map[string]int64, err error) {
	by = map[string]int64{}
	err = s.walkDatabases(ctx, "image_unembedded", func(ctx context.Context, repo store.Store, _ string) error {
		m, err := repo.CountImagesUnembeddedBy(ctx, s.chunkIdentity())
		if err != nil {
			return fmt.Errorf("count the pictures without a vector: %w", err)
		}
		for reason, n := range m {
			if reason == "" {
				reason = "waiting"
			}
			by[reason] += n
			total += n
		}
		return nil
	})
	if err != nil {
		by = nil
	}
	return total, by, err
}

// blobSizes is what every database holds of blobs — one count a database, the home's first, and the sum of the two
// numbers.
func (s *Service) blobSizes(ctx context.Context) (store.BlobSizes, error) {
	var out store.BlobSizes
	err := s.walkDatabases(ctx, "blobs", func(ctx context.Context, repo store.Store, _ string) error {
		n, err := repo.CountBlobs(ctx)
		out.Count += n.Count
		out.Bytes += n.Bytes
		if err != nil {
			return fmt.Errorf("count blobs: %w", err)
		}
		return nil
	})
	return out, err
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
