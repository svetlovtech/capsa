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

// browserConcept is the concept a browser read names: its bundle, the store of its base, then the concept at
// its normalized path — read there.
func (s *Service) browserConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Bundle, store.Store, *store.Concept, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, nil, err
	}
	c, err := repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("get concept: %w", err)
	}
	return b, repo, c, nil
}

// ConceptVersions lists a concept's versions, newest first, below before
// (0: from the newest): the number, the actor, the time and the size of
// each — never the content.
func (s *Service) ConceptVersions(ctx context.Context, tok *store.Token, slug, conceptPath string, before, limit int) (*VersionPage, error) {
	_, repo, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	lim := partLimit(limit)
	rows, err := repo.ListVersionsPage(ctx, c.ID, before, lim+1)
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
	_, repo, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if n < 1 {
		return nil, fmt.Errorf("%w: version %d", store.ErrNotFound, n)
	}
	v, err := repo.GetVersion(ctx, c.ID, n)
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
// which is not found; so is a concept that is not there.
func (s *Service) ConceptAtVersion(ctx context.Context, tok *store.Token, slug, conceptPath string, n int) (*ConceptView, error) {
	b, repo, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if n < 1 {
		return nil, &NoVersionError{Asked: n, Latest: c.Version}
	}
	old, err := repo.GetVersion(ctx, c.ID, n)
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
	// The answer is a version's: the source is named of the concept's current file alone.
	v.Source = nil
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
// addresses several sections is invalid. A Task's section is read like any other's.
func (s *Service) ConceptSection(ctx context.Context, tok *store.Token, slug, conceptPath, section string, n int) (*ConceptView, *SectionView, error) {
	v, err := s.fileAt(ctx, tok, slug, conceptPath, n)
	if err != nil {
		return nil, nil, err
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
		return s.ConceptAtVersion(ctx, tok, slug, conceptPath, n)
	}
	return s.GetConcept(ctx, tok, slug, conceptPath)
}

// sectionOf is the section a name addresses in a file, and the file's headings when it addresses none.
func sectionOf(content, name string) (*SectionView, error) {
	o, body, err := bodyOutline(content)
	if err != nil {
		return nil, err
	}
	i, _, err := addressedSection(o, name)
	if _, missing := errors.AsType[*SectionNotFoundError](err); missing {
		return &SectionView{Headings: headingsOf(o)}, nil
	}
	if err != nil {
		return nil, err
	}
	return sectionView(o, body, i), nil
}

// bodyOutline is a file's body cut at its headings: the one reading of a heading that a section read
// and an outline share. A file that carries no frontmatter is invalid.
func bodyOutline(content string) (*okf.Outline, string, error) {
	_, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return nil, "", ErrInvalidConcept
	}
	return okf.SplitSections(body), body, nil
}

// sectionView is section i of a cut body as a read answers it: its heading, the heading that follows
// and its text, up to the next heading of any level.
func sectionView(o *okf.Outline, body string, i int) *SectionView {
	sec := o.At(i)
	next := ""
	if i+1 < o.Len() {
		next = o.At(i + 1).Title
	}
	return &SectionView{Found: true, Heading: sec.Title, Next: next, Content: textUnderHeading(o, body, i)}
}

// textUnderHeading is a section's text in a cut body: from the end of its heading line to the next heading
// of any level. An outline sizes a section by it, so its figure is the length a read of that section
// answers.
func textUnderHeading(o *okf.Outline, body string, i int) string {
	sec := o.At(i)
	return body[sec.Start+sec.HeadingLen : o.End(i)]
}

// OutlineEntry is one heading of a file's outline: the heading as the file writes it, its level — the
// count of its hashes — and the size in bytes of its section's text, which is the length a read of that
// section answers.
type OutlineEntry struct {
	Heading string `json:"heading"`
	Level   int    `json:"level"`
	Bytes   int    `json:"bytes"`
}

// ConceptOutline is a concept and the outline of its file: its headings in their order, each with its
// level and the size of its section's text. A section named narrows the outline to the headings under
// it, to the next heading of its level or above, and is answered as ConceptSection answers one, found
// or not; without one, the section is nil. n is the version read, 0 the latest. The outline and a
// section read are one reading of a heading: what the one lists the other matches, at the size the
// other answers.
func (s *Service) ConceptOutline(ctx context.Context, tok *store.Token, slug, conceptPath, section string, n int) (*ConceptView, *SectionView, []OutlineEntry, error) {
	v, err := s.fileAt(ctx, tok, slug, conceptPath, n)
	if err != nil {
		return nil, nil, nil, err
	}
	sec, outline, err := fileOutline(v.Content, section)
	return v, sec, outline, err
}

// fileOutline is the outline of a file and, when a section is named, that section as sectionOf answers
// it: both from one cut of the body. Without a section, every heading of the body; with one, the
// headings under it, in their order, up to the heading that closes it. A body without a heading
// answers no entries, never an error.
func fileOutline(content, section string) (*SectionView, []OutlineEntry, error) {
	o, body, err := bodyOutline(content)
	if err != nil {
		return nil, nil, err
	}
	under := -1
	if section != "" {
		i, _, err := addressedSection(o, section)
		if _, missing := errors.AsType[*SectionNotFoundError](err); missing {
			return &SectionView{Headings: headingsOf(o)}, nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		under = i
	}
	var outline []OutlineEntry
	for i := under + 1; i < o.Len(); i++ {
		sec := o.At(i)
		if sec.Level == 0 {
			continue // the text before the first heading is no heading
		}
		if under >= 0 && sec.Level <= o.At(under).Level {
			break // the next heading of the section's level or above
		}
		outline = append(outline, OutlineEntry{Heading: sec.Title, Level: sec.Level, Bytes: len(textUnderHeading(o, body, i))})
	}
	if under < 0 {
		return nil, outline, nil
	}
	return sectionView(o, body, under), outline, nil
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
	_, repo, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	lim := partLimit(limit)
	rows, err := repo.ListChunksOf(ctx, c.ID, max(after, -1), lim+1, s.chunkIdentity())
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
	_, repo, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if c.Type != okf.TaskType {
		return nil, fmt.Errorf("%w: %s is not a task", store.ErrNotFound, c.Path)
	}
	lease, ok, err := repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, wrap("get task lease", err)
	}
	if !ok {
		return nil, nil
	}
	return &LeaseFact{Holder: lease.Holder, ClaimedAt: lease.ClaimedAt, ExpiresAt: lease.LeaseUntil, Live: lease.Live}, nil
}
