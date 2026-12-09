package service

// The consolidation queue as an agent reads it: a page of the waiting episodes, grouped by likeness, each group with its candidates — suggestions, not decisions — one episode's window, and the candidates a page's lookup collapses

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// Page sizes and cuts of the inbox.
const (
	// DefaultInboxLimit is how many episodes a page holds when none is asked.
	DefaultInboxLimit = 50
	// MaxInboxLimit is the most a page may hold.
	MaxInboxLimit = 100
	// InboxQueryMax is the most characters memory_inbox's q may count.
	InboxQueryMax = 200
	// DefaultInboxPageBytes is the byte budget of a page, in its JSON form.
	// A page that would be larger is cut and says so with Truncated and a cursor.
	DefaultInboxPageBytes = 24 << 10
	// MaxConsolidate is the most episodes one mark names.
	MaxConsolidate = 200

	// An episode of a listing is returned whole up to inboxEpisodeWhole
	// bytes; a longer one shows its first inboxEpisodeWindow, and the rest
	// comes through InboxEpisode.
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
	// embedEpisodeMaxBytes is what the provider sees of a long episode: its beginning; an episode may be 64 KiB, past what some encoders take.
	embedEpisodeMaxBytes = 16 << 10
	// embedEpisodeProbe is how many episodes one by one a failed batch is retried before the provider is taken for down.
	embedEpisodeProbe = 8
)

// The thresholds of the queue: estimates, named constants and not settings.
const (
	// ClusterTau is how like a group's centroid an episode must be to join it (cosine).
	ClusterTau = 0.80
	// UpdateTau is the score of a group's best candidate at which the group suggests "update" rather than "new".
	UpdateTau = 0.60
	// RelatedTau is how close another waiting episode must be to be named beside one.
	RelatedTau = 0.75
)

// InboxPage is one page of a bundle's consolidation queue.
type InboxPage struct {
	Bundle string `json:"bundle"`
	// Remaining is how many episodes of the bundle wait; OldestAt is when the
	// oldest of them happened — an automation's trigger: a count, or an age.
	Remaining int        `json:"remaining"`
	OldestAt  *time.Time `json:"oldest_at,omitempty"`
	// NextCursor is the id of the last episode on the page, set when the page was cut.
	NextCursor int64 `json:"next_cursor,omitempty"`
	// Truncated says the page was cut — by its size, or by the byte budget.
	Truncated bool `json:"truncated,omitempty"`
	// Mode is "vector" when the page was grouped by likeness, and "time"
	// when no embedding provider answered: the episodes in id order, no candidates.
	Mode           string `json:"mode"`
	FallbackReason string `json:"fallback_reason,omitempty"`
	// Clusters groups the page's episodes; each names its nearest concepts, best first, as paths into Candidates.
	Clusters []EpisodeCluster   `json:"clusters"`
	Episodes []InboxEpisodeItem `json:"episodes"`
	// Candidates is each concept the page proposes, once, with its best chunk's heading and an excerpt.
	Candidates []InboxCandidate `json:"candidates"`
}

// EpisodeCluster is a group of waiting episodes that are near each other.
type EpisodeCluster struct {
	Episodes []int64 `json:"episodes"`
	// Suggest is a heuristic: "update" when the group's best candidate scores
	// at least UpdateTau, "new" otherwise; empty in time mode. The agent decides.
	Suggest string `json:"suggest,omitempty"`
	// Candidates are the paths of the group's nearest concepts, best first.
	Candidates []string `json:"candidates"`
}

