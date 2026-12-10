package service

// Concepts as they are read: the view, a listing, a page, the path rules and the parse of a file

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/usage"
	"github.com/svetlovtech/capsa/okf"
)

// ConceptView is a concept as the API and MCP return it.
type ConceptView struct {
	Bundle       string           `json:"bundle"`
	Path         string           `json:"path"`
	Type         string           `json:"type"`
	Title        string           `json:"title"`
	Description  string           `json:"description"`
	Tags         []string         `json:"tags,omitempty"`
	Status       string           `json:"status"`
	TrustTier    string           `json:"trust_tier"`
	Stale        bool             `json:"stale"`
	StaleAfter   *time.Time       `json:"stale_after,omitempty"`
	SupersededBy string           `json:"superseded_by,omitempty"`
	Version      int              `json:"version"`
	Content      string           `json:"content"`
	Neighbors    []store.Neighbor `json:"neighbors,omitempty"`
	// id is the concept's id in the graph, for the service's own reads of a
	// concept it just answered. Never answered.
	id int64
	// reads is the concept's figures and its last read, for the doors that
	// answer them (the API's views). The tool's output does not carry them.
	reads store.Reads
	// Changed says whether the write that returns this view stored a new
	// version. False for a write that changed nothing, which is a success, and
	// an agent must see it as one. A read leaves it empty.
	Changed bool `json:"changed,omitempty"`
}

func (s *Service) view(ctx context.Context, b *store.Bundle, c *store.Concept) (*ConceptView, error) {
	nb, err := s.repo.ListNeighbors(ctx, c.ID)
	if err != nil {
		return nil, fmt.Errorf("neighbors of %s: %w", c.Path, err)
	}
	stale := c.StaleMalformed || (c.StaleAfter != nil && !time.Now().Before(*c.StaleAfter))
	return &ConceptView{Bundle: b.Slug, Path: c.Path, Type: c.Type, Title: c.Title, Description: c.Description,
		Tags: c.Tags, Status: c.Status, TrustTier: c.TrustTier, Stale: stale, StaleAfter: c.StaleAfter,
		SupersededBy: c.SupersededBy, Version: c.Version, Content: c.Content, Neighbors: nb, id: c.ID, reads: c.Reads}, nil
}

// GetConcept returns a concept.
func (s *Service) GetConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	return s.view(ctx, b, c)
}

// ReadConcept is GetConcept as a direct read: a `GET` of one concept on an
// HTTP door. The concept's figure of direct reads grows by one, through the
// meter; a read that is refused counts nothing.
func (s *Service) ReadConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	v, err := s.GetConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	s.CountRead(v)
	return v, nil
}

// ReadsOf is the view's reads, for a door that answers them beside the file.
func (v *ConceptView) ReadsOf() store.Reads { return v.reads }

// CountRead is a direct read of a concept the service just answered:
// memory_get's, whatever part of the file it asked for. An id and a count,
// never a text.
func (s *Service) CountRead(v *ConceptView) {
	s.cfg.Meter.Read(usage.Read{ConceptID: v.id, Direct: 1})
}

// The errors of a listing by use.
var (
	// ErrInvalidSort marks a sort that names neither figure.
	ErrInvalidSort = errors.New("capsa: unknown sort (reads or opened)")
	// ErrInvalidOrder marks an order that is neither asc nor desc.
	ErrInvalidOrder = errors.New("capsa: unknown order (asc or desc)")
	// ErrInvalidUseFilter marks both filters asked for at once.
	ErrInvalidUseFilter = errors.New("capsa: one filter of a listing by use, unread or unopened")
)

// UseQuery is how a listing's order and filters are asked for. Sort is the
// figure ordered by (reads: what a search answered; opened: the direct reads),
// Order asc or desc (desc when absent); Unread keeps the concepts no search
// answered and nobody opened, Unopened those a search answered and nobody
// opened. The ties are by path. Without any of them the listing is in path
// order, each row with its reads.
type UseQuery struct {
	Sort     string
	Order    string
	Unread   bool
	Unopened bool
}

// byUse says the listing is ordered by a figure.
func (q UseQuery) byUse() bool { return q.Sort != "" || q.Order != "" || q.Unread || q.Unopened }

// storeQuery validates the query: an absent sort is reads when the order or a
// filter is asked for.
func (q UseQuery) storeQuery(includeNotCurrent bool) (store.UseQuery, error) {
	sq := store.UseQuery{IncludeNotCurrent: includeNotCurrent, Desc: true, Unread: q.Unread, Unopened: q.Unopened}
	if q.Unread && q.Unopened {
		return sq, ErrInvalidUseFilter
	}
	switch q.Sort {
	case "":
		if q.Order != "" || q.Unread || q.Unopened {
			sq.Sort = store.UseByReads
		}
	case string(store.UseByReads), string(store.UseByOpened):
		sq.Sort = store.UseSort(q.Sort)
	default:
		return sq, fmt.Errorf("%w: %q", ErrInvalidSort, q.Sort)
	}
	switch q.Order {
	case "":
	case "asc":
		sq.Desc = false
	case "desc":
	default:
		return sq, fmt.Errorf("%w: %q", ErrInvalidOrder, q.Order)
	}
	return sq, nil
}

