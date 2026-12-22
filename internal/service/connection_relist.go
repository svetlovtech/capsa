package service

// The reconciliation of a listing (docs/files.md §3, «The sync»): a listing — the pages that name every file of a
// connection's folder — spans passes, so what it named is the database's: each page marks its files with the
// listing's number where the page's cursor lands. Once the last page landed, the files the listing did not name
// are gone, each the way a page's deletion goes; never before the last page, and never by a replica that kept
// not the page. The absent can be more than a page or than a turn asks: the listing's number stands on the
// connection until none is absent, the connection due at once, and a pass takes a page of them away before it
// reads the provider's — from where the turn before stopped (Connection.After), so the absent past the bound are
// the next pass's, not the same refused ones again. An asset whose gone-write a rule refuses is left where it
// stands, counted, never named, and asked again once a turn reaches the end: that turn hands the head back; so
// does one whose row went gone and whose concept stayed live — the write landed and the trash after it did not:
// the deletion is finished under the version read then, and under the listing's number as its gone-write was.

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

// reconcileAsks is the most pages of the absent one turn asks: the turn is bounded, and what is left beyond them
// is the next pass's, from the id this turn stopped at.
const reconcileAsks = 16

// reconcileListing takes a page of the absent away: the assets a whole listing did not name — asked only once the
// listing's last page landed — each as a page's deletion goes, and then the store's one statement that ends the
// turn: where an asset is absent still the listing's number stands and the connection is due at once, where none
// is the number is cleared. Both under the number the pass saw, c.Listing: where the connection's is another, the
// listing was begun again under the pass — moved answers true, nothing is reconciled, no row is written, and the
// turn ends: the files the new listing has not named yet are not absent — a gone-write lands only while the connection
// stands at the number the pass saw, and where it moved under the write the store answers ErrListingMoved and
// nothing of it landed. One the store answers ErrAssetNamed — a live change wrote the file under the listing
// since the selection — is passed the same way and counted nothing: the file is not absent, and no row says it
// was refused; where its gone-write landed and only its trash was refused, the file is written back in the turn
// (bringBack). The pass's row is written at the end,
// last, where something changed or the pass ends a relist. An absent asset is read again by its external id, as a
// page's change is: one another replica took already stands gone and is skipped. One whose gone-write a write's
// rule refuses — a Task claimed, a version met — is left as it stands and counted, one line a turn, never named:
// the turn goes on past it, asking the page again from the id that follows, so one refused never holds back the
// ones behind it — a lease of another token too, which on a change of the log would end the turn instead. A turn
// that ends by its bound hands the store the id of the last asset it looked at, and the next pass asks past it;
// one that reaches the end hands 0, and the next pass asks from the head: the refused come round again then, and
// never keep the ones behind them from their turn. One read again gone whose concept stands live — the row's write
// landed and the trash after it did not — is trashed under the version read now and counted gone; one whose
// concept is in the trash already is another replica's, and skipped — the gone-write that met the concept in
// the trash with the gone body already too (errTakenAlready). full says the assets TAKEN were as many as the store's page —
// ConnectionPageLimit at most: more may be absent, and the next pass takes them before the provider's page.
func (s *Service) reconcileListing(ctx context.Context, repo store.Store, c *store.Connection, counts *ConnectionCounts, relisted bool) (full, moved bool, err error) {
	b, err := repo.BundleByID(ctx, c.BundleID)
	if errors.Is(err, store.ErrNotFound) {
		return false, false, fmt.Errorf("the connection %d names a bundle that is not", c.ID)
	}
	if err != nil {
		return false, false, wrap("bundle by id", err)
	}
	limit := min(s.connectionPage(), store.ConnectionPageLimit)
	taken, refused, asks := 0, 0, 0
	// after is the id of the last asset this turn looked at; whole says the turn reached the end of the absent.
	after, whole := c.After, false
	for taken < limit && asks < reconcileAsks {
		asks++
		ask := limit - taken
		absent, err := repo.ConnectionAbsent(ctx, c.ID, c.Listing, after, ask)
		if err != nil {
			return false, false, wrap("connection absent", err)
		}
		for i := range absent {
			after = absent[i].ID
			a, p, version, err := repo.AssetByExternal(ctx, c.ID, absent[i].ExternalID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return false, false, wrap("asset by external", err)
			}
			if a.State == store.AssetGone {
				// The row is gone and the concept was live as the page named it: the deletion is finished here.
				// ErrNotFound: the concept went to the trash between the two reads — another replica's.
				if err := trashGone(ctx, repo, b, p, version, c.Listing, c.ID); err != nil {
					if errors.Is(err, store.ErrNotFound) || errors.Is(err, errTakenAlready) {
						continue // another replica's deletion landed whole: uncounted, and not the turn's end
					}
					if errors.Is(err, store.ErrAssetNamed) {
						// A page named the file under the listing since — a mark no write carries, so the version did not
						// move: not absent, nothing is trashed, and the file the gone-write took is written back.
						back, err := s.bringBack(ctx, b, c, a, p, counts)
						if err != nil {
							if refusedForNow(err) {
								refused++
								continue
							}
							return false, false, err
						}
						if back {
							taken++
						}
						continue
					}
					if errors.Is(err, store.ErrListingMoved) {
						return false, true, nil
					}
					if refusedForNow(err) {
						refused++
						continue
					}
					return false, false, err
				}
				counts.Gone++
				taken++
				if taken == limit {
					break
				}
				continue
			}
			if err := s.assetGone(ctx, repo, b, c, a, p, c.Listing); err != nil {
				if errors.Is(err, errTakenAlready) {
					continue // the rival's deletion landed whole between the selection and the gone-write: uncounted
				}
				if errors.Is(err, store.ErrListingMoved) {
					return false, true, nil // the listing was begun again under the gone-write: nothing landed
				}
				if errors.Is(err, store.ErrAssetNamed) {
					// Named by a live change under the listing since the selection: not absent, and not the turn's end —
					// the listing did not move. Where the gone-write landed before the mark did and the trash after it
					// found the mark, the row is gone and its concept live: the file is written back. Where the write did
					// not land, the row stands as it was and nothing is done.
					again, _, _, rerr := repo.AssetByExternal(ctx, c.ID, absent[i].ExternalID)
					if errors.Is(rerr, store.ErrNotFound) {
						continue // the concept went to the trash between the two reads — another replica's
					}
					if rerr != nil {
						return false, false, wrap("asset by external", rerr)
					}
					if again.State != store.AssetGone {
						continue
					}
					back, err := s.bringBack(ctx, b, c, again, p, counts)
					if err != nil {
						if refusedForNow(err) {
							refused++
							continue
						}
						return false, false, err
					}
					if back {
						taken++
					}
					continue
				}
				if refusedForNow(err) {
					refused++
					continue
				}
				return false, false, err
			}
			counts.Gone++
			taken++
			if taken == limit {
				break
			}
		}
		if len(absent) < ask {
			whole = true // nothing absent past the page: the round is whole, and the next starts from the head
			break
		}
	}
	if refused > 0 {
		s.logger.Warn("capsa: assets a listing no longer names were refused by a write's rule; they are left as they stand and asked again",
			"connection", c.ID, "refused", refused)
	}
	var audit *store.AuditRow
	if counts.changed() || relisted {
		audit = connectionSyncRow(c.ID, counts, relisted)
	}
	// The next pass asks past the last id this turn looked at — from the head where the round is whole.
	hand := after
	if whole {
		hand = 0
	}
	if err := repo.ConnectionReconciled(ctx, c.ID, c.Listing, hand, audit); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, true, nil
		}
		return false, false, wrap("connection reconciled", err)
	}
	return taken == limit, false, nil
}

