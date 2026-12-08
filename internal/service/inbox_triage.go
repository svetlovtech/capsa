package service

// Triage: what an episode's text says of itself, with no model.

import (
	"context"
	"strconv"
	"strings"
	"unicode"

	"github.com/svetlovtech/capsa/internal/store"
)

// thinLetters is how many letters a note needs to say something. Fewer is
// thin: a greeting, a test.
const thinLetters = 8

// EpisodeTriage is what the text of an episode says of itself: a duplicate
// of knowledge that is already there, or a note too thin to keep. A
// suggestion with its score, never a decision: the agent reads the episode.
type EpisodeTriage struct {
	// Kind is "duplicate" or "thin".
	Kind string `json:"kind"`
	// Of is what a duplicate repeats: a concept as its bundle's slug and
	// its path, or an episode as its id.
	Of string `json:"of,omitempty"`
	// Score is 1 for a duplicate: one is named only when the two texts are
	// the same once case, whitespace and punctuation are put aside. For a
	// thin note it is the share of thinLetters its letters reach.
	Score float32 `json:"score"`
}

// triageItems gives each episode of the window its triage, in this order:
// a duplicate of a chunk of a concept the page names as a candidate — the
// texts equal once normalised; a duplicate of an older episode of the same
// window, the smallest id with that text; a thin note. An episode that is
// none of them has none. The chunk texts come through the store, one read
// for the page; the episodes compared are the page's own, so an older
// episode on an earlier page is not named.
func (s *Service) triageItems(ctx context.Context, b *store.Bundle, episodes []store.QueueEpisode, items []InboxEpisodeItem, candidates []string) error {
	texts, err := s.repo.ChunkTextsOf(ctx, conceptKeys(b.Slug, candidates))
	if err != nil {
		return wrap("inbox triage", err)
	}
	known := map[string]string{} // a chunk's normalised text: the first concept that has it
	for _, path := range candidates {
		for _, text := range texts[path] {
			if n := normaliseText(text); n != "" {
				if _, seen := known[n]; !seen {
					known[n] = b.Slug + "/" + path
				}
			}
		}
	}
	oldest := map[string]int64{} // an episode's normalised text: the smallest id
	for i := range episodes {
		n := normaliseText(episodes[i].Content)
		if n == "" {
			continue
		}
		if path, seen := known[n]; seen {
			items[i].Triage = &EpisodeTriage{Kind: "duplicate", Of: path, Score: 1}
		} else if id, seen := oldest[n]; seen {
			items[i].Triage = &EpisodeTriage{Kind: "duplicate", Of: strconv.FormatInt(id, 10), Score: 1}
		} else if count := letters(episodes[i].Content); count < thinLetters {
			items[i].Triage = &EpisodeTriage{Kind: "thin", Score: float32(count) / thinLetters}
		}
		if _, seen := oldest[n]; !seen {
			oldest[n] = episodes[i].ID
		}
	}
	return nil
}

// conceptKeys is each candidate's key: the bundle's slug and its path.
func conceptKeys(slug string, paths []string) []string {
	out := make([]string, len(paths))
	for i := range paths {
		out[i] = slug + "/" + paths[i]
	}
	return out
}

// normaliseText is a text with its case, its whitespace and its punctuation
// put aside: lower case, every run of what is neither a letter nor a digit
// one space, trimmed.
func normaliseText(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, text))), " ")
}

// letters is how many letters a text has.
func letters(text string) (n int) {
	for _, r := range text {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}
