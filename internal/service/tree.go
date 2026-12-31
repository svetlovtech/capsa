package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// ErrInvalidDepth marks a depth asked of a bundle's tree that is not a number from 1 to store.TreeMaxDepth, and
// ErrInvalidLimit a page asked over store.TreeLimit rows.
var (
	ErrInvalidDepth = errors.New("capsa: the depth is not from 1 to 8")
	ErrInvalidLimit = errors.New("capsa: the page is over 500 rows")
)

// BundleTree is the tree of the bundle slug as a screen shows it: the folder prefix asked and the levels under it,
// up to the depth asked, each with the count of the documents under it and their bytes — identifiers and numbers
// alone, never a content. The prefix and the cursor stand under a folder's grammar — the path's, with no
// reserved filename: a folder may be called `log` or `index` — and the cursor is a prefix as a page answers it,
// a slash at its end or "/" for the root; the depth is 1 to store.TreeMaxDepth. All three are refused before
// anything is read, a cursor of another shape included: never the first page again. The page is at most
// store.TreeLimit rows — a limit over it is refused as a depth over the bound is, before anything is read — and
// the token's restriction holds as on every read: a bundle the token may not read
// answers as an unknown one. The read is the store's one statement.
func (s *Service) BundleTree(ctx context.Context, tok *store.Token, slug string, q store.TreeQuery) (*store.Tree, error) {
	if q.Prefix = strings.Trim(q.Prefix, "/"); q.Prefix != "" {
		if err := validFolder(q.Prefix); err != nil {
			return nil, fmt.Errorf("%w: the prefix %q", err, q.Prefix)
		}
		q.Prefix += "/"
	}
	if q.After != "" && q.After != "/" { // "/" is the root's row, a cursor like any other
		q.After = strings.TrimLeft(q.After, "/")
		if !strings.HasSuffix(q.After, "/") {
			return nil, fmt.Errorf("%w: the cursor %q is not a prefix a page answers", ErrInvalidPath, q.After)
		}
		if err := validFolder(strings.TrimSuffix(q.After, "/")); err != nil {
			return nil, fmt.Errorf("%w: the cursor %q", err, q.After)
		}
	}
	if q.Depth < 1 || q.Depth > store.TreeMaxDepth {
		return nil, fmt.Errorf("%w: %d", ErrInvalidDepth, q.Depth)
	}
	if q.Limit > store.TreeLimit {
		return nil, fmt.Errorf("%w: %d", ErrInvalidLimit, q.Limit)
	}
	if q.Limit <= 0 {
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

// validFolder judges a folder of a bundle's tree — the prefix asked, or the one a cursor names — as a concept's
// path is judged (validatePath): inside the bundle, not too long, no empty or hidden segment. Never by a reserved
// filename: `index` and `log` are names a document cannot carry (§3.1), and a folder can — `log/child` is a
// document, and `log/` is its folder in the tree.
func validFolder(p string) error {
	if p == "" {
		return fmt.Errorf("%w: empty", ErrInvalidPath)
	}
	switch {
	case strings.HasPrefix(p, "../") || p == ".." || slices.Contains(strings.Split(p, "/"), ".."):
		return fmt.Errorf("%w: escapes the bundle", ErrInvalidPath)
	case len(p) > 500:
		return fmt.Errorf("%w: too long", ErrInvalidPath)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("%w: reserved or hidden", ErrInvalidPath)
		}
	}
	return nil
}

// BundleMap is the map of the bundle slug as a screen shows its layout: the root and the folders under it,
// down to store.MapDepth, each with the count of the documents under it, their types and the day of the last
// write among them — identifiers, counts and dates alone, never a content. The depth is the store's own, so
// nothing is asked and nothing is refused but the bundle. The token's restriction holds as on every read: a
// bundle the token may not read answers as an unknown one. The read is the store's one statement.
func (s *Service) BundleMap(ctx context.Context, tok *store.Token, slug string) (*store.Map, error) {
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
	m, err := repo.BundleMap(ctx, b.Slug, store.MapDepth)
	if err != nil {
		return nil, fmt.Errorf("the map of %s: %w", slug, err)
	}
	return m, nil
}
