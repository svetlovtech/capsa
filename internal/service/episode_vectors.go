package service

// The worker's pass over the waiting episodes: each one's backlog vector, made and stored, batch by batch

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
)

// An episode batch asked one at a time holds what it stored and what the
// provider refused — the first refusal's error among the rest.
type episodeTally struct {
	stored, refused int
	first           error
}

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
	texts := episodeTexts(pending)
	vecs, batchErr := s.embed.Embed(ctx, texts, embed.Document)
	if batchErr == nil {
		return len(pending), 0, s.repo.SetEpisodeEmbeddings(ctx, episodeIDs(pending), s.episodeIdentity(), vecs)
	}
	// The batch failed. One by one: a provider that is down fails the first
	// few too, and the pass gives up on it; one that answers stores what it
	// takes and the rest are refused.
	return s.embedEpisodesAlone(ctx, pending, texts, batchErr)
}

// episodeTexts is what the provider sees of each pending episode: its text,
// and the beginning of a long one — an episode may be 64 KiB, past what some
// encoders take.
func episodeTexts(pending []store.QueueEpisode) []string {
	texts := make([]string, len(pending))
	for i, e := range pending {
		texts[i] = e.Content
		if len(texts[i]) > embedEpisodeMaxBytes {
			texts[i], _ = cutText(texts[i], 0, embedEpisodeMaxBytes)
		}
	}
	return texts
}

// embedEpisodesAlone is what a refused batch does next: its episodes are
// asked for one at a time, each vector stored as it comes — at most
// embedEpisodeProbe before the provider is taken for down, when nothing was
// stored — so one text an encoder cannot take does not hold the whole queue
// back.
func (s *Service) embedEpisodesAlone(ctx context.Context, pending []store.QueueEpisode, texts []string, batchErr error) (stored, refused int, err error) {
	var t episodeTally
	for i := range pending {
		if i >= embedEpisodeProbe && t.stored == 0 {
			return 0, 0, fmt.Errorf("embed episodes: %w", batchErr)
		}
		if err := s.embedEpisode(ctx, &pending[i], texts[i], &t); err != nil {
			return t.stored, t.refused, err
		}
	}
	if t.first == nil {
		return t.stored, 0, nil
	}
	if t.stored == 0 {
		// Nothing was embedded, one by one either: the provider is down,
		// whatever it said.
		return 0, 0, fmt.Errorf("embed episodes: %w", batchErr)
	}
	s.logger.Warn("capsa: episodes the provider did not embed stay in the queue un-embedded", "count", t.refused, "embedded", t.stored)
	return t.stored, t.refused, t.first
}

// embedEpisode asks the provider for one episode alone and stores its
// vector. A text the provider refuses is counted and waits on — not an
// error; a vector that cannot be stored ends the batch.
func (s *Service) embedEpisode(ctx context.Context, e *store.QueueEpisode, text string, t *episodeTally) error {
	one, err := s.embed.Embed(ctx, []string{text}, embed.Document)
	if err == nil {
		if err := s.repo.SetEpisodeEmbeddings(ctx, []int64{e.ID}, s.episodeIdentity(), one); err != nil {
			return fmt.Errorf("embed episodes: %w", err)
		}
		t.stored++
		return nil
	}
	t.refused++
	if t.first == nil {
		t.first = err
	}
	return nil
}
