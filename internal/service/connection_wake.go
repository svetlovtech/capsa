package service

import (
	"context"
	"errors"
	"slices"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
)

// ErrWakeRefused is a notification no connection's secret signed, a body not in the provider's shape, or a
// provider nothing stands under: the door answers it, and nothing changed.
var ErrWakeRefused = errors.New("capsa: the notification is refused")

// WakeConnections is a provider's webhook — an inbound call from the provider, the first capsa takes. The body
// is the notification as it came (bounded by the route) and the signature is its header as it came. In every
// database the provider's active connections are the candidates, and each one's secret — read by the one method
// that builds a source — verifies the signature before the body is read for the accounts it names: a connection
// whose account is named is made due at once, one statement a database, and the pass follows by its cursor at
// its tick. Nothing verified names a connection: ErrWakeRefused, and nothing was written. No audit row, no
// cursor, no log line of the body — a wake says that something changed and never what. The count is of the
// connections woken; an error of the store, or a database of a base that cannot be opened, ends the walk where
// it stood, after the wakes that stood — the door answers 503, and the provider's next notification asks again.
func (s *Service) WakeConnections(ctx context.Context, provider string, body []byte, signature string) (int, error) {
	if s.sources == nil || !s.sources.Has(provider) {
		return 0, ErrWakeRefused
	}
	woken := 0
	err := s.walkDatabasesAnswering(ctx, "connections", func(ctx context.Context, repo store.Store, _ string) error {
		candidates, err := repo.ConnectionsOfProvider(ctx, provider)
		if err != nil {
			return wrap("connections of the provider", err)
		}
		var ids []int64
		for i := range candidates {
			src, err := s.sourceOf(ctx, repo, &candidates[i])
			if err != nil {
				if errors.Is(err, source.ErrInvalidSecret) || errors.Is(err, source.ErrInvalidOptions) {
					continue // a secret that cannot be read signs nothing
				}
				return wrap("connection source", err)
			}
			in, ok := src.(source.Inbox)
			if !ok || !in.Verify(body, signature) {
				continue
			}
			accounts, ok := in.Accounts(body)
			if !ok || in.Account() == "" || !slices.Contains(accounts, in.Account()) {
				continue
			}
			ids = append(ids, candidates[i].ID)
		}
		n, err := repo.WakeConnections(ctx, ids)
		if err != nil {
			return wrap("connections woken", err)
		}
		woken += n
		return nil
	})
	if err != nil {
		return woken, err
	}
	if woken == 0 {
		return 0, ErrWakeRefused
	}
	return woken, nil
}
