package service

// Consolidation: the agent decides, capsa proposes, and capsa calls no model
// (journal 016). memory_remember appends an episode, and until now nothing
// read the log back. From here the queue lists what waits — grouped by the
// likeness of their backlog vectors, each group with the concepts it is
// nearest to as candidates, which are suggestions and not decisions. An
// agent reads a page, writes what it decides (memory_put or memory_edit
// with DerivedFrom: a draft, an edit, a review task — never a deprecation),
// and marks the page handled: applied, noop or review. Nothing here edits
// a concept, retires one, or calls a model; a write that comes out of a page
// goes through the write paths and their rules, like any other.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Page sizes and cuts of the inbox.
const (
	// DefaultInboxLimit is how many episodes a page holds when none is asked.
	DefaultInboxLimit = 50
	// MaxInboxLimit is the most a page may hold.
	MaxInboxLimit = 100
	// InboxQueryMax is the most characters memory_inbox's q may count: the
	// words an agent looks for in the waiting episodes.
	InboxQueryMax = 200
	// DefaultInboxPageBytes is the byte budget of a page, in its JSON form.
	// A page that would be larger is cut — a prefix of its episodes in id
	// order — and says so with Truncated and a cursor.
	DefaultInboxPageBytes = 24 << 10
	// MaxConsolidate is the most episodes one mark names.
	MaxConsolidate = 200

	// An episode of a listing is returned whole up to inboxEpisodeWhole
	// bytes; a longer one shows its first inboxEpisodeWindow, and the rest
	// comes through InboxEpisode — the way memory_get pages a long file.
	inboxEpisodeWhole  = 4096
	inboxEpisodeWindow = 2048
	// maxEpisodeBytes is the longest episode Remember takes.
	maxEpisodeBytes = 64 << 10
	// excerptBytes is how much of a candidate's best chunk is shown.
	excerptBytes = 300
	// inboxCandidatesPerCluster is how many concepts a group's lookup returns.
	inboxCandidatesPerCluster = 3
	// inboxRelated is how many other waiting episodes are named beside one.
	inboxRelated = 2
	// inboxEmbedBatch is the most un-embedded episodes one inbox read embeds.
	inboxEmbedBatch = 64
	// workerEpisodeBatch is what one pass of the worker embeds.
	workerEpisodeBatch = 256
	// embedEpisodeMaxBytes is what the provider sees of a long episode: its
	// beginning. An episode may be 64 KiB, past what some encoders take.
	embedEpisodeMaxBytes = 16 << 10
	// embedEpisodeProbe is how many episodes one by one a failed batch is
	// retried before the provider is taken for down.
	embedEpisodeProbe = 8
)

// The thresholds of the queue — estimates, until the eval calibrates them
// (the two distributions of design §5.2): named constants, not settings.
const (
	// ClusterTau is how like a group's centroid an episode must be to join
	// it (cosine).
	ClusterTau = 0.80
	// UpdateTau is the score of a group's best candidate at which the group
	// suggests "update" rather than "new".
	UpdateTau = 0.60
	// RelatedTau is how close another waiting episode must be to be named
	// beside one.
	RelatedTau = 0.75
)

// The outcomes of a mark.
const (
	OutcomeApplied = "applied"
	OutcomeNoop    = "noop"
	OutcomeReview  = "review"
)

// Consolidation errors. The transports map the invalid ones to 400,
// ErrHumanReviewed to 409; a foreign episode is store.ErrNotFound.
var (
	// ErrInvalidInbox marks an inbox read that cannot be answered: a cursor
	// or an offset that makes no sense.
	ErrInvalidInbox = errors.New("capsa: invalid inbox request")
	// ErrInvalidConsolidation marks a mark that cannot be made: an outcome
	// that is not one of the three, no episodes or too many, `applied`
	// without paths, `review` without a task.
	ErrInvalidConsolidation = errors.New("capsa: invalid consolidation request")
)

// InboxPage is one page of a bundle's consolidation queue.
type InboxPage struct {
	Bundle string `json:"bundle"`
	// Remaining is how many episodes of the bundle wait, on this page and
	// beyond it; OldestAt is when the oldest of them happened. The two are
	// an automation's trigger: a count, or an age.
	Remaining int        `json:"remaining"`
	OldestAt  *time.Time `json:"oldest_at,omitempty"`
	// NextCursor is the id of the last episode on the page, set when the
	// page was cut; the next page starts after it.
	NextCursor int64 `json:"next_cursor,omitempty"`
	// Truncated says the page was cut — by its size, or by the byte budget.
	Truncated bool `json:"truncated,omitempty"`
	// Mode is "vector" when the page was grouped by likeness, and "time"
	// when no embedding provider answered: the episodes in id order, one
	// cluster each, no candidates — the agent searches for itself.
	Mode           string `json:"mode"`
	FallbackReason string `json:"fallback_reason,omitempty"`
	// Clusters groups the page's episodes; each names its nearest concepts,
	// best first, as paths into Candidates.
	Clusters []EpisodeCluster   `json:"clusters"`
	Episodes []InboxEpisodeItem `json:"episodes"`
	// Candidates is each concept the page proposes, once, with its best
	// chunk's heading and an excerpt.
	Candidates []InboxCandidate `json:"candidates"`
}

