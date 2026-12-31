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
	// Source is the concept's when it is a Document with a source (DocumentSource): the hash and the reader
	// as the server parsed the frontmatter. Absent on any other concept and on a version's answer, and
	// never null.
	Source *conceptSource `json:"source,omitempty"`
	// Reads is the concept's counts of use, on a direct read at a door alone (OpenConcept, Opened);
	// absent on the reads the server makes on its own, which count nothing.
	Reads *Reads `json:"reads,omitempty"`
	// id is the concept's id in the store, for the service's own reads of a
	// concept it just answered. Never answered.
	id int64
	// base is the store of the concept's base, for the service's own reads of a concept it just answered
	// (Opened, NearEdges). Nil on a view made by hand, which reads the home's.
	base store.Store
	// Changed says whether the write that returns this view stored a new
	// version. False for a write that changed nothing, which is a success, and
	// an agent must see it as one. A read leaves it empty.
	Changed bool `json:"changed,omitempty"`
	// Created says whether the write that returns this view made the path: true of a create, false of
	// an update and of a write that changed nothing. Never answered — a tool's answer says it where
	// it belongs.
	Created bool `json:"-"`
	// BundleCreated says whether the write that returns this view made the bundle too: it stood nowhere before
	// the write. Never answered — a tool's answer says it where it belongs.
	BundleCreated bool `json:"-"`
	// Assignee is a Task's addressee as the store keeps it — the login of an account of the installation — and
	// empty when the concept is no task or is addressed to nobody. Never answered — a task tool's answer says
	// it where it belongs, as a row of task_list does; every write answers through view, so the view of a write
	// carries the addressee the write stored.
	Assignee string `json:"-"`
	// Receipt is a Task's answer to its assign as its file names it — seen, or declined — and empty without one;
	// ReceiptReason is why it was declined, with a decline alone. Read from the file at the view, never a column.
	// Never answered — a task tool's answer says it where it belongs.
	Receipt       string `json:"-"`
	ReceiptReason string `json:"-"`
	// Dangling is the paths the links of the stored file name that lead nowhere — no concept of the base stands at
	// them — as the relink pass resolves them; nil when every link resolves. Never answered — a tool's answer says
	// it where it belongs.
	Dangling []string `json:"-"`
}

func (s *Service) view(ctx context.Context, b *store.Bundle, c *store.Concept) (*ConceptView, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	nb, err := repo.ListNeighbors(ctx, c.ID)
	if err != nil {
		return nil, fmt.Errorf("neighbors of %s: %w", c.Path, err)
	}
	stale := c.StaleMalformed || (c.StaleAfter != nil && !time.Now().Before(*c.StaleAfter))
	receipt, receiptReason := receiptOf(c.Frontmatter)
	if c.Type != okf.TaskType {
		receipt, receiptReason = "", ""
	}
	return &ConceptView{Bundle: b.Slug, Path: c.Path, Type: c.Type, Title: c.Title, Description: shownDescription(c.Description, c.Body),
		Tags: c.Tags, Status: c.Status, TrustTier: c.TrustTier, Stale: stale, StaleAfter: c.StaleAfter,
		SupersededBy: c.SupersededBy, Version: c.Version, Content: c.Content, Neighbors: nb,
		Source: sourceAnswered(c), Assignee: c.Assignee, Receipt: receipt, ReceiptReason: receiptReason, id: c.ID, base: repo}, nil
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
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	c, err := repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	return s.view(ctx, b, c)
}

// LinksPage is one page of what is linked to a concept: the concepts one edge away — each with its
// path, title, type, the kind of its link and whether it leaves the concept or reaches it — how many
// the direction names before the page, and whether a page follows.
type LinksPage struct {
	Links   []store.Neighbor `json:"links"`
	Total   int              `json:"total"`
	HasMore bool             `json:"has_more"`
}

// ConceptLinks is one page of a concept's links, both ways or one — a direction not given is both —
// after the position a cursor names: no content is answered, and nothing is counted — a link is
// neither a read of a concept nor a show of its text. The order and the position are the store's
// (ListLinks). An unknown concept, and a base the token may not read, answer as GetConcept answers
// them.
func (s *Service) ConceptLinks(ctx context.Context, tok *store.Token, slug, conceptPath string, dir store.LinkDirection, after *store.LinkPos, limit int) (*LinksPage, error) {
	if dir == "" {
		dir = store.LinksBoth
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
	c, err := repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	rows, total, err := repo.ListLinks(ctx, c.ID, dir, after, limit+1)
	if err != nil {
		return nil, fmt.Errorf("links of %s: %w", c.Path, err)
	}
	page := &LinksPage{Links: rows, Total: total}
	if len(rows) > limit {
		page.Links, page.HasMore = rows[:limit], true
	}
	return page, nil
}

// OpenConcept is a direct read at the HTTP doors — the GET of one concept on either: the concept
// with its reads, the opening counted. memory_get counts its own opening through Opened, once the
// call is one it answers. The reads the server makes on its own go through GetConcept and count
// nothing. A door that answers an inspected read goes through InspectConcept.
func (s *Service) OpenConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	v, err := s.GetConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	s.Opened(ctx, v)
	return v, nil
}

