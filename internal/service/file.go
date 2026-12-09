package service

// File: an episode's text stored as it is. No model reads it.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// OutcomeFile is the mark that stores each episode as it is and marks it
// applied.
const OutcomeFile = "file"

// FileFloor is the likeness an episode must have with its nearest concept
// for its text to be filed under that concept's Notes; below it the episode
// becomes a draft of its own. The queue's own line between update and new.
const FileFloor = UpdateTau

// notesHeading is the section of a concept an episode's text is filed
// under — written as ATX when it is appended, named by its title when it is
// addressed: an outline knows a heading by its title, never by its hashes —
// and notesDir is where an episode filed alone goes.
const (
	notesHeading = "## Notes"
	notesTitle   = "Notes"
	notesDir     = "notes/"
)

// What became of an episode of a file.
const (
	FiledAppended = "appended"
	FiledCreated  = "created"
	FiledLeft     = "left"
)

// FiledEpisode is what a file did with one episode: appended under the
// Notes of a concept, created as a draft of its own, or left waiting.
type FiledEpisode struct {
	ID      int64  `json:"id"`
	Outcome string `json:"outcome"`
	// Path is the concept written; empty when the episode was left.
	Path string `json:"path,omitempty"`
	// Reason says why an episode was left: human-reviewed, task, lease
	// held, version conflict, path taken or failed. An error's text is
	// never repeated: it may carry content.
	Reason string `json:"reason,omitempty"`
}

// File stores each episode's text as it is and marks the episodes applied:
// under the Notes section of the concept the episode is nearest to, when
// their likeness is FileFloor or more; else as a new concept of its own —
// type Note, a draft, its title the episode's first line, under notes/ of
// the bundle. Without an embeddings provider no concept is near, and every
// episode becomes a draft. Each write is one any agent could have made —
// PutConcept with derived_from, the expected version and its audit row —
// and a refused one leaves its episode waiting, named in the answer with a
// reason. The mark is one request after the writes, with its audit row; a
// run cut between them is repeated without a doubled note, because a
// concept that cites the episode already is not written again. An id that
// is not an episode of the bundle refuses the call before anything is
// written.
func (s *Service) File(ctx context.Context, tok *store.Token, slug string, ids []int64) (*ConsolidateResult, error) {
	if err := checkFileIDs(ids); err != nil {
		return nil, err
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	b, err := s.bundleToMark(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	mine, err := s.repo.EpisodeIDsOfBundle(ctx, b.ID, ids)
	if err != nil {
		return nil, fmt.Errorf("file: %w", err)
	}
	if len(mine) != len(ids) {
		return nil, fmt.Errorf("%w: an episode given is not an episode of bundle %s", store.ErrNotFound, b.Slug)
	}
	episodes, err := s.episodesToFile(ctx, b.ID, ids)
	if err != nil {
		return nil, err
	}
	filed, written := make([]FiledEpisode, 0, len(episodes)), make([]int64, 0, len(episodes))
	paths := []string{}
	for i := range episodes {
		one, err := s.fileEpisode(ctx, tok, b, &episodes[i])
		if err != nil {
			s.logger.Warn("capsa: an episode is left waiting", "bundle", b.Slug, "episode", one.ID, "path", oneLine(one.Path), "reason", one.Reason)
		} else {
			written = append(written, one.ID)
			paths = append(paths, one.Path)
		}
		filed = append(filed, one)
	}
	already := leftOut(ids, episodes)
	marked := []int64{}
	if len(written) > 0 {
		audit := &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: "episode.consolidate", Extra: markExtra(slices.Compact(slices.Sorted(slices.Values(paths))), "")}
		audit.Extra["filed"] = true
		if marked, _, err = s.repo.MarkEpisodesConsolidated(ctx, b.ID, written, OutcomeApplied, paths, "", audit); err != nil {
			return nil, wrap("file", err)
		}
	}
	out := &ConsolidateResult{Bundle: b.Slug, Marked: marked, Already: already, Filed: filed}
	if out.Remaining, out.OldestAt, err = s.queueAfterMark(ctx, b); err != nil {
		return nil, err
	}
	counted := map[string]int{}
	for i := range filed {
		counted[filed[i].Outcome]++
	}
	s.logger.Info("capsa: episodes filed", "bundle", b.Slug, "appended", counted[FiledAppended], "created", counted[FiledCreated],
		"left", counted[FiledLeft], "already", len(already), "remaining", out.Remaining)
	return out, nil
}

// checkFileIDs is what a file must hold before anything is read: one to
// MaxConsolidate ids, each 1 or more.
func checkFileIDs(ids []int64) error {
	if len(ids) == 0 || len(ids) > MaxConsolidate {
		return fmt.Errorf("%w: 1..%d episodes, got %d", ErrInvalidConsolidation, MaxConsolidate, len(ids))
	}
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%w: an episode id is 1 or more, got %d", ErrInvalidConsolidation, id)
		}
	}
	return nil
}

