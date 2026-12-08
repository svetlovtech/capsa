package service

// The episode log: a note remembered and the waiting ones listed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrInvalidEpisode marks an episode Remember cannot store: an empty text,
// or one over its limit of 64 KiB. The HTTP door answers it 400.
var ErrInvalidEpisode = errors.New("capsa: invalid episode")

// Remember stores a raw memory of an agent; a later phase consolidates
// episodes into concepts.
func (s *Service) Remember(ctx context.Context, tok *store.Token, slug, text string) (int64, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return 0, fmt.Errorf("%w: the text is empty", ErrInvalidEpisode)
	case len(text) > 64<<10:
		return 0, fmt.Errorf("%w: the text exceeds 64 KiB", ErrInvalidEpisode)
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

// WaitingEpisodes is how many episodes wait in the consolidation queue over
// every bundle — the installation's figure, for the console's status.
func (s *Service) WaitingEpisodes(ctx context.Context) (int, error) {
	n, err := s.repo.CountWaitingEpisodes(ctx)
	return n, wrap("count waiting episodes", err)
}

// EpisodeLog is a bundle's episode log as the console lists it: the newest
// episodes behind a filter, waiting or not, each with its state and the
// concepts that cite it, how many the filter matches without the limit, and
// how many still wait in the bundle.
type EpisodeLog struct {
	Bundle    string               `json:"bundle"`
	Episodes  []store.EpisodeState `json:"episodes"`
	Total     int                  `json:"total"`
	Remaining int                  `json:"remaining"`
	OldestAt  *time.Time           `json:"oldest_at,omitempty"`
}

// Episodes lists a bundle's log for the console: up to limit episodes (0:
// 50; at most 200) behind the filter, newest first, and how many notes the
// filter matches without the limit. A bundle the token may not read answers
// not found, like an unknown one.
func (s *Service) Episodes(ctx context.Context, tok *store.Token, slug string, f store.EpisodeFilter, limit int) (*EpisodeLog, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	switch limit {
	case 0:
		limit = 50
	default:
		limit = min(max(limit, 1), 200)
	}
	// A window is read through the seek — the page and its total cost the
	// window's width, not its position in the log; the log's own page, with
	// no bound, from the head as before.
	var states []store.EpisodeState
	var total int
	if f.Since.IsZero() && f.Until.IsZero() {
		states, total, err = s.repo.ListEpisodeStates(ctx, b.ID, f, limit)
	} else {
		states, total, _, err = s.repo.EpisodeLogInWindow(ctx, []string{b.ID}, f.Since, f.Until, f, 0, limit)
	}
	if err != nil {
		return nil, wrap("list episode states", err)
	}
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, wrap("count episode queue", err)
	}
	out := &EpisodeLog{Bundle: b.Slug, Episodes: states, Total: total, Remaining: remaining}
	if !oldest.IsZero() {
		at := oldest.UTC()
		out.OldestAt = &at
	}
	return out, nil
}

// anyVector reports whether any of the episodes has its backlog vector.
func anyVector(episodes []store.QueueEpisode) bool {
	return slices.ContainsFunc(episodes, func(e store.QueueEpisode) bool { return e.Vector != nil })
}

// episodeIDs is the ids of the episodes, in their order.
func episodeIDs(episodes []store.QueueEpisode) []int64 {
	out := make([]int64, 0, len(episodes))
	for i := range episodes {
		out = append(out, episodes[i].ID)
	}
	return out
}
