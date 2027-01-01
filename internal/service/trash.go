package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// PurgeActor is who the purge's audit rows name: the worker's pass, nobody's token.
const purgeActor = "process:trash-purge"

// TrashedView is a row of a base's trash as a door answers it: the store's row, how many days stand to the purge
// from the setting (0 when the day has come and the worker's next pass takes it), and whether the restore would
// take it — false with its reason: "lease", a live lease sits on the concept; "live", a live concept stands on
// its path, and the restore would answer the write's conflict.
type TrashedView struct {
	Path       string    `json:"path"`
	Type       string    `json:"type"`
	Title      string    `json:"title"`
	Version    int       `json:"version"`
	DeletedAt  time.Time `json:"deleted_at"`
	DaysLeft   int       `json:"days_left"`
	Restorable bool      `json:"restorable"`
	Reason     string    `json:"reason,omitempty"`
}

// TrashPage is one page of a base's trash, the newest deletion first: next is empty when no row stands after it.
// Days is the setting the purge runs by — CAPSA_TRASH_DAYS as this process holds it — so that a door says the
// number from the server and never one of its own; 0 when the setting names no day.
type trashPage struct {
	Concepts []TrashedView     `json:"concepts"`
	Days     int               `json:"-"`
	Next     store.TrashCursor `json:"-"`
}

// ListTrash lists a base's trash — the deleted concepts, the newest deletion first — after the cursor: limit 0
// is store.TrashPageLimit, and a larger one is cut to it. The token's bundle restriction holds as on every read:
// a base it is not given answers as an unknown one. The listing reads and writes nothing: no version, no audit row.
func (s *Service) ListTrash(ctx context.Context, tok *store.Token, slug string, after store.TrashCursor, limit int) (*trashPage, error) {
	// A listing creates no bundle: an unknown slug stays unknown.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	page, err := repo.ListTrash(ctx, b.ID, after, trashLimit(limit))
	if err != nil {
		return nil, wrap("list the trash", err)
	}
	now := time.Now()
	out := &trashPage{Concepts: make([]TrashedView, 0, len(page.Rows)), Days: s.cfg.TrashDays, Next: page.Next}
	for _, c := range page.Rows {
		v := TrashedView{Path: c.Path, Type: c.Type, Title: c.Title, Version: c.Version, DeletedAt: c.DeletedAt,
			DaysLeft: daysLeft(now, c.DeletedAt, s.cfg.TrashDays), Restorable: true}
		switch {
		case c.LiveAgain:
			v.Restorable, v.Reason = false, "live"
		case c.Held:
			v.Restorable, v.Reason = false, "lease"
		}
		out.Concepts = append(out.Concepts, v)
	}
	return out, nil
}

// trashLimit is how many rows a page of the trash holds: the page's size for 0 or a negative number, and never
// more than it. The store bounds a page below alone; the bound above stands here, so no door reads a base's
// whole trash in one page.
func trashLimit(limit int) int {
	if limit <= 0 {
		return store.TrashPageLimit
	}
	return min(limit, store.TrashPageLimit)
}

// daysLeft is how many whole days stand between a delete and the purge: the setting's days less the whole days
// the delete is old, and never below zero. A setting of no day — a hand-built Config — purges nothing: every
// row answers zero.
func daysLeft(now, deletedAt time.Time, days int) int {
	if days < 1 {
		return 0
	}
	return max(days-int(now.Sub(deletedAt)/(24*time.Hour)), 0)
}

// TrashPurge is one database's count of a pass of the purge: the slug of the base its database holds — "" on the
// home's, where many stand — how many concepts went and how many a live lease keeps waiting.
type trashPurge struct {
	Slug   string `json:"slug"`
	Purged int64  `json:"purged"`
	Held   int64  `json:"held"`
}

// PurgeTrash is the trash's purge, the worker's pass: on the home's store and then on the store of every base
// that has a database, one request on each, purging at most store.TrashPurgePage concepts in the trash whose
// delete is older than before — the setting's days back from the clock — with everything of them and an audit row
// each; the bytes in the file store of the assets among them go after the row, once no database cites them. It
// answers each database's counts where something went or waits, and whether a request came back full: concepts
// may still stand to go, and the worker's next pass goes on. A concept a live lease sits on is never purged: it
// waits for the lease to run out.
func (s *Service) PurgeTrash(ctx context.Context, before time.Time) (gone []trashPurge, more bool, err error) {
	audit := store.AuditRow{Actor: purgeActor, Action: store.ActionConceptPurge}
	err = s.walkRegistry(ctx, "trash", func(ctx context.Context, repo store.Store, row store.BundleDatabase) error {
		p, err := repo.PurgeTrash(ctx, before, store.TrashPurgePage, audit)
		if err != nil {
			name := row.Bundle.Slug
			if row.Database == "" {
				name = "the home"
			}
			return fmt.Errorf("%s: %w", name, err)
		}
		s.releaseFiles(ctx, p.Freed, "a purged asset")
		if p.Gone > 0 || p.Held > 0 {
			gone = append(gone, trashPurge{Slug: row.Bundle.Slug, Purged: p.Gone, Held: p.Held})
		}
		more = more || p.More
		return nil
	})
	return gone, more, wrap("the trash's purge", err)
}

// TrashConcept puts a concept in the trash — a door's delete: hidden from every read, restorable, with an audit
// row concept.delete in the same request. The token's bundle restriction holds as on every write — a base it is not
// given answers as an unknown one — and the base's policy stands before anything is asked of it: a read_only base
// refuses the delete, as every write but the import's. The expected version means what it means everywhere but
// cannot be 0: a delete needs a stored version. A path that is not there, or is in the trash already, answers as an
// unknown one; a concept at another version than the one expected is the write's conflict; a concept a live lease
// sits on is not trashed, whoever holds it.
func (s *Service) TrashConcept(ctx context.Context, tok *store.Token, slug, conceptPath string, opts ...WriteOption) error {
	o := writeOpts(opts)
	if o.versionChecked && o.expectedVersion < 1 {
		return fmt.Errorf("%w: %d; a delete needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	if err := validatePath(conceptPath); err != nil {
		return err
	}
	if err := mayWrite(tok); err != nil {
		return err
	}
	p := NormalizePath(conceptPath)
	// A delete creates no bundle: an unknown slug stays unknown.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return err
	}
	audit := store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: store.ActionConceptDelete}
	if o.detail != nil {
		audit.Extra = o.detail
	}
	o2 := store.WriteOptions{ExpectedVersion: o.expectedVersion}
	_, err = repo.TrashConcept(ctx, b.ID, p, o2, audit)
	if errors.Is(err, store.ErrMoved) {
		// The base moved while the request waited at its row: nothing landed here, and the registry names the
		// database now. The delete runs there, once.
		var current *store.Bundle
		if current, repo, err = s.movedTo(ctx, b); err != nil {
			return err
		}
		b = current
		_, err = repo.TrashConcept(ctx, b.ID, p, o2, audit)
	}
	if err != nil {
		// Wrapped, and the store's answer is still read through it: a conflict is errors.As to its type.
		return fmt.Errorf("delete %s: %w", p, err)
	}
	return nil
}