// EpisodeCluster is a group of waiting episodes that are near each other.
type EpisodeCluster struct {
	Episodes []int64 `json:"episodes"`
	// Suggest is a heuristic and says so: "update" when the group's best
	// candidate scores at least UpdateTau, "new" otherwise; empty in time
	// mode. The agent decides.
	Suggest string `json:"suggest,omitempty"`
	// Candidates are the paths of the group's nearest concepts, best first.
	Candidates []string `json:"candidates"`
}

// InboxEpisodeItem is one episode of an inbox listing: whole up to 4 KiB,
// else its first 2 KiB with the way to the rest.
type InboxEpisodeItem struct {
	ID         int64     `json:"id"`
	Actor      string    `json:"actor"`
	HappenedAt time.Time `json:"happened_at"`
	// Bytes is the episode's length in bytes.
	Bytes int    `json:"bytes"`
	Text  string `json:"text"`
	// Truncated and NextOffset say the text is a window: the rest is at
	// NextOffset, through InboxEpisode.
	Truncated  bool               `json:"truncated,omitempty"`
	NextOffset int                `json:"next_offset,omitempty"`
	Related    []store.EpisodeRef `json:"related"`
	// CitedBy is the paths of the bundle's concepts whose
	// x-capsa-derived-from names the episode: a write that already used it.
	CitedBy []string `json:"cited_by"`
	// Score is the BM25 score the words gave the episode; it is on a page
	// found by words (InboxWords) alone.
	Score float32 `json:"score,omitempty"`
}

// InboxEpisode is one waiting episode in a window of its text, as the
// `episode` form of the inbox returns it.
type InboxEpisode struct {
	Bundle     string             `json:"bundle"`
	ID         int64              `json:"id"`
	Actor      string             `json:"actor"`
	HappenedAt time.Time          `json:"happened_at"`
	Bytes      int                `json:"bytes"`
	Offset     int                `json:"offset"`
	Text       string             `json:"text"`
	Truncated  bool               `json:"truncated,omitempty"`
	NextOffset int                `json:"next_offset,omitempty"`
	Related    []store.EpisodeRef `json:"related"`
	CitedBy    []string           `json:"cited_by"`
}

// InboxCandidate is a concept the queue proposes beside a group of
// episodes: current knowledge of the bundle (a task is never one), with the
// heading of its best chunk and an excerpt of that chunk's text.
type InboxCandidate struct {
	Path        string  `json:"path"`
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Status      string  `json:"status"`
	TrustTier   string  `json:"trust_tier"`
	Version     int     `json:"version"`
	Score       float32 `json:"score"`
	Heading     string  `json:"heading"`
	Excerpt     string  `json:"excerpt"`
}

// ConsolidateResult is what a mark did.
type ConsolidateResult struct {
	Bundle string `json:"bundle"`
	// Marked is the episodes that waited and are consolidated now; Already
	// those that were consolidated before — the call is idempotent, so a
	// retried mark is safe.
	Marked    []int64    `json:"marked"`
	Already   []int64    `json:"already"`
	Remaining int        `json:"remaining"`
	OldestAt  *time.Time `json:"oldest_at,omitempty"`
}