// InboxEpisodeItem is one episode of an inbox listing: whole up to
// inboxEpisodeWhole bytes, else its first inboxEpisodeWindow with the way to the rest.
type InboxEpisodeItem struct {
	ID         int64     `json:"id"`
	Actor      string    `json:"actor"`
	HappenedAt time.Time `json:"happened_at"`
	// Bytes is the episode's length in bytes.
	Bytes int    `json:"bytes"`
	Text  string `json:"text"`
	// Truncated and NextOffset say the text is a window: the rest is at NextOffset, through InboxEpisode.
	Truncated  bool               `json:"truncated,omitempty"`
	NextOffset int                `json:"next_offset,omitempty"`
	Related    []store.EpisodeRef `json:"related"`
	// CitedBy is the paths of the bundle's concepts whose x-capsa-derived-from names the episode.
	CitedBy []string `json:"cited_by"`
	// Score is the BM25 score the words gave the episode; set on a page found by words (InboxWords) alone.
	Score float32 `json:"score,omitempty"`
}

// InboxEpisode is one waiting episode in a window of its text.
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

// Inbox lists a bundle's consolidation queue: the waiting episodes after the
// cursor, oldest first, grouped by likeness, each group with its nearest
// concepts as candidates. A provider embeds what has no vector yet (at most
// inboxEmbedBatch in one call); without one the page is mode "time". The
// page is the longest prefix whose answer fits Config.InboxPageBytes, and
// its cursor is the last episode it kept, so no episode is skipped or
// repeated across pages.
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

// InboxWords is the inbox found by words: the waiting episodes the text
// finds (store.SearchEpisodeWords), best first, grouped and with candidates
// as any page is. One page of the best limit hits, no cursor: its order
// moves with every write, and truncated says the words found more. One with
// no letter or digit finds nothing.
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

// inboxBundle is the bundle an inbox read is of; one outside the token's restriction answers like an unknown one.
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

// inboxLimit is the size of a page asked with limit: 0 the default, never under 1 nor over MaxInboxLimit.
func inboxLimit(limit int) int {
	if limit == 0 {
		return DefaultInboxLimit
	}
	return min(max(limit, 1), MaxInboxLimit)
}

// embedWaiting gives the un-embedded waiting episodes their backlog vector,
// at most inboxEmbedBatch in one call, so the page is right before the
// worker's pass. A provider that took nothing is down: its error is answered.
func (s *Service) embedWaiting(ctx context.Context, bundleID string) (refused int, err error) {
	if s.embed == nil {
		return 0, nil
	}
	_, refused, err = s.embedEpisodeBatch(ctx, bundleID, inboxEmbedBatch)
	return refused, err
}

// inboxPage is the second half of both inbox reads: the episodes given,
// grouped by likeness, each group with its nearest concepts as candidates,
// cut to the byte budget. The candidates come from the one search filter
// every mode shares, so the token's bundle restriction holds; a task is
// never a candidate. The words' page is cut from its worst hit and has no cursor.
func (s *Service) inboxPage(ctx context.Context, tok *store.Token, b *store.Bundle, episodes []store.QueueEpisode,
	scores []float32, more bool, embedRefused int, embedErr error,
) (*InboxPage, error) {
	stale := staleEpisodes(episodes, s.episodeIdentity())
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return nil, wrap("count episode queue", err)
	}
	mode, fallback := s.inboxMode(b, episodes, embedRefused, embedErr)
	page := &InboxPage{Bundle: b.Slug, Remaining: remaining, Mode: mode, FallbackReason: fallback,
		Clusters: []EpisodeCluster{}, Episodes: []InboxEpisodeItem{}, Candidates: []InboxCandidate{}}
	if !oldest.IsZero() {
		at := oldest.UTC()
		page.OldestAt = &at
	}
	if len(episodes) > 0 {
		if err := s.fillPage(ctx, tok, b, page, episodes, scores, stale, more); err != nil {
			return nil, err
		}
	}
	// The touch records use, not knowledge, and is never awaited: the page does
	// not wait for a flush of the write-ahead log (store/doc.go, "A sequence of requests").
	_ = s.repo.TouchToken(ctx, tok.ID)
	return page, nil
}

// inboxMode is the mode a page is read in and, when it is not by likeness,
// the reason it fell back to time: no provider, one that failed or refused
// some episodes, or a page whose episodes have no vector to group by.
func (s *Service) inboxMode(b *store.Bundle, episodes []store.QueueEpisode, embedRefused int, embedErr error) (mode, fallback string) {
	mode, fallback = ModeVector, ""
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
	return mode, fallback
}

