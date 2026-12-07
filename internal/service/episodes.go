package service

// The episode log: a note remembered and the waiting ones listed

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// Remember stores a raw memory of an agent; a later phase consolidates
// episodes into concepts.
func (s *Service) Remember(ctx context.Context, tok *store.Token, slug, text string) (int64, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return 0, errors.New("capsa: episode text is empty")
	case len(text) > 64<<10:
		return 0, errors.New("capsa: episode text exceeds 64 KiB")
	}
	if err := mayWrite(tok); err != nil {
		return 0, err
	}
	b, err := s.bundleForWrite(ctx, tok, slug)
	if err != nil {
		return 0, err
	}
	if fresh(b) {
		// The episode hangs under its bundle: a bundle that is not there is
		// stored first, one request of its own — what the concept write does
		// in its own. A refused episode leaves the empty bundle, as a refused
		// concept leaves the one its request created.
		if _, err := s.repo.UpsertBundle(ctx, slug, "", "", "0.3", s.bundleSettings()); err != nil {
			return 0, fmt.Errorf("ensure bundle %s: %w", slug, err)
		}
		b, err = s.bundle(ctx, slug)
		if err != nil {
			return 0, err
		}
	}
	// The row is written in the episode's transaction.
	id, err := s.repo.InsertEpisode(ctx, b.ID, text, tok.Name, &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: "episode.remember"})
	if err != nil {
		return 0, wrap("remember", err)
	}
	return id, nil
}

// ListEpisodes returns the newest episodes of a bundle.
func (s *Service) ListEpisodes(ctx context.Context, tok *store.Token, slug string, limit int) ([]store.Episode, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	episodes, err := s.repo.ListEpisodes(ctx, b.ID, min(max(limit, 20), 200))
	return episodes, wrap("list episodes", err)
}