// Inbox lists a bundle's consolidation queue: the waiting episodes after
// the cursor, oldest first, grouped by likeness, each group with its
// nearest concepts as candidates. A provider embeds what has no vector yet
// (at most inboxEmbedBatch episodes in one call), so the queue is right
// soon after a burst, before the worker's pass; without a provider — or
// when it does not answer — the page is mode "time". The candidates come
// from the one search filter every mode shares, so the token's bundle
// restriction holds here as on every search, and a task is never a
// candidate. The page is the longest prefix of the window, in id order,
// whose answer fits the byte budget (Config.InboxPageBytes); a cut page
// says so with its cursor, the last episode it kept, so that no episode is
// skipped or repeated across pages.
func (s *Service) Inbox(ctx context.Context, tok *store.Token, slug string, after int64, limit int) (*InboxPage, error) {
	if after < 0 {
		return nil, fmt.Errorf("%w: the cursor is an episode id, 0 or more; got %d", ErrInvalidInbox, after)
	}
	b, err := s.inboxBundle(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	limit = inboxLimit(limit)
	embedRefused, embedErr := s.embedWaiting(ctx, b.ID)
	// One more than the page: the extra says whether a next page is there.
	episodes, err := s.repo.ListEpisodeQueue(ctx, b.ID, after, limit+1)
	if err != nil {
		return nil, wrap("list episode queue", err)
	}
	more := len(episodes) > limit
	episodes = episodes[:min(len(episodes), limit)]
	return s.inboxPage(ctx, tok, b, episodes, nil, more, embedRefused, embedErr)
}

// InboxWords is the inbox found by words: the bundle's waiting episodes the
// text finds — BM25 over each episode's own words (store.SearchEpisodeWords);
// nothing is embedded for the finding and no vector is stored — best first,
// grouped and with candidates as any page of the queue is. It is one page
// of the best limit hits and has no cursor, its order moving with every
// write: truncated says the words found more than the page shows, and the
// agent narrows them. Each episode carries its score. An episode marked
// handled is in no answer, and the token's bundle restriction holds as on
// the listing. The text is 1 to InboxQueryMax characters; one with no
// letter or digit finds nothing — an empty page.
func (s *Service) InboxWords(ctx context.Context, tok *store.Token, slug, text string, limit int) (*InboxPage, error) {
	if n := utf8.RuneCountInString(text); n == 0 || n > InboxQueryMax {
		return nil, fmt.Errorf("%w: q is 1 to %d characters; got %d", ErrInvalidInbox, InboxQueryMax, n)
	}
	b, err := s.inboxBundle(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	limit = inboxLimit(limit)
	embedRefused, embedErr := s.embedWaiting(ctx, b.ID)
	hits, err := s.repo.SearchEpisodeWords(ctx, b.ID, text, limit+1)
	if err != nil {
		return nil, wrap("search episode words", err)
	}
	more := len(hits) > limit
	hits = hits[:min(len(hits), limit)]
	episodes, scores := make([]store.QueueEpisode, len(hits)), make([]float32, len(hits))
	for i := range hits {
		episodes[i], scores[i] = hits[i].QueueEpisode, hits[i].Score
	}
	return s.inboxPage(ctx, tok, b, episodes, scores, more, embedRefused, embedErr)
}

// inboxBundle is the bundle an inbox read is of: it must exist, and a
// bundle outside the token's restriction answers like an unknown one.
func (s *Service) inboxBundle(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	return b, nil
}

// inboxLimit is the size of a page that was asked with limit: 0 the default,
// never under 1 nor over MaxInboxLimit.
func inboxLimit(limit int) int {
	if limit == 0 {
		return DefaultInboxLimit
	}
	return min(max(limit, 1), MaxInboxLimit)
}

// embedWaiting gives the bundle's un-embedded waiting episodes their backlog
// vector, at most inboxEmbedBatch in one call, so the page is right soon
// after a burst, before the worker's pass. A provider that refuses some
// texts and takes the others is up: refused counts them. One that took
// nothing is down: its error is answered.
func (s *Service) embedWaiting(ctx context.Context, bundleID string) (refused int, err error) {
	if s.embed == nil {
		return 0, nil
	}
	_, refused, err = s.embedEpisodeBatch(ctx, bundleID, inboxEmbedBatch)
	return refused, err
}

// inboxPage is the second half of both inbox reads: the episodes given — a
// listing's window in id order, or the hits of the words, best first, with
// their scores — grouped by likeness, each group with its nearest concepts
// as candidates, cut to the byte budget (Config.InboxPageBytes). The
// candidates come from the one search filter every mode shares, so the
// token's bundle restriction holds here as on every search, and a task is
// never a candidate. A listing's page is the longest prefix of its window,
// in id order, whose answer fits, and its cursor is the last episode it
// kept, so that no episode is skipped or repeated across pages; the words'
// page is cut the same way, from its worst hit, and has no cursor.
func (s *Service) inboxPage(ctx context.Context, tok *store.Token, b *store.Bundle, episodes []store.QueueEpisode,
	scores []float32, more bool, embedRefused int, embedErr error,
) (*InboxPage, error) {
	stale := staleEpisodes(episodes, s.episodeIdentity())
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, wrap("count episode queue", err)
	}
	mode, fallback := ModeVector, ""
	switch {
	case s.embed == nil:
		mode, fallback = "time", "no embedding provider configured"
	case embedErr != nil && embedRefused == 0:
		s.logger.Warn("capsa: embedding provider failed", "bundle", b.Slug, "error", embedErr)
		fallback = "embedding provider failed: " + shortErr(embedErr)
	case embedErr != nil:
		fallback = fmt.Sprintf("the embedding provider refused %d waiting episodes", embedRefused)
	}
	if s.embed != nil && len(episodes) > 0 && !anyVector(episodes) {
		mode = "time" // nothing on the page has a vector: nothing to group by
	}
	page := &InboxPage{Bundle: b.Slug, Remaining: remaining, Mode: mode, FallbackReason: fallback,
		Clusters: []EpisodeCluster{}, Episodes: []InboxEpisodeItem{}, Candidates: []InboxCandidate{}}
	if !oldest.IsZero() {
		at := oldest.UTC()
		page.OldestAt = &at
	}
	if len(episodes) > 0 {
		items, err := s.inboxItems(ctx, b.ID, episodes, mode)
		if err != nil {
			return nil, wrap("inbox page", err)
		}
		for i := range items {
			if scores != nil {
				items[i].Score = scores[i] // the words' page alone: nil on a listing
			}
		}
		withoutStaleRefs(items, stale)
		// The groups of the window, each with the concepts it is nearest
		// to. Their lookups cost no provider call: a group's centroid — the
		// mean of its backlog vectors — is the query, already in the
		// embeddings' space.
		groups := clusterEpisodes(episodes, ClusterTau)
		found := make([][]InboxCandidate, len(groups))
		suggest := make([]string, len(groups))
		for k, group := range groups {
			if mode != ModeVector {
				continue // by time: a group an episode, and no suggestion
			}
			centroid := centroidOf(episodes, group)
			if centroid == nil {
				continue // no vector to search by: a stale episode, alone
			}
			suggest[k] = "new"
			// The candidates are the configured model's chunks: the centroid
			// is made of that model's vectors, as every query vector is.
			hits, err := s.repo.SearchVector(ctx, centroid, &store.Filter{BundleID: b.ID, BundleIDs: tok.BundleIDs, EmbeddingModel: s.chunkIdentity()},
				inboxCandidatesPerCluster)
			if err != nil {
				return nil, wrap("inbox candidates", err)
			}
			found[k] = collapseCandidates(hits)
			if len(found[k]) > 0 && found[k][0].Score >= UpdateTau {
				suggest[k] = "update"
			}
		}
		// The page is a prefix of the window, in id order: the longest
		// whose answer fits the byte budget, at least one episode. The
		// groups are the window's, restricted to the prefix — each keeps
		// the candidates it found — so a group that straddles the cut shows
		// here with the episodes it has on the page and forms again, whole,
		// on the next. No episode is skipped or repeated: the cursor is the
		// last episode of the prefix.
		kept := len(episodes)
		for kept > 1 && pageSize(assembleInbox(page, episodes, items, groups, found, suggest, kept)) > s.cfg.InboxPageBytes {
			kept--
		}
		*page = *assembleInbox(page, episodes, items, groups, found, suggest, kept)
		if kept < len(episodes) || more {
			page.Truncated = true
			if scores == nil {
				// A listing continues after its last episode; the words'
				// page has no cursor (its order moves with every write).
				page.NextCursor = episodes[kept-1].ID
			}
		}
	}
	// The touch records use, not knowledge, and is never awaited: the page
	// does not wait for a flush of the write-ahead log (a search's two
	// writes are the same exception; store/doc.go, "A sequence of requests").
	_ = s.repo.TouchToken(ctx, tok.ID)
	return page, nil
}

// assembleInbox is the page for the first kept episodes of the window: the
// window's groups restricted to them, each with the candidates it found and
// its suggestion; every candidate once, with its best score; the episodes
// in id order.
func assembleInbox(head *InboxPage, episodes []store.QueueEpisode, items []InboxEpisodeItem, groups [][]int,
	found [][]InboxCandidate, suggest []string, kept int,
) *InboxPage {
	page := *head
	page.Clusters, page.Episodes, page.Candidates = []EpisodeCluster{}, items[:kept], []InboxCandidate{}
	at := map[string]int{}
	for k, group := range groups {
		cluster := EpisodeCluster{Suggest: suggest[k], Candidates: []string{}}
		for _, i := range group {
			if i < kept {
				cluster.Episodes = append(cluster.Episodes, episodes[i].ID)
			}
		}
		if len(cluster.Episodes) == 0 {
			continue // the group is wholly beyond the cut: the next page's
		}
		for i := range found[k] {
			c := &found[k][i]
			cluster.Candidates = append(cluster.Candidates, c.Path)
			if j, ok := at[c.Path]; ok {
				if c.Score > page.Candidates[j].Score {
					page.Candidates[j] = *c
				}
				continue
			}
			at[c.Path] = len(page.Candidates)
			page.Candidates = append(page.Candidates, *c)
		}
		page.Clusters = append(page.Clusters, cluster)
	}
	return &page
}

// pageSize is a page's size in the form a transport sends it.
func pageSize(page *InboxPage) int {
	raw, _ := json.Marshal(page) //nolint:errchkjson // the page's own shape; its size is what is asked
	return len(raw)
}

// inboxItems is what the page shows of each episode of the window: its text
// (whole, or a window), the episodes near it — in vector mode — and the
// concepts that cite it.
func (s *Service) inboxItems(ctx context.Context, bundleID string, episodes []store.QueueEpisode, mode string) ([]InboxEpisodeItem, error) {
	items := make([]InboxEpisodeItem, len(episodes))
	for i := range episodes {
		items[i] = inboxItem(&episodes[i])
	}
	if mode == ModeVector {
		refs, err := s.repo.EpisodeNeighbors(ctx, bundleID, episodeIDs(episodes), inboxRelated)
		if err != nil {
			return nil, wrap("episode neighbors", err)
		}
		for i := range items {
			for _, ref := range refs[items[i].ID] {
				if ref.Score >= RelatedTau {
					items[i].Related = append(items[i].Related, ref)
				}
			}
		}
	}
	cited, err := s.repo.CitedBy(ctx, bundleID, episodeIDs(episodes))
	if err != nil {
		return nil, wrap("cited by", err)
	}
	for i := range items {
		items[i].CitedBy = cited[items[i].ID]
	}
	return items, nil
}

// staleEpisodes is the set of the page's episodes whose backlog vector
// another model made — their vectors are cleared in the slice, so nothing
// groups by them — keyed by id.
func staleEpisodes(episodes []store.QueueEpisode, model string) map[int64]bool {
	var stale map[int64]bool
	for i := range episodes {
		if episodes[i].Vector != nil && episodes[i].Model != model {
			if stale == nil {
				stale = map[int64]bool{}
			}
			stale[episodes[i].ID] = true
			episodes[i].Vector = nil
		}
	}
	return stale
}

// withoutStaleRefs takes the siblings from the stale episodes of the page.
// The neighbours statement names only vectors of the asked episode's model,
// so a fresh episode never names a stale one; a stale one's own siblings
// are the other stale episodes, and those are no siblings.
func withoutStaleRefs(items []InboxEpisodeItem, stale map[int64]bool) {
	for i := range items {
		if stale[items[i].ID] {
			items[i].Related = []store.EpisodeRef{}
		}
	}
}

// inboxItem is an episode of a listing: whole up to inboxEpisodeWhole bytes,
// else its first inboxEpisodeWindow, with the offset of the rest.
func inboxItem(e *store.QueueEpisode) InboxEpisodeItem {
	item := InboxEpisodeItem{ID: e.ID, Actor: e.Actor, HappenedAt: e.HappenedAt, Bytes: len(e.Content),
		Text: e.Content, Related: []store.EpisodeRef{}, CitedBy: []string{}}
	if len(e.Content) > inboxEpisodeWhole {
		item.Text, item.NextOffset = cutText(e.Content, 0, inboxEpisodeWindow)
		item.Truncated = true
	}
	return item
}

// InboxEpisode returns one waiting episode in a window of its text: from
// offset, up to limit bytes (0: inboxEpisodeWhole), at a character's edge.
// The episode must still wait in the bundle: a consolidated one is no
// longer the inbox's, and another bundle's answers not found.
func (s *Service) InboxEpisode(ctx context.Context, tok *store.Token, slug string, id int64, offset, limit int) (*InboxEpisode, error) {
	if id <= 0 || offset < 0 || limit < 0 {
		return nil, fmt.Errorf("%w: an episode id is 1 or more, an offset and a limit 0 or more; got id %d, offset %d, limit %d",
			ErrInvalidInbox, id, offset, limit)
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	switch limit {
	case 0:
		limit = inboxEpisodeWhole
	default:
		limit = min(limit, maxEpisodeBytes)
	}
	queue, err := s.repo.ListEpisodeQueue(ctx, b.ID, id-1, 1)
	if err != nil {
		return nil, wrap("list episode queue", err)
	}
	if len(queue) == 0 || queue[0].ID != id {
		return nil, fmt.Errorf("%w: episode %d is not waiting in bundle %s", store.ErrNotFound, id, b.Slug)
	}
	e := queue[0]
	if offset > len(e.Content) {
		return nil, fmt.Errorf("%w: offset %d is past the end of the episode (%d bytes)", ErrInvalidInbox, offset, len(e.Content))
	}
	out := &InboxEpisode{Bundle: b.Slug, ID: e.ID, Actor: e.Actor, HappenedAt: e.HappenedAt, Bytes: len(e.Content), Offset: offset,
		Related: []store.EpisodeRef{}, CitedBy: []string{}}
	var next int
	out.Text, next = cutText(e.Content, offset, limit)
	if next < len(e.Content) {
		out.Truncated, out.NextOffset = true, next
	}
	if len(e.Vector) > 0 && e.Model == s.episodeIdentity() {
		refs, err := s.repo.EpisodeNeighbors(ctx, b.ID, []int64{e.ID}, inboxRelated)
		if err != nil {
			return nil, wrap("episode neighbors", err)
		}
		for _, ref := range refs[e.ID] {
			if ref.Score >= RelatedTau {
				out.Related = append(out.Related, ref)
			}
		}
	}
	cited, err := s.repo.CitedBy(ctx, b.ID, []int64{e.ID})
	if err != nil {
		return nil, wrap("cited by", err)
	}
	out.CitedBy = cited[e.ID]
	return out, nil
}

// cutText is text[from:] cut to at most max bytes, ending at a character's
// edge; it returns the window and the offset of what follows it.
func cutText(text string, from, limit int) (window string, next int) {
	end := min(from+limit, len(text))
	for end > from && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[from:end], end
}

// Consolidate marks episodes consolidated, so the inbox stops listing them.
// The outcome says what became of them: applied (concepts were written for
// them, and every path is a concept of the bundle), noop (nothing to add),
// review (a task of the bundle holds them). It changes no concept and
// deletes nothing; the episode's text stays. All-or-nothing: an id that is
// not an episode of the bundle refuses the call with nothing marked, and an
// id consolidated already is reported under Already, so a retried mark is
// safe. The mark and its audit row (`episode.consolidate`, identifiers
// only) are one transaction.
func (s *Service) Consolidate(ctx context.Context, tok *store.Token, slug string, ids []int64, outcome string, paths []string, task string) (*ConsolidateResult, error) {
	if len(ids) == 0 || len(ids) > MaxConsolidate {
		return nil, fmt.Errorf("%w: 1..%d episodes, got %d", ErrInvalidConsolidation, MaxConsolidate, len(ids))
	}
	for _, id := range ids {
		if id <= 0 {
			return nil, fmt.Errorf("%w: an episode id is 1 or more, got %d", ErrInvalidConsolidation, id)
		}
	}
	switch outcome {
	case OutcomeApplied, OutcomeNoop, OutcomeReview:
	default:
		return nil, fmt.Errorf("%w: an outcome is %q, %q or %q; got %q", ErrInvalidConsolidation, OutcomeApplied, OutcomeNoop, OutcomeReview, outcome)
	}
	paths = slices.Compact(slices.Sorted(slices.Values(paths)))
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := allowed(tok, b); err != nil {
		return nil, err
	}
	switch outcome {
	case OutcomeApplied:
		if len(paths) == 0 {
			return nil, fmt.Errorf("%w: %s names the concepts written for the episodes, and none was given", ErrInvalidConsolidation, OutcomeApplied)
		}
		for _, p := range paths {
			if err := ValidatePath(p); err != nil {
				return nil, fmt.Errorf("%w: %q", ErrInvalidConsolidation, p)
			}
			if _, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(p)); err != nil {
				return nil, fmt.Errorf("%w: %s is not a concept of bundle %s", store.ErrNotFound, p, b.Slug)
			}
		}
	case OutcomeReview:
		if task == "" {
			return nil, fmt.Errorf("%w: %s names the review task that holds the episodes, and none was given", ErrInvalidConsolidation, OutcomeReview)
		}
		if err := ValidatePath(task); err != nil {
			return nil, fmt.Errorf("%w: %q", ErrInvalidConsolidation, task)
		}
		t, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(task))
		if err != nil {
			return nil, fmt.Errorf("%w: the review task %s is not a concept of bundle %s", store.ErrNotFound, task, b.Slug)
		}
		if t.Type != okf.TaskType {
			return nil, fmt.Errorf("%w: the review task %s is a %s, not a Task", ErrNotATask, t.Path, t.Type)
		}
	}
	extra := map[string]any{"paths": paths}
	if task != "" {
		extra["task"] = NormalizePath(task)
	}
	audit := &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: "episode.consolidate", Extra: extra}
	marked, already, err := s.repo.MarkEpisodesConsolidated(ctx, b.ID, ids, outcome, audit)
	if err != nil {
		return nil, wrap("consolidate", err)
	}
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, wrap("count episode queue", err)
	}
	out := &ConsolidateResult{Bundle: b.Slug, Marked: marked, Already: already, Remaining: remaining}
	if !oldest.IsZero() {
		at := oldest.UTC()
		out.OldestAt = &at
	}
	s.logger.Info("capsa: episodes consolidated", "bundle", slug, "outcome", outcome, "marked", len(marked), "already", len(already), "remaining", remaining)
	return out, nil
}