// InspectConcept is a direct read that is a look, not a use: the concept with its reads as they
// stand, no opening counted — the read of a curation that judges a bundle without skewing the
// lists it sorts by. Every check is made as on any read: a foreign bundle answers as an unknown one.
func (s *Service) InspectConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*ConceptView, error) {
	v, err := s.GetConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	s.Inspected(ctx, v)
	return v, nil
}

// Opened answers the view with its concept's reads — this opening among them — and counts the
// opening. A door calls it once its read is one it answers: every check is made, so a refused
// request never reaches it. A failure of the count or of the read of the counts leaves the concept
// answered, without its reads.
func (s *Service) Opened(ctx context.Context, v *ConceptView) {
	s.CountOpened(ctx, v)
	s.Inspected(ctx, v)
}

// CountOpened counts the opening alone and answers nothing: the view's reads stand as they were. For a caller
// that will not answer the counts — an entry of a list whose projection leaves the reads out — so the read of
// the counts Opened makes is not made for an answer that leaves them out. A failure of the count is the
// count's own log line.
func (s *Service) CountOpened(ctx context.Context, v *ConceptView) {
	s.countReads(ctx, s.storeOfView(v), []store.ReadDelta{{ConceptID: v.id, Opened: 1}})
}

// Inspected answers the view with its concept's reads as they stand: an inspected read counts no
// opening and moves no stamp. A failure of the read of the counts leaves the concept answered,
// without its reads.
func (s *Service) Inspected(ctx context.Context, v *ConceptView) {
	reads, err := s.storeOfView(v).ConceptReads(ctx, []int64{v.id})
	if err != nil {
		s.logger.Warn("capsa: concept reads not answered", "error", err)
		return
	}
	r := readsOf(reads[v.id])
	v.Reads = &r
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
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	concepts, err := repo.ListConcepts(ctx, b.Slug, NormalizePath(prefix), includeNotCurrent)
	if err != nil {
		return nil, wrap("list concepts", err)
	}
	showDescriptions(concepts)
	return concepts, nil
}

// Page sizes of a bundle listing.
const (
	defaultListLimit = 200
	maxListLimit     = 1000
)

// ConceptPage is one page of a bundle's concepts, in path order. NextCursor
// is the path of the last concept of the page, and empty on the last page.
type conceptPage struct {
	Concepts   []store.ConceptSummary `json:"concepts"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}

// ListConceptsPage lists up to limit concepts of a bundle under a prefix, in
// path order, starting after cursor (the path the previous page ended at).
// where keeps the concepts whose frontmatter carries every named key with
// the value as its scalar text; nil is no filter. limit 0 is defaultListLimit;
// anything else is clamped to 1..MaxListLimit.
func (s *Service) ListConceptsPage(ctx context.Context, tok *store.Token, slug, prefix, cursor string, where map[string]string, limit int, includeNotCurrent bool) (*conceptPage, error) {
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
	switch limit {
	case 0:
		limit = defaultListLimit
	default:
		limit = min(max(limit, 1), maxListLimit)
	}
	rows, err := repo.ListConceptsPage(ctx, b.Slug, NormalizePath(prefix), cursor, where, limit+1, includeNotCurrent)
	if err != nil {
		return nil, wrap("list concepts", err)
	}
	showDescriptions(rows)
	page := &conceptPage{Concepts: rows}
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
// the bundle, with no reserved filename and no dot-path. It is judged twice:
// as it is written, the slashes around it taken off, and in its normal form —
// the form it is stored under. A hidden segment is held out in either, so
// `a/.md.md` — `a/.md` once normalized, `a` a second time — is never a
// concept's path: a path is never normalized again to be judged.
func validatePath(p string) error {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: absolute", ErrInvalidPath)
	}
	if err := validKey(strings.Trim(p, "/")); err != nil {
		return err
	}
	return validKey(NormalizePath(p))
}

// validKey judges a path as it stands — never normalized again.
func validKey(p string) error {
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
// The error names the path and, through okf.YAMLReason alone, the parser's problem: a line number and a
// problem, never a value — the parser's own message may quote the file, and is read nowhere else.
var errMalformedFrontmatter = errors.New("capsa: frontmatter does not parse")

// yamlColonSpaceAdvice follows the scanner's problem of a plain value holding a colon-space unquoted —
// the rule the row of OKF-E001 in docs/lint.md writes once.
const yamlColonSpaceAdvice = " - quote a value holding a colon-space or a hash"

// yamlReason is the parser's problem as the error carries it: the problem, the advice after the one
// of a colon-space, and nothing when the parser's words quote a value or are not its own.
func yamlReason(err error) string {
	reason := okf.YAMLReason(err)
	if reason == okf.YAMLProblemMappingValues {
		reason += yamlColonSpaceAdvice
	}
	return reason
}

// parse reads a concept file; a file without a type is ErrInvalidConcept.
func parse(p, content string) (*okf.Concept, error) {
	c, err := okf.ParseConcept(p, path.Dir(p), []byte(content))
	if errors.Is(err, okf.ErrNotConcept) {
		return nil, fmt.Errorf("%w: frontmatter needs a non-empty `type`", ErrInvalidConcept)
	}
	if err != nil {
		if reason := yamlReason(err); reason != "" {
			return nil, fmt.Errorf("%w: %s: %s", errMalformedFrontmatter, p, reason)
		}
		return nil, fmt.Errorf("%w: %s", errMalformedFrontmatter, p)
	}
	return c, nil
}
