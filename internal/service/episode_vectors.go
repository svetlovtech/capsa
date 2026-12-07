package service

// The worker's pass over the waiting episodes: each one's backlog vector, made and stored, batch by batch

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/embed"
)

// EmbedEpisodes is the worker's pass: it gives every waiting episode that
// has no vector yet its backlog vector, batch by batch, and returns how many
// it embedded. Without a provider it embeds nothing and is no error.
func (s *Service) EmbedEpisodes(ctx context.Context, batch int) (int, error) {
	if s.embed == nil {
		return 0, nil
	}
	if batch <= 0 {
		batch = workerEpisodeBatch
	}
	total := 0
	for {
		n, _, err := s.embedEpisodeBatch(ctx, "", batch)
		total += n
		if err != nil || n < batch {
			return total, err
		}
	}
}

// embedEpisodeBatch embeds up to limit waiting episodes of the bundle (""
// is every bundle's) that have no vector yet, and stores the vectors. It
// returns how many were stored and how many the provider refused, and an
// error when the attempt was not clean: refused > 0 when some texts were
// refused and the others stored (the provider is up; the refused ones wait
// on), refused 0 when nothing was embedded (the provider is down). A batch
// the provider refuses is retried one episode at a time — at most
// embedEpisodeProbe before the provider is taken for down — so one text an
// encoder cannot take does not hold the whole queue back. The provider sees
// episode text in plaintext: the boundary design.md §5 names, crossed by
// one more kind of text.
func (s *Service) embedEpisodeBatch(ctx context.Context, bundleID string, limit int) (stored, refused int, err error) {
	pending, err := s.repo.ListUnembeddedEpisodes(ctx, bundleID, s.episodeIdentity(), limit)
	if err != nil || len(pending) == 0 {
		return 0, 0, wrap("list unembedded episodes", err)
	}
	texts := make([]string, len(pending))
	for i, e := range pending {
		texts[i] = e.Content
		if len(texts[i]) > embedEpisodeMaxBytes {
			texts[i], _ = cutText(texts[i], 0, embedEpisodeMaxBytes)
		}
	}
	vecs, batchErr := s.embed.Embed(ctx, texts, embed.Document)
	if batchErr == nil {
		return len(pending), 0, s.repo.SetEpisodeEmbeddings(ctx, episodeIDs(pending), s.episodeIdentity(), vecs)
	}
	// The batch failed. One by one: a provider that is down fails the first
	// few too, and the pass gives up on it; one that answers stores what it
	// takes and the rest are refused.
	var first error
	for i := range pending {
		if i >= embedEpisodeProbe && stored == 0 {
			return 0, 0, fmt.Errorf("embed episodes: %w", batchErr)
		}
		one, err := s.embed.Embed(ctx, []string{texts[i]}, embed.Document)
		if err != nil {
			refused++
			if first == nil {
				first = err
			}
			continue
		}
		if err := s.repo.SetEpisodeEmbeddings(ctx, []int64{pending[i].ID}, s.episodeIdentity(), one); err != nil {
			return stored, refused, fmt.Errorf("embed episodes: %w", err)
		}
		stored++
	}
	switch {
	case first == nil:
		return stored, 0, nil
	case stored == 0:
		// Nothing was embedded, one by one either: the provider is down,
		// whatever it said.
		return 0, 0, fmt.Errorf("embed episodes: %w", batchErr)
	}
	s.logger.Warn("capsa: episodes the provider did not embed stay in the queue un-embedded", "count", refused, "embedded", stored)
	return stored, refused, first
}