// EmbedEpisodes is the worker's pass: it gives every waiting episode that
// has no vector yet its backlog vector, batch by batch, and returns how many
// it embedded. Without a provider it embeds nothing and is no error.
func (s *Service) EmbedEpisodes(ctx context.Context, batch int) (int, error) {
	if s.embed == nil {
		return 0, nil
	}
	if batch <= 0 {
		batch = workerEpisodeBatch
	}
	total := 0
	for {
		n, _, err := s.embedEpisodeBatch(ctx, "", batch)
		total += n
		if err != nil || n < batch {
			return total, err
		}
	}
}

// embedEpisodeBatch embeds up to limit waiting episodes of the bundle (""
// is every bundle's) that have no vector yet, and stores the vectors. It
// returns how many were stored and how many the provider refused, and an
// error when the attempt was not clean: refused > 0 when some texts were
// refused and the others stored (the provider is up; the refused ones wait
// on), refused 0 when nothing was embedded (the provider is down). A batch
// the provider refuses is retried one episode at a time — at most
// embedEpisodeProbe before the provider is taken for down — so one text an
// encoder cannot take does not hold the whole queue back. The provider sees
// episode text in plaintext: the boundary design.md §5 names, crossed by
// one more kind of text.
func (s *Service) embedEpisodeBatch(ctx context.Context, bundleID string, limit int) (stored, refused int, err error) {
	pending, err := s.repo.ListUnembeddedEpisodes(ctx, bundleID, s.episodeIdentity(), limit)
	if err != nil || len(pending) == 0 {
		return 0, 0, wrap("list unembedded episodes", err)
	}
	texts := make([]string, len(pending))
	for i, e := range pending {
		texts[i] = e.Content
		if len(texts[i]) > embedEpisodeMaxBytes {
			texts[i], _ = cutText(texts[i], 0, embedEpisodeMaxBytes)
		}
	}
	vecs, batchErr := s.embed.Embed(ctx, texts, embed.Document)
	if batchErr == nil {
		return len(pending), 0, s.repo.SetEpisodeEmbeddings(ctx, episodeIDs(pending), s.episodeIdentity(), vecs)
	}
	// The batch failed. One by one: a provider that is down fails the first
	// few too, and the pass gives up on it; one that answers stores what it
	// takes and the rest are refused.
	var first error
	for i := range pending {
		if i >= embedEpisodeProbe && stored == 0 {
			return 0, 0, fmt.Errorf("embed episodes: %w", batchErr)
		}
		one, err := s.embed.Embed(ctx, []string{texts[i]}, embed.Document)
		if err != nil {
			refused++
			if first == nil {
				first = err
			}
			continue
		}
		if err := s.repo.SetEpisodeEmbeddings(ctx, []int64{pending[i].ID}, s.episodeIdentity(), one); err != nil {
			return stored, refused, fmt.Errorf("embed episodes: %w", err)
		}
		stored++
	}
	switch {
	case first == nil:
		return stored, 0, nil
	case stored == 0:
		// Nothing was embedded, one by one either: the provider is down,
		// whatever it said.
		return 0, 0, fmt.Errorf("embed episodes: %w", batchErr)
	}
	s.logger.Warn("capsa: episodes the provider did not embed stay in the queue un-embedded", "count", refused, "embedded", stored)
	return stored, refused, first
}

