package service

// The reconciliation of a listing (docs/files.md §3, «The sync»): a listing — the pages that name every file of a
// connection's folder — spans passes, so what it named is the database's: each page marks its files with the
// listing's number where the page's cursor lands. Once the last page landed, the files the listing did not name
// are gone, each the way a page's deletion goes; never before the last page, and never by a replica that kept
// not the page. The absent can be more than a page: the listing's number stands on the connection until none is
// absent, the connection due at once, and a pass takes a page of them away before it reads the provider's.

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
)

// namedIDs is the provider's ids of the files a page of a listing names — a change a write's rule skips is named
// too: it is in the listing, so not absent.
func namedIDs(changes []source.Change) []string {
	ids := make([]string, 0, len(changes))
	for i := range changes {
		if changes[i].ExternalID != "" {
			ids = append(ids, changes[i].ExternalID)
		}
	}
	return ids
}

// connectionSyncRow is the pass's row: the connection by its id and its counts — identifiers and numbers alone —
// with relisted beside them where the listing the pass ends was begun by a cursor the provider no longer knew.
func connectionSyncRow(id int64, counts *ConnectionCounts, relisted bool) *store.AuditRow {
	extra := map[string]any{"connection": id, "created": counts.Created, "updated": counts.Updated, "gone": counts.Gone}
	if relisted {
		extra["relisted"] = true
	}
	return &store.AuditRow{Actor: ConnectionActor, Action: store.ActionConnectionSync, Extra: extra}
}

// reconcileListing takes a page of the absent away: the assets a whole listing did not name — asked only once the
// listing's last page landed — each as a page's deletion goes, and then the store's one statement that ends the
// turn: where an asset is absent still the listing's number stands and the connection is due at once, where none
// is the number is cleared. The pass's row is written there, last, where something changed. An absent asset whose
// gone-write a write's rule refuses is left as it stands, as a page's refused change is. full says the page was as
// long as the bound: more may be absent, and the next pass reads them before the provider's page.
func (s *Service) reconcileListing(ctx context.Context, repo store.Store, c *store.Connection, counts *ConnectionCounts, relisted bool) (full bool, err error) {
	b, err := repo.BundleByID(ctx, c.BundleID)
	if errors.Is(err, store.ErrNotFound) {
		return false, fmt.Errorf("the connection %d names a bundle that is not", c.ID)
	}
	if err != nil {
		return false, wrap("bundle by id", err)
	}
	limit := s.connectionPage()
	absent, err := repo.ConnectionAbsent(ctx, c.ID, limit)
	if err != nil {
		return false, wrap("connection absent", err)
	}
	for i := range absent {
		if err := s.assetGone(ctx, repo, b, c, &absent[i].Asset, absent[i].Path); err != nil {
			if refusedByRule(err) {
				s.logger.Warn("capsa: an asset a listing no longer names was refused by a write's rule; it is left as it stands",
					"connection", c.ID, "error", oneLine(shortErr(err)))
				continue
			}
			return false, err
		}
		counts.Gone++
	}
	var audit *store.AuditRow
	if counts.changed() {
		audit = connectionSyncRow(c.ID, counts, relisted)
	}
	if err := repo.ConnectionReconciled(ctx, c.ID, audit); err != nil {
		return false, wrap("connection reconciled", err)
	}
	return len(absent) == limit, nil
}