// ListConceptUse lists the concepts of a bundle under a prefix, each with its
// reads: in path order, or — asked for a figure, an order or a filter — every
// one of them ordered by the figure (ListConceptsByUse). A listing counts no
// read.
func (s *Service) ListConceptUse(ctx context.Context, tok *store.Token, slug, prefix string, includeNotCurrent bool, q UseQuery) ([]store.ConceptUse, error) {
	sq, err := q.storeQuery(includeNotCurrent)
	if err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	if !q.byUse() {
		rows, err := s.repo.ListConceptUsePage(ctx, b.Slug, NormalizePath(prefix), "", 0, includeNotCurrent)
		return rows, wrap("list concepts", err)
	}
	// The prefix is the store's: it reads the concepts under it and no other, before it orders them.
	sq.Prefix = NormalizePath(prefix)
	rows, err := s.repo.ListConceptsByUse(ctx, b.Slug, sq)
	if err != nil {
		return nil, wrap("list concepts by use", err)
	}
	if prefix == "" {
		return rows, nil
	}
	return slices.DeleteFunc(rows, func(u store.ConceptUse) bool { return !strings.HasPrefix(u.Path, NormalizePath(prefix)) }), nil
}

// BundleReadCounts is what a bundle's concepts were asked for: how many no
// search answered and nobody opened (NeverReturned), and how many a search
// answered and nobody opened (ReturnedNeverOpened). Among the concepts a
// search answers by default.
type BundleReadCounts struct {
	Slug                string `json:"slug"`
	NeverReturned       int64  `json:"never_returned"`
	ReturnedNeverOpened int64  `json:"returned_never_opened"`
}

// BundleReadsOf is a bundle's two counts (BundleReadCounts). A bundle that is
// not there answers ErrNoBundle.
func (s *Service) BundleReadsOf(ctx context.Context, slug string) (*BundleReadCounts, error) {
	if _, err := s.bundle(ctx, slug); err != nil {
		return nil, err
	}
	never, neverOpened, err := s.repo.ReadCounts(ctx, slug)
	if err != nil {
		return nil, wrap("read counts", err)
	}
	return &BundleReadCounts{Slug: slug, NeverReturned: never, ReturnedNeverOpened: neverOpened}, nil
}

// ListConcepts lists the concepts of a bundle under a prefix.
func (s *Service) ListConcepts(ctx context.Context, tok *store.Token, slug, prefix string, includeNotCurrent bool) ([]store.ConceptSummary, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	concepts, err := s.repo.ListConcepts(ctx, b.Slug, NormalizePath(prefix), includeNotCurrent)
	return concepts, wrap("list concepts", err)
}

// Page sizes of a bundle listing.
const (
	DefaultListLimit = 200
	MaxListLimit     = 1000
)

// ConceptPage is one page of a bundle's concepts, in path order. NextCursor
// is the path of the last concept of the page, and empty on the last page.
type ConceptPage struct {
	Concepts   []store.ConceptSummary `json:"concepts"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}

// ListConceptsPage lists up to limit concepts of a bundle under a prefix, in
// path order, starting after cursor (the path the previous page ended at).
// limit 0 is DefaultListLimit; anything else is clamped to 1..MaxListLimit.
func (s *Service) ListConceptsPage(ctx context.Context, tok *store.Token, slug, prefix, cursor string, limit int, includeNotCurrent bool) (*ConceptPage, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	switch limit {
	case 0:
		limit = DefaultListLimit
	default:
		limit = min(max(limit, 1), MaxListLimit)
	}
	rows, err := s.repo.ListConceptsPage(ctx, b.Slug, NormalizePath(prefix), cursor, limit+1, includeNotCurrent)
	if err != nil {
		return nil, wrap("list concepts", err)
	}
	page := &ConceptPage{Concepts: rows}
	if len(rows) > limit {
		page.Concepts, page.NextCursor = rows[:limit], rows[limit-1].Path
	}
	return page, nil
}

// NormalizePath strips the ".md" suffix and slashes around a concept path.
func NormalizePath(p string) string {
	return strings.Trim(strings.TrimSuffix(strings.TrimSpace(p), ".md"), "/")
}

// ValidatePath reports whether p can be a concept id: a relative path inside
// the bundle, with no reserved filename and no dot-path.
func ValidatePath(p string) error {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: absolute", ErrInvalidPath)
	}
	p = NormalizePath(p)
	if p == "" {
		return fmt.Errorf("%w: empty", ErrInvalidPath)
	}
	switch {
	case strings.HasPrefix(p, "../") || p == ".." || slices.Contains(strings.Split(p, "/"), ".."):
		return fmt.Errorf("%w: escapes the bundle", ErrInvalidPath)
	case len(p) > 500:
		return fmt.Errorf("%w: too long", ErrInvalidPath)
	}
	if !okf.IsConceptFile(p + ".md") {
		return fmt.Errorf("%w: reserved or hidden", ErrInvalidPath)
	}
	return nil
}

// ErrMalformedFrontmatter marks frontmatter that does not parse as YAML.
// The parser's own message may quote the file, so it is never part of the
// error: the error names the path, nothing more.
var ErrMalformedFrontmatter = errors.New("capsa: frontmatter does not parse")

// parse reads a concept file; a file without a type is ErrInvalidConcept.
func parse(p, content string) (*okf.Concept, error) {
	c, err := okf.ParseConcept(p, path.Dir(p), []byte(content))
	if errors.Is(err, okf.ErrNotConcept) {
		return nil, fmt.Errorf("%w: frontmatter needs a non-empty `type`", ErrInvalidConcept)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrMalformedFrontmatter, p)
	}
	return c, nil
}