// clusterEpisodes groups the episodes by the likeness of their backlog
// vectors: greedy in id order — an episode joins the first cluster whose
// centroid is within tau of it (cosine), else starts one. An episode
// without a vector is a cluster of its own. Deterministic: the order is the
// ids', the centroid is the mean of the members' vectors, and nothing is
// random. Returns the groups as indexes into the episodes.
func clusterEpisodes(episodes []store.QueueEpisode, tau float32) [][]int {
	vectors := make([][]float32, len(episodes))
	for i := range episodes {
		vectors[i] = episodes[i].Vector
	}
	var clusters [][]int
	centroids := make([][]float64, 0, len(vectors))
	for i, v := range vectors {
		joined := -1
		if len(v) > 0 {
			for k, c := range centroids {
				if c != nil && cosine(v, c) >= float64(tau) {
					joined = k
					break
				}
			}
		}
		if joined < 0 {
			clusters = append(clusters, []int{i})
			centroids = append(centroids, nil)
			joined = len(clusters) - 1
		} else {
			clusters[joined] = append(clusters[joined], i)
		}
		if len(v) > 0 {
			centroids[joined] = meanOf(vectors, clusters[joined])
		}
	}
	return clusters
}

// centroidOf is the mean of a group's vectors, in the provider's width;
// nil when a member has none, or when the mean is the zero vector, which
// is no direction to search by.
func centroidOf(episodes []store.QueueEpisode, group []int) []float32 {
	vectors := make([][]float32, len(group))
	for k, i := range group {
		if len(episodes[i].Vector) == 0 {
			return nil
		}
		vectors[k] = episodes[i].Vector
	}
	mean := meanOf(vectors, nil)
	out := make([]float32, len(mean))
	norm := 0.0
	for i, x := range mean {
		out[i] = float32(x)
		norm += x * x
	}
	if norm == 0 {
		return nil
	}
	return out
}

