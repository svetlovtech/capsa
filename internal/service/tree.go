package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrInvalidDepth marks a depth asked of a bundle's tree that is not a number from 1 to store.TreeMaxDepth.
var ErrInvalidDepth = errors.New("capsa: the depth is not from 1 to 8")

// BundleTree is the tree of the bundle slug as a screen shows it: the folder prefix asked and the levels under it,
// up to the depth asked, each with the count of the documents under it and their bytes — identifiers and numbers
// alone, never a content. The prefix and the cursor stand under the path's grammar and the depth is 1 to
// store.TreeMaxDepth; all three are refused before anything is read. The page is at most store.TreeLimit rows, and
// the token's restriction holds as on every read: a bundle the token may not read answers as an unknown one. The
// read is the store's one statement.
func (s *Service) BundleTree(ctx context.Context, tok *store.Token, slug string, q store.TreeQuery) (*store.Tree, error) {
	if q.Prefix = strings.Trim(q.Prefix, "/"); q.Prefix != "" {
		if err := ValidatePath(q.Prefix); err != nil {
			return nil, fmt.Errorf("%w: the prefix %q", err, q.Prefix)
		}
		q.Prefix += "/"
	}
	if q.After != "" && q.After != "/" { // "/" is the root's row, a cursor like any other
		if err := ValidatePath(strings.Trim(q.After, "/")); err != nil {
			return nil, fmt.Errorf("%w: the cursor %q", err, q.After)
		}
	}
	if q.Depth < 1 || q.Depth > store.TreeMaxDepth {
		return nil, fmt.Errorf("%w: %d", ErrInvalidDepth, q.Depth)
	}
	if q.Limit <= 0 || q.Limit > store.TreeLimit {
		q.Limit = store.TreeLimit
	}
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
	tree, err := repo.BundleTree(ctx, b.Slug, q)
	if err != nil {
		return nil, fmt.Errorf("the tree of %s: %w", slug, err)
	}
	return tree, nil
}
