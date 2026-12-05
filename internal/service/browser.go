package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The content browser's reads of one concept beside its file (GetConcept):
// its versions and its chunks, each a page with one bound. Both go through
// the bundle and the concept first, so a bundle outside the token's
// restriction answers like an unknown one (rule 3), and neither returns what
// a listing does not show: a version's content is one read of its own, a
// chunk's text never leaves the store and no vector is read.

// Page sizes of a concept's versions and chunks.
const (
	DefaultPartLimit = 200
	MaxPartLimit     = 1000
)

// VersionPage is one page of a concept's versions, newest first. NextBefore
// is the lowest version shown, "" on the last page: the next page is the
// versions below it.
type VersionPage struct {
	Versions   []store.VersionSummary `json:"versions"`
	NextBefore string                 `json:"next_before,omitempty"`
}

// ChunkPage is one page of a concept's chunks, in ordinal order. NextAfter
// is the last ordinal shown, "" on the last page: the next page is the
// chunks after it.
type ChunkPage struct {
	Chunks    []store.ChunkSummary `json:"chunks"`
	NextAfter string               `json:"next_after,omitempty"`
}

// partLimit is a page's size: 0 the default, anything else clamped to
// 1..MaxPartLimit.
func partLimit(limit int) int {
	switch limit {
	case 0:
		return DefaultPartLimit
	default:
		return min(max(limit, 1), MaxPartLimit)
	}
}

// browserConcept is the concept a browser read names: its bundle, then the
// concept at its normalized path.
func (s *Service) browserConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Concept, error) {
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
	return c, nil
}

// ConceptVersions lists a concept's versions, newest first, below before
// (0: from the newest): the number, the actor, the time and the size of
// each — never the content.
func (s *Service) ConceptVersions(ctx context.Context, tok *store.Token, slug, conceptPath string, before, limit int) (*VersionPage, error) {
	c, err := s.browserConcept(ctx, tok, slug, conceptPath)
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
	c, err := s.browserConcept(ctx, tok, slug, conceptPath)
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

// ConceptChunks lists a concept's chunks in ordinal order after the ordinal
// after (−1: from the first): the place, the heading, the size of the text,
// a hash of the heading and the text, and the state of the vector — the
// model that made it, or pending, by the store's exact rule for the
// configured identity.
func (s *Service) ConceptChunks(ctx context.Context, tok *store.Token, slug, conceptPath string, after, limit int) (*ChunkPage, error) {
	c, err := s.browserConcept(ctx, tok, slug, conceptPath)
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
// clock, read in the same request as the lease. The holder is a name, as
// task_list shows it; the token's id never leaves the store.
type LeaseFact struct {
	Holder    string    `json:"holder"`
	ClaimedAt time.Time `json:"claimed_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Live      bool      `json:"live"`
}

// ConceptLease answers the lease on a concept that is a task — nil when
// none sits on it. A lease that ran out is answered too, with Live false:
// it names its holder until a takeover or the janitor clears it. A concept
// that is not a task is not found: only a task is claimed.
func (s *Service) ConceptLease(ctx context.Context, tok *store.Token, slug, conceptPath string) (*LeaseFact, error) {
	c, err := s.browserConcept(ctx, tok, slug, conceptPath)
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
