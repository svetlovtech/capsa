package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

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
	if err := ValidatePath(conceptPath); err != nil {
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