// fillPage puts on a page what its episodes make: the items, the groups with their candidates, and the cut to the byte budget.
func (s *Service) fillPage(ctx context.Context, tok *store.Token, b *store.Bundle, page *InboxPage,
	episodes []store.QueueEpisode, scores []float32, stale map[int64]bool, more bool,
) error {
	items, err := s.inboxItems(ctx, b.ID, episodes, page.Mode)
	if err != nil {
		return wrap("inbox page", err)
	}
	for i := range items {
		if scores != nil {
			items[i].Score = scores[i] // the words' page alone: nil on a listing
		}
	}
	withoutStaleRefs(items, stale)
	// Their lookups cost no provider call: a group's centroid is already in the embeddings' space.
	groups := clusterEpisodes(episodes, ClusterTau)
	found, suggest := make([][]InboxCandidate, len(groups)), make([]string, len(groups))
	if page.Mode == ModeVector {
		for k, group := range groups {
			found[k], suggest[k], err = s.clusterCandidates(ctx, tok, b, episodes, group)
			if err != nil {
				return err
			}
		}
	}
	s.cutPage(page, episodes, items, groups, found, suggest, more, scores)
	return nil
}

// clusterCandidates is one group's candidates, the concepts nearest to its
// centroid, and the suggestion they make: "new", or "update" when the best
// scores UpdateTau or more. The candidates are the configured model's chunks:
// the centroid is made of that model's vectors. A group with no vector to
// search by has none and suggests nothing.
func (s *Service) clusterCandidates(ctx context.Context, tok *store.Token, b *store.Bundle,
	episodes []store.QueueEpisode, group []int,
) ([]InboxCandidate, string, error) {
	centroid := centroidOf(episodes, group)
	if centroid == nil {
		return nil, "", nil
	}
	suggest := "new"
	hits, err := s.repo.SearchVector(ctx, centroid, &store.Filter{BundleID: b.ID, BundleIDs: tok.BundleIDs, EmbeddingModel: s.chunkIdentity()},
		inboxCandidatesPerCluster)
	if err != nil {
		return nil, "", wrap("inbox candidates", err)
	}
	found := collapseCandidates(hits)
	if len(found) > 0 && found[0].Score >= UpdateTau {
		suggest = "update"
	}
	return found, suggest, nil
}

// cutPage keeps the longest prefix of the window, in id order, whose answer
// fits the byte budget, at least one episode. The groups are restricted to
// the prefix, so a group that straddles the cut shows with the episodes it
// has on the page and forms again on the next: no episode is skipped or repeated.
func (s *Service) cutPage(page *InboxPage, episodes []store.QueueEpisode, items []InboxEpisodeItem, groups [][]int,
	found [][]InboxCandidate, suggest []string, more bool, scores []float32,
) {
	kept := len(episodes)
	for kept > 1 && pageSize(assembleInbox(page, episodes, items, groups, found, suggest, kept)) > s.cfg.InboxPageBytes {
		kept--
	}
	*page = *assembleInbox(page, episodes, items, groups, found, suggest, kept)
	if kept < len(episodes) || more {
		page.Truncated = true
		if scores == nil {
			// A listing continues after its last episode; the words' page has no cursor.
			page.NextCursor = episodes[kept-1].ID
		}
	}
}

// assembleInbox is the page for the first kept episodes of the window:
// their groups with the candidates, every candidate once with its best score.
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

// inboxItems is what the page shows of each episode: its text, the episodes near it (in vector mode) and the concepts that cite it.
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
// another model made; their vectors are cleared in the slice, so nothing groups by them.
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

// withoutStaleRefs takes the siblings from the stale episodes of the page:
// the neighbours statement names only vectors of the asked episode's model,
// so a stale one's own siblings are no siblings.
func withoutStaleRefs(items []InboxEpisodeItem, stale map[int64]bool) {
	for i := range items {
		if stale[items[i].ID] {
			items[i].Related = []store.EpisodeRef{}
		}
	}
}