// episodesToFile is the waiting episodes among the ids, their backlog
// vectors made when a provider answers: the nearest concept is found by
// them. A burst just remembered has no vector yet, so the batches run until
// every episode of the ids has one, the queue's oldest first — at most
// MaxConsolidate/inboxEmbedBatch rounds and one. A provider that is down,
// or one that stores nothing more, ends it: what has no vector is filed as
// a draft.
func (s *Service) episodesToFile(ctx context.Context, bundleID string, ids []int64) ([]store.QueueEpisode, error) {
	for missing := -1; ; {
		episodes, err := s.repo.EpisodesByID(ctx, bundleID, ids)
		if err != nil {
			return nil, fmt.Errorf("file: %w", err)
		}
		now := unembedded(episodes, s.episodeIdentity())
		if s.embed == nil || now == 0 || now >= missing && missing >= 0 {
			return episodes, nil
		}
		missing = now
		if _, refused, err := s.embedEpisodeBatch(ctx, bundleID, inboxEmbedBatch); err != nil && refused == 0 {
			return episodes, nil
		}
	}
}

// unembedded is how many of the episodes have no backlog vector of the
// configured model.
func unembedded(episodes []store.QueueEpisode, model string) (n int) {
	for i := range episodes {
		if len(episodes[i].Vector) == 0 || episodes[i].Model != model {
			n++
		}
	}
	return n
}

// leftOut is the ids that were given and are not among the waiting
// episodes: consolidated before.
func leftOut(ids []int64, waiting []store.QueueEpisode) []int64 {
	in := make(map[int64]bool, len(waiting))
	for i := range waiting {
		in[waiting[i].ID] = true
	}
	var out []int64
	for _, id := range ids {
		if !in[id] {
			out = append(out, id)
		}
	}
	return out
}

// queueAfterMark is what the queue holds after a mark: how many episodes
// wait and when the oldest of them happened.
func (s *Service) queueAfterMark(ctx context.Context, b *store.Bundle) (int, *time.Time, error) {
	remaining, oldest, err := s.repo.CountEpisodeQueue(ctx, b.ID)
	if err != nil {
		return 0, nil, wrap("count episode queue", err)
	}
	if oldest.IsZero() {
		return remaining, nil, nil
	}
	at := oldest.UTC()
	return remaining, &at, nil
}

// fileEpisode stores one waiting episode: under the Notes of the concept it
// is nearest to, or as a draft of its own. A refusal names its reason; any
// other error is a failure.
func (s *Service) fileEpisode(ctx context.Context, tok *store.Token, b *store.Bundle, e *store.QueueEpisode) (FiledEpisode, error) {
	one := FiledEpisode{ID: e.ID, Outcome: FiledLeft}
	c, near, err := s.nearestConcept(ctx, tok, b, e)
	switch {
	case err != nil:
		one.Reason = "failed"
		return one, err
	case near:
		one.Path, one.Outcome, err = s.appendNote(ctx, tok, b, c, e)
	default:
		one.Path, one.Outcome, err = s.createNote(ctx, tok, b, e)
	}
	if err != nil {
		one.Outcome, one.Reason = FiledLeft, leftReason(err)
		if one.Reason == "failed" {
			s.logger.Warn("capsa: filing an episode failed", "bundle", b.Slug, "episode", e.ID, "error", oneLine(shortErr(err)))
		}
	}
	return one, err
}

// leftReason is why a write was refused, in a word an agent acts on.
func leftReason(err error) string {
	for _, known := range [][2]any{{ErrHumanReviewed, "human-reviewed"}, {ErrTaskBody, "task"}, {store.ErrLeaseHeld, "lease held"},
		{store.ErrVersionConflict, "version conflict"}, {ErrInvalidConcept, "no title or path taken"}} {
		sentinel, reason := known[0].(error), known[1].(string)
		if errors.Is(err, sentinel) {
			return reason
		}
	}
	return "failed"
}

// nearestConcept is the concept the episode is nearest to, when its backlog
// vector finds one at FileFloor or more: current knowledge of the bundle
// the token may read, never a task. Without a vector of the configured
// model there is none.
func (s *Service) nearestConcept(ctx context.Context, tok *store.Token, b *store.Bundle, e *store.QueueEpisode) (*store.Concept, bool, error) {
	if len(e.Vector) == 0 || e.Model != s.episodeIdentity() {
		return nil, false, nil
	}
	hits, err := s.repo.SearchVector(ctx, e.Vector, &store.Filter{BundleID: b.ID, BundleIDs: tok.BundleIDs, EmbeddingModel: s.chunkIdentity()}, 1)
	if err != nil {
		return nil, false, wrap("file: the nearest concept", err)
	}
	found := collapseCandidates(hits)
	if len(found) == 0 || found[0].Score < FileFloor {
		return nil, false, nil
	}
	c, err := s.repo.GetConceptOf(ctx, b, NormalizePath(found[0].Path))
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil // gone between the search and the read: a draft of its own
	}
	if err != nil {
		return nil, false, fmt.Errorf("file: get concept: %w", err)
	}
	return c, true, nil
}