// meanOf is the mean of the vectors at the group's indexes — all of them
// when group is nil.
func meanOf(vectors [][]float32, group []int) []float64 {
	if len(vectors) == 0 {
		return nil
	}
	out := make([]float64, len(vectors[0]))
	n := 0
	each := func(i int) {
		for k := range out {
			out[k] += float64(vectors[i][k])
		}
		n++
	}
	if group == nil {
		for i := range vectors {
			each(i)
		}
	} else {
		for _, i := range group {
			each(i)
		}
	}
	for k := range out {
		out[k] /= float64(n)
	}
	return out
}

// cosine is the cosine of two vectors, in double precision.
func cosine(a []float32, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), b[i]
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// collapseCandidates is each concept of a search once, with its best chunk
// (the first hit, a search being ordered), an excerpt of the chunk's text,
// best first.
func collapseCandidates(hits []store.Hit) []InboxCandidate {
	out := make([]InboxCandidate, 0, len(hits))
	seen := make(map[string]bool, len(hits))
	for i := range hits {
		h := &hits[i]
		if seen[h.Path] {
			continue
		}
		seen[h.Path] = true
		excerpt, _ := cutText(h.Text, 0, excerptBytes)
		out = append(out, InboxCandidate{Path: h.Path, Type: h.Type, Title: h.Title, Description: h.Description,
			Status: h.Status, TrustTier: h.TrustTier, Version: h.Version, Score: h.Score, Heading: h.Heading, Excerpt: excerpt})
	}
	return out
}

