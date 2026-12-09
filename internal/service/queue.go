package service

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// EpisodeQueue is the queue over every bundle the token may read: how many
// episodes wait and when the oldest of them happened (nil when none does).
// Each bundle is counted as the inbox counts it, so the token's restriction
// holds with no request of its own.
func (s *Service) EpisodeQueue(ctx context.Context, tok *store.Token) (waiting int, oldest *time.Time, err error) {
	bundles, err := s.ListBundles(ctx)
	if err != nil {
		return 0, nil, err
	}
	first := time.Time{}
	for i := range bundles {
		if !tok.AllowsBundle(bundles[i].ID) {
			continue
		}
		n, at, err := s.repo.CountEpisodeQueue(ctx, bundles[i].ID)
		if err != nil {
			return 0, nil, fmt.Errorf("count episode queue: %w", err)
		}
		waiting += n
		if !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	if first.IsZero() {
		return waiting, nil, nil
	}
	return waiting, &first, nil
}