// bringBack writes a file back whose trash a page's mark refused: the gone-write landed — the row gone, the
// concept live with the gone body — and the listing named the file since, so the deletion is undone in the turn,
// as a page's change writes a file (writeChanged): the live body, the row pending with the row's hash, the mark
// that refused the trash kept. The change is built from the row. The trash is not asked again for the file. The
// answer says the file was written; a write a rule refuses answers its error, and a row the rules refuse is
// skipped, nothing written. The write lands only where the row is still gone with the hash read here (the store's
// guard, AssetInput.BringBack): a write that set the row since — a change of the file, another replica's bring-back
// — answers ErrAssetMoved: the file is that write's now, and nothing is written and nothing counted.
func (s *Service) bringBack(ctx context.Context, b *store.Bundle, c *store.Connection, a *store.Asset, p string, counts *ConnectionCounts) (bool, error) {
	ch := source.Change{ExternalID: a.ExternalID, Name: a.Name, Path: a.Path, MediaType: a.MediaType, Size: a.Size,
		Hash: a.SourceHash, Link: a.Link}
	if a.ModifiedAt != nil {
		ch.ModifiedAt = *a.ModifiedAt
	}
	skipped, err := s.writeChanged(ctx, b, c, &ch, true, p, 0, true, counts)
	if errors.Is(err, store.ErrAssetMoved) {
		return false, nil // another write set the row since the read: the file is that write's, uncounted
	}
	return !skipped, err
}