// WaitingEpisodes is how many episodes wait in the consolidation queue over
// every bundle — the installation's figure, for the console's status.
func (s *Service) WaitingEpisodes(ctx context.Context) (int, error) {
	n, err := s.repo.CountWaitingEpisodes(ctx)
	return n, wrap("count waiting episodes", err)
}

// EpisodeLog is a bundle's episode log as the console lists it: the newest
// episodes, waiting or not, each with its state and the concepts that cite
// it, and how many still wait.
type EpisodeLog struct {
	Bundle    string               `json:"bundle"`
	Episodes  []store.EpisodeState `json:"episodes"`
	Remaining int                  `json:"remaining"`
	OldestAt  *time.Time           `json:"oldest_at,omitempty"`
}

// Episodes lists a bundle's log for the console: up to limit episodes (0:
// 50; at most 200), newest first. A bundle the token may not read answers
// not found, like an unknown one.
func (s *Service) Episodes(ctx context.Context, tok *store.Token, slug string, limit int) (*EpisodeLog, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	switch limit {
	case 0:
		limit = 50
	default:
		limit = min(max(limit, 1), 200)
	}
	states, err := s.repo.ListEpisodeStates(ctx, b.ID, limit)
	if err != nil {
		return nil, wrap("list episode states", err)
	}
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, wrap("count episode queue", err)
	}
	out := &EpisodeLog{Bundle: b.Slug, Episodes: states, Remaining: remaining}
	if !oldest.IsZero() {
		at := oldest.UTC()
		out.OldestAt = &at
	}
	return out, nil
}

// anyVector reports whether any of the episodes has its backlog vector.
func anyVector(episodes []store.QueueEpisode) bool {
	return slices.ContainsFunc(episodes, func(e store.QueueEpisode) bool { return e.Vector != nil })
}

// episodeIDs is the ids of the episodes, in their order.
func episodeIDs(episodes []store.QueueEpisode) []int64 {
	out := make([]int64, 0, len(episodes))
	for i := range episodes {
		out = append(out, episodes[i].ID)
	}
	return out
}
