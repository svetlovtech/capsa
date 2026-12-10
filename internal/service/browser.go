package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The content browser's reads of one concept beside its file (GetConcept):
// its versions and its chunks, each a page with one bound. A bundle outside
// the token's restriction answers like an unknown one, a version's content
// is one read of its own, and a chunk's text never leaves the store.

// Page sizes of a concept's versions and chunks.
const (
	DefaultPartLimit = 200
	MaxPartLimit     = 1000
)

// VersionPage is one page of a concept's versions, newest first. NextBefore
// is the lowest version shown, "" on the last page.
type VersionPage struct {
	Versions   []store.VersionSummary `json:"versions"`
	NextBefore string                 `json:"next_before,omitempty"`
}

// ChunkPage is one page of a concept's chunks, in ordinal order. NextAfter
// is the last ordinal shown, "" on the last page.
type ChunkPage struct {
	Chunks    []store.ChunkSummary `json:"chunks"`
	NextAfter string               `json:"next_after,omitempty"`
}

// partLimit is a page's size: 0 the default, anything else clamped to 1..MaxPartLimit.
func partLimit(limit int) int {
	switch limit {
	case 0:
		return DefaultPartLimit
	default:
		return min(max(limit, 1), MaxPartLimit)
	}
}

// browserConcept is the concept a browser read names: its bundle, then the concept at its normalized path.
func (s *Service) browserConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Bundle, *store.Concept, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, err
	}
	c, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, nil, fmt.Errorf("get concept: %w", err)
	}
	return b, c, nil
}

// ConceptVersions lists a concept's versions, newest first, below before
// (0: from the newest): the number, the actor, the time and the size of
// each — never the content.
func (s *Service) ConceptVersions(ctx context.Context, tok *store.Token, slug, conceptPath string, before, limit int) (*VersionPage, error) {
	_, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	lim := partLimit(limit)
	rows, err := s.repo.ListVersionsPage(ctx, c.ID, before, lim+1)
	if err != nil {
		return nil, wrap("list versions", err)
	}
	page := &VersionPage{Versions: rows}
	if len(rows) > lim {
		page.Versions, page.NextBefore = rows[:lim], strconv.Itoa(rows[lim-1].Version)
	}
	return page, nil
}

// ConceptVersion returns one version of a concept — n — as it was written:
// the content under its number, its actor and its time. A number the
// concept never had is not found.
func (s *Service) ConceptVersion(ctx context.Context, tok *store.Token, slug, conceptPath string, n int) (*store.Version, error) {
	_, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if n < 1 {
		return nil, fmt.Errorf("%w: version %d", store.ErrNotFound, n)
	}
	v, err := s.repo.GetVersion(ctx, c.ID, n)
	if err != nil {
		return nil, wrap("get version", err)
	}
	return v, nil
}

// NoVersionError says a concept has no version Asked; Latest is the version it is at. It carries
// identifiers alone, so it may go where an error goes.
type NoVersionError struct{ Asked, Latest int }

func (e *NoVersionError) Error() string {
	return fmt.Sprintf("%v: %d, the latest is %d", ErrNoVersion, e.Asked, e.Latest)
}

func (e *NoVersionError) Unwrap() error { return store.ErrNotFound }

// ErrNoVersion marks a version the concept never had.
var ErrNoVersion = errors.New("capsa: no such version")

// ConceptAtVersion is a concept with the file of one of its versions: every field is the concept's as
// it stands, and Content is what version n wrote. A version the concept never had is a NoVersionError,
// which is not found; so is a concept that is not there. The file is answered, so it is a direct read.
func (s *Service) ConceptAtVersion(ctx context.Context, tok *store.Token, slug, conceptPath string, n int) (*ConceptView, error) {
	v, err := s.versionFile(ctx, tok, slug, conceptPath, n)
	if err != nil {
		return nil, err
	}
	s.CountRead(v)
	return v, nil
}

// versionFile is ConceptAtVersion without the count.
func (s *Service) versionFile(ctx context.Context, tok *store.Token, slug, conceptPath string, n int) (*ConceptView, error) {
	b, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if n < 1 {
		return nil, &NoVersionError{Asked: n, Latest: c.Version}
	}
	old, err := s.repo.GetVersion(ctx, c.ID, n)
	if errors.Is(err, store.ErrNotFound) {
		return nil, &NoVersionError{Asked: n, Latest: c.Version}
	}
	if err != nil {
		return nil, wrap("get version", err)
	}
	v, err := s.view(ctx, b, c)
	if err != nil {
		return nil, err
	}
	v.Content = old.Content
	return v, nil
}

// SectionView is one section of a concept's file as a read answers it. Found is false when the name
// addresses no section: Headings are the body's headings then. They go in an answer and never in an
// error: a heading is content.
type SectionView struct {
	Found    bool
	Heading  string   // the heading as the file writes it
	Next     string   // the heading that follows, "" at the last
	Content  string   // the text under the heading, up to the next heading, as the file holds it
	Headings []string // the body's headings, top to bottom, each once
}

