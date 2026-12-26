package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// RestoreConcept brings a concept back from the trash: the column cleared, the version grown by one, and an
// audit row concept.restore in the same request. The token's bundle restriction holds as on every write — a base
// it is not given answers as an unknown one — and the base's policy stands before anything is asked of it: a
// read_only base refuses the restore, as every write but the import's. A path that is not in the trash answers as
// an unknown one; a path that is live answers the write's conflict. The concept is answered as it stands, its
// view saying a version was stored, as a changed write's does.
func (s *Service) RestoreConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	if err := ValidatePath(conceptPath); err != nil {
		return nil, err
	}
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	p := NormalizePath(conceptPath)
	// A restore creates no bundle: an unknown slug stays unknown.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	audit := store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: store.ActionConceptRestore}
	c, err := repo.RestoreConcept(ctx, b.ID, p, audit)
	if errors.Is(err, store.ErrMoved) {
		// The base moved while the request waited at its row: nothing landed here, and the registry names the
		// database now. The restore runs there, once.
		var current *store.Bundle
		if current, repo, err = s.movedTo(ctx, b); err != nil {
			return nil, err
		}
		b = current
		c, err = repo.RestoreConcept(ctx, b.ID, p, audit)
	}
	if err != nil {
		// Wrapped, and the store's answer is still read through it: a conflict is errors.As to its type.
		return nil, fmt.Errorf("restore %s: %w", p, err)
	}
	// A path back in the store is as one a write created: the concepts whose file links to it are linked again.
	// A source rewritten or relinked while the concept was in the trash lost the edge, which its file still
	// names. A failure is a warning: the next write of the source, or the relink pass, makes it.
	m := bundleManifest(b)
	if _, err := repo.RelinkBundle(ctx, b.Slug, p, func(src store.RelinkSource) ([]store.LinkInput, error) {
		return linksOfStored(src, m)
	}); err != nil {
		s.logger.Warn("capsa: concept restored, the links into it wait for the next write of theirs or the relink pass", "path", oneLine(p), "error", oneLine(shortErr(err)))
	}
	v, err := s.view(ctx, s.storedBundleOf(ctx, slug, b), c)
	if v != nil {
		// The restore stores a version, as a changed write does: the view says so.
		v.Changed = true
	}
	return v, err
}