// appendNote files an episode under the Notes section of a concept: the
// section's text with the bullet after it, or the section added at the end
// of the body. A concept that cites the episode already has the note: a run
// cut between the write and the mark, and nothing is written again.
func (s *Service) appendNote(ctx context.Context, tok *store.Token, b *store.Bundle, c *store.Concept, e *store.QueueEpisode) (path, outcome string, err error) {
	cites, err := citesEpisode(c.Content, e.ID)
	if err != nil || cites {
		return c.Path, FiledAppended, err
	}
	edit, err := notesEdit(c.Content, noteBullet(e))
	if err != nil {
		return c.Path, "", err
	}
	if _, _, err = s.EditConcept(ctx, tok, b.Slug, c.Path, edit, ExpectVersion(c.Version), DerivedFrom([]int64{e.ID})); err != nil {
		return c.Path, "", err
	}
	return c.Path, FiledAppended, nil
}

// notesEdit is the edit that adds a bullet to a concept's Notes section:
// the text the section has with the bullet after it, or — when the body has
// no such section — the section appended. Two are refused: the first would
// be a guess.
func notesEdit(content, bullet string) (*Edit, error) {
	_, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return nil, ErrInvalidConcept
	}
	o := okf.SplitSections(body)
	matches := o.FindAll(notesTitle)
	switch len(matches) {
	case 1:
		return &Edit{Section: notesTitle, Content: ownText(body, o, matches[0]) + "\n\n" + bullet}, nil
	case 0:
		return &Edit{Section: notesHeading, Content: bullet, Append: true}, nil
	}
	return nil, fmt.Errorf("%w: the body has %d sections named Notes", ErrInvalidSection, len(matches))
}

// citesEpisode says whether a concept file names the episode in its
// x-capsa-derived-from.
func citesEpisode(content string, id int64) (bool, error) {
	c, err := okf.ParseConcept("", "", []byte(content))
	if err != nil {
		return false, fmt.Errorf("parse concept: %w", err)
	}
	return slices.Contains(derivedFromOf(c.Frontmatter), id), nil
}

// noteBullet is an episode's text as one bullet: the day it happened, a
// colon, its text. A line after the first is indented, so the bullet stays
// one item.
func noteBullet(e *store.QueueEpisode) string {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(e.Content), "\r\n", "\n"), "\n")
	for i := 1; i < len(lines); i++ {
		if lines[i] != "" {
			lines[i] = "  " + lines[i]
		}
	}
	return "- " + e.HappenedAt.UTC().Format("2006-01-02") + ": " + strings.Join(lines, "\n")
}

// createNote files an episode as a concept of its own: a draft of type Note
// under notes/ of the bundle, its title the first line of the text. A path that another
// concept takes gets the episode's id after its title; a Task is left
// alone, claimed or not: the task tools write it. A concept that cites the
// episode already has the note of a run cut before its mark.
func (s *Service) createNote(ctx context.Context, tok *store.Token, b *store.Bundle, e *store.QueueEpisode) (path, outcome string, err error) {
	title := noteTitle(e.Content)
	if title == "" {
		return "", "", fmt.Errorf("%w: the first line of the episode names no title", ErrInvalidConcept)
	}
	base := notesDir + titleSlug(title)
	for _, candidate := range []string{base, base + "-" + strconv.FormatInt(e.ID, 10)} {
		stored, err := s.repo.GetConceptOf(ctx, b, candidate)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if _, _, err = s.PutConcept(ctx, tok, b.Slug, candidate, noteFile(title, e.Content), MustNotExist(), DerivedFrom([]int64{e.ID})); err != nil {
				return candidate, "", err
			}
			return candidate, FiledCreated, nil
		case err != nil:
			return "", "", fmt.Errorf("file: get concept: %w", err)
		}
		if cites, cerr := citesEpisode(stored.Content, e.ID); cerr == nil && cites {
			return stored.Path, FiledCreated, nil
		}
		if stored.Type == okf.TaskType {
			return stored.Path, "", fmt.Errorf("%w: %s", ErrTaskBody, stored.Path)
		}
	}
	return "", "", fmt.Errorf("%w: %s is taken by another concept", ErrInvalidConcept, base)
}

// noteTitle is an episode's first line, trimmed: one line.
func noteTitle(content string) string {
	line, _, _ := strings.Cut(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	return strings.TrimSpace(line)
}

// noteFile is the concept file of an episode filed alone: a draft of type
// Note, its title the first line, the episode's text as the body. The
// episode is cited by the write (DerivedFrom).
func noteFile(title, text string) string {
	var out strings.Builder
	out.WriteString("---\ntype: Note\n")
	writeYAML(&out, "title", title)
	out.WriteString("status: " + okf.StatusDraft + "\n")
	writeBody(&out, "---\n", text)
	return out.String()
}