// ConceptSection is a concept and one section of its file: the text under the heading the name
// addresses, as a section edit addresses one. n is the version read, 0 the latest. A name that
// addresses several sections is invalid. A Task's section is read like any other's. A section the
// file has is a direct read; one it has not is none — its headings are named, and no text is answered.
func (s *Service) ConceptSection(ctx context.Context, tok *store.Token, slug, conceptPath, section string, n int) (*ConceptView, *SectionView, error) {
	v, sec, err := s.ReadFile(ctx, tok, slug, conceptPath, section, n)
	if err != nil {
		return nil, nil, err
	}
	if sec.Found {
		s.CountRead(v)
	}
	return v, sec, nil
}

// ReadFile is the file a door is asked for, and it counts nothing: the latest file, that of version
// n, or the section the name addresses of either (Found false, with the headings, when the name
// addresses none). The door counts the read with CountRead once it answers, so a call refused on what
// it read — memory_get's offset past the end — is no read.
func (s *Service) ReadFile(ctx context.Context, tok *store.Token, slug, conceptPath, section string, n int) (*ConceptView, *SectionView, error) {
	v, err := s.fileAt(ctx, tok, slug, conceptPath, n)
	if err != nil {
		return nil, nil, err
	}
	if section == "" {
		return v, nil, nil
	}
	sec, err := sectionOf(v.Content, section)
	if err != nil {
		return nil, nil, err
	}
	return v, sec, nil
}

// fileAt is the concept with its latest file (n 0) or that of version n.
func (s *Service) fileAt(ctx context.Context, tok *store.Token, slug, conceptPath string, n int) (*ConceptView, error) {
	if n > 0 {
		return s.versionFile(ctx, tok, slug, conceptPath, n)
	}
	return s.GetConcept(ctx, tok, slug, conceptPath)
}

// sectionOf is the section a name addresses in a file, and the file's headings when it addresses none.
func sectionOf(content, name string) (*SectionView, error) {
	_, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return nil, ErrInvalidConcept
	}
	o := okf.SplitSections(body)
	i, _, err := addressedSection(o, name)
	if _, missing := errors.AsType[*SectionNotFoundError](err); missing {
		return &SectionView{Headings: headingsOf(o)}, nil
	}
	if err != nil {
		return nil, err
	}
	sec := o.At(i)
	next := ""
	if i+1 < o.Len() {
		next = o.At(i + 1).Title
	}
	return &SectionView{Found: true, Heading: sec.Title, Next: next, Content: body[sec.Start+sec.HeadingLen : o.End(i)]}, nil
}

// headingsOf lists the headings of a body as a caller names them, each once.
func headingsOf(o *okf.Outline) []string {
	var out []string
	for _, bc := range o.Breadcrumbs() {
		if !slices.Contains(out, bc) {
			out = append(out, bc)
		}
	}
	return out
}

// ConceptChunks lists a concept's chunks in ordinal order after the ordinal
// after (−1: from the first): the place, the heading, the size of the text,
// a hash of the heading and the text, and the state of the vector — the
// model that made it, or pending.
func (s *Service) ConceptChunks(ctx context.Context, tok *store.Token, slug, conceptPath string, after, limit int) (*ChunkPage, error) {
	_, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	lim := partLimit(limit)
	rows, err := s.repo.ListChunksOf(ctx, c.ID, max(after, -1), lim+1, s.chunkIdentity())
	if err != nil {
		return nil, wrap("list chunks", err)
	}
	page := &ChunkPage{Chunks: rows}
	if len(rows) > lim {
		page.Chunks, page.NextAfter = rows[:lim], strconv.Itoa(rows[lim-1].Ord)
	}
	return page, nil
}

// LeaseFact is the lease on a task as the reader shows it: who holds it,
// since when and until when, and whether it still runs — on the server's
// clock, read in the same request as the lease. The holder is a name.
type LeaseFact struct {
	Holder    string    `json:"holder"`
	ClaimedAt time.Time `json:"claimed_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Live      bool      `json:"live"`
}

// ConceptLease answers the lease on a concept that is a task — nil when
// none sits on it. A lease that ran out is answered too, with Live false. A
// concept that is not a task is not found: only a task is claimed.
func (s *Service) ConceptLease(ctx context.Context, tok *store.Token, slug, conceptPath string) (*LeaseFact, error) {
	_, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if c.Type != okf.TaskType {
		return nil, fmt.Errorf("%w: %s is not a task", store.ErrNotFound, c.Path)
	}
	lease, ok, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, wrap("get task lease", err)
	}
	if !ok {
		return nil, nil
	}
	return &LeaseFact{Holder: lease.Holder, ClaimedAt: lease.ClaimedAt, ExpiresAt: lease.LeaseUntil, Live: lease.Live}, nil
}