// inboxItem is an episode of a listing: whole up to inboxEpisodeWhole bytes, else its first inboxEpisodeWindow, with the offset of the rest.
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
// The episode must still wait in the bundle.
func (s *Service) InboxEpisode(ctx context.Context, tok *store.Token, slug string, id int64, offset, limit int) (*InboxEpisode, error) {
	if id <= 0 || offset < 0 || limit < 0 {
		return nil, fmt.Errorf("%w: an episode id is 1 or more, an offset and a limit 0 or more; got id %d, offset %d, limit %d",
			ErrInvalidInbox, id, offset, limit)
	}
	b, err := s.inboxBundle(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	e, err := s.queuedEpisode(ctx, b, id)
	if err != nil {
		return nil, err
	}
	return s.episodeWindow(ctx, b, &e, offset, limit)
}

// queuedEpisode is the episode a bundle's queue names by id: the first
// waiting episode at or after it must be it, so a consolidated one answers not found.
func (s *Service) queuedEpisode(ctx context.Context, b *store.Bundle, id int64) (store.QueueEpisode, error) {
	queue, err := s.repo.ListEpisodeQueue(ctx, b.ID, id-1, 1)
	if err != nil {
		return store.QueueEpisode{}, wrap("list episode queue", err)
	}
	if len(queue) == 0 || queue[0].ID != id {
		return store.QueueEpisode{}, fmt.Errorf("%w: episode %d is not waiting in bundle %s", store.ErrNotFound, id, b.Slug)
	}
	return queue[0], nil
}

// episodeWindow is one waiting episode's window of text with the episodes
// near it and the concepts that cite it.
func (s *Service) episodeWindow(ctx context.Context, b *store.Bundle, e *store.QueueEpisode, offset, limit int) (*InboxEpisode, error) {
	if offset > len(e.Content) {
		return nil, fmt.Errorf("%w: offset %d is past the end of the episode (%d bytes)", ErrInvalidInbox, offset, len(e.Content))
	}
	if limit == 0 {
		limit = inboxEpisodeWhole
	} else {
		limit = min(limit, maxEpisodeBytes)
	}
	text, next := cutText(e.Content, offset, limit)
	out := &InboxEpisode{Bundle: b.Slug, ID: e.ID, Actor: e.Actor, HappenedAt: e.HappenedAt, Bytes: len(e.Content), Offset: offset,
		Text: text, Related: []store.EpisodeRef{}, CitedBy: []string{}}
	if next < len(e.Content) {
		out.Truncated, out.NextOffset = true, next
	}
	var err error
	out.Related, err = s.relatedEpisodes(ctx, b, e)
	if err != nil {
		return nil, err
	}
	cited, err := s.repo.CitedBy(ctx, b.ID, []int64{e.ID})
	if err != nil {
		return nil, wrap("cited by", err)
	}
	out.CitedBy = cited[e.ID]
	return out, nil
}

// relatedEpisodes is the episodes waiting within RelatedTau of one, by the
// vector the configured model made of it; one without such a vector has none.
func (s *Service) relatedEpisodes(ctx context.Context, b *store.Bundle, e *store.QueueEpisode) ([]store.EpisodeRef, error) {
	if len(e.Vector) == 0 || e.Model != s.episodeIdentity() {
		return []store.EpisodeRef{}, nil
	}
	refs, err := s.repo.EpisodeNeighbors(ctx, b.ID, []int64{e.ID}, inboxRelated)
	if err != nil {
		return nil, wrap("episode neighbors", err)
	}
	near := []store.EpisodeRef{}
	for _, ref := range refs[e.ID] {
		if ref.Score >= RelatedTau {
			near = append(near, ref)
		}
	}
	return near, nil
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

// collapseCandidates is each concept of a search once, with its best chunk
// (the first hit, a search being ordered) and an excerpt, best first.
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
