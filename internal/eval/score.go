// Package eval measures retrieval through the product: the file-level metrics of `capsa eval` over hit
// lists, and the run behind `capsa eval run`.
//
// The definitions are those of scripts/recompute_agentops.py, ported to the letter — the rounding included —
// so that one arm stands in one table with every figure that script computed; what each one means is in
// docs/benchmark.md. A question set and a hit list are private material: nothing here logs them, and what
// a run records is aggregates and ids.
package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Categories preserves the original report order for the agentops set; additional categories in the
// input follow in lexical order.
var categories = []string{"exact", "morph", "paraphrase", "xling", "multi", "current"}

// Question is one of a question set. Gold holds the files that answer it — whole paths,
// `<bundle>/<path>.md` — and is empty for a negative: a question whose answer is in no file, left out of
// the recall and counted only as "returned anything".
type Question struct {
	ID       string   `json:"id"`
	Question string   `json:"question"`
	Category string   `json:"category"`
	Gold     []string `json:"gold"`
	// Passage, when the example names its passage, is what the right excerpt of a gold file holds; it is
	// asked of every gold file of the example. nil — or a judgment naming neither field — is a path-only
	// example: it loads and scores by its file, and takes no part in the passage figures.
	Passage *judgment `json:"passage,omitempty"`
}

// Judgment is an example's passage judgment: the section a hit must stand under and the fact its text
// must hold. Either names the right excerpt — a hit under the heading or containing the fact is right —
// so a judgment may name one alone.
type judgment struct {
	// Heading is the section's text as the file writes it: a hit stands under it when its breadcrumb is
	// it or ends with it, letters' case and whitespace aside.
	Heading string `json:"heading,omitempty"`
	// Fact is a short verified fact the right excerpt contains, letters' case and whitespace aside.
	Fact string `json:"fact,omitempty"`
}

// none: a judgment that names neither field judges nothing.
func (j *judgment) none() bool { return j == nil || j.Heading == "" && j.Fact == "" }

// Hits is one answer in the runner's shape (evalrun.py, `capsa eval run --raw`): the files of a
// `memory_search` answer in answer order — a path without the bundle and without ".md", as the tool spells
// it — and the mode that answered.
type Hits struct {
	Paths []string `json:"paths"`
	Mode  string   `json:"mode,omitempty"`
	// OtherBundles maps zero-based positions outside the imported corpus to their slugs.
	// Old hit lists have only paths, all relative to the corpus.
	OtherBundles map[int]string `json:"other_bundles,omitempty"`
	// Passage is a run's judgment, a flag a hit beside Paths: true when the hit is a gold file whose
	// excerpt was judged right. A flag alone, never a text. A hit list the run did not judge has none,
	// and scores by its file alone.
	Passage []bool `json:"passage,omitempty"`
}

// CategoryScore is R@5 over the answerable questions of one category.
type categoryScore struct {
	Category string  `json:"category"`
	R5       float64 `json:"R@5"`
	N        int     `json:"n"`
}

// Metrics are one arm's figures over a question set, as recompute_agentops.py prints them: the recall
// at four cuts and MRR@10, rounded as it rounds them.
type metrics struct {
	Questions  int     `json:"questions"`
	Answerable int     `json:"answerable"`
	Negative   int     `json:"negative"`
	R1         float64 `json:"R@1"`
	R3         float64 `json:"R@3"`
	R5         float64 `json:"R@5"`
	R10        float64 `json:"R@10"`
	MRR10      float64 `json:"MRR@10"`
	// ByCategory is R@5 of every category that has an answerable question, in the original category
	// order, then any additional named categories.
	ByCategory []categoryScore `json:"R@5_by_category"`
	// NegativesReturned is how many of the negatives got an answer.
	NegativesReturned int `json:"negative_returned"`
	// Passage is the figures by passage over the examples judged by passage: nil when there is none,
	// and then the file figures are all there are.
	Passage *PassageFigures `json:"passage,omitempty"`
}

// PassageFigures are the figures by passage: over the examples judged by passage — those that carry a
// judgment and whose hit list a run judged — the recall at the four cuts and MRR@10, where a hit is a
// gold file whose first hit carries a right excerpt, and the place of that hit by id, 0 when none does.
// Judged, how many examples they are read over, stands beside them. They are apart from the figures by
// file and move none of them.
type PassageFigures struct {
	Judged int            `json:"judged"`
	R1     float64        `json:"R@1"`
	R3     float64        `json:"R@3"`
	R5     float64        `json:"R@5"`
	R10    float64        `json:"R@10"`
	MRR10  float64        `json:"MRR@10"`
	Rank   map[string]int `json:"rank"`
}

// Result is one arm over a question set: the metrics, and the rank of the gold file of every
// answerable question by id — its position among the first distinct files of the answer, 0 when no gold
// file is among them. The ranks are what two arms are compared on, question by question.
type result struct {
	metrics
	Ranks map[string]int `json:"rank"`
}

var (
	// ErrDuplicateID: a question id twice in a set.
	errDuplicateID = errors.New("capsa eval: a question id twice in the set")
	// ErrGoldPath: a gold file without a bundle prefix (`<bundle>/<path>`).
	errGoldPath = errors.New("capsa eval: a gold file without a bundle prefix")
	// ErrIncompleteArm: an answerable question the hit list has no answer for.
	errIncompleteArm = errors.New("capsa eval: the hit list has no answer for an answerable question")
	// ErrNoAnswerable: a question set with no answerable question.
	errNoAnswerable = errors.New("capsa eval: the question set has no answerable question")
)

// Score computes one arm over a question set, by recompute_agentops.py's definitions: a hit is a
// gold file among the first k distinct files of the answer, in answer order; MRR counts the ranks 1 to 10
// over the answerable questions; a negative is left out of the recall and counted when its answer
// returned anything. A gold file is matched as the tool spells it: the bundle dropped, ".md" removed.
func score(qs []Question, arm map[string]Hits) (*result, error) {
	m := metrics{Questions: len(qs)}
	answerable, err := answerables(qs)
	if err != nil {
		return nil, err
	}
	m.Answerable, m.Negative = len(answerable), len(qs)-len(answerable)
	if m.Answerable == 0 {
		return nil, errNoAnswerable
	}
	ranks, missing, err := ranksOf(answerable, arm)
	if err != nil {
		return nil, err
	}
	if missing > 0 {
		return nil, fmt.Errorf("%w: %d of %d", errIncompleteArm, missing, m.Answerable)
	}
	s := &result{Ranks: ranks}
	// The sum runs in the set's order, as the script's does: floating-point
	// addition is not commutative at the last digit.
	cut := make([]int, 0, m.Answerable)
	reciprocal := 0.0
	for _, q := range answerable {
		r := s.Ranks[q.ID]
		cut = append(cut, r)
		if r >= 1 && r <= 10 {
			reciprocal += 1 / float64(r)
		}
	}
	m.R1, m.R3, m.R5, m.R10 = recall(cut, 1), recall(cut, 3), recall(cut, 5), recall(cut, 10)
	m.MRR10 = rounded(reciprocal/float64(m.Answerable), 3)
	m.ByCategory = recallByCategory(answerable, s.Ranks)
	m.NegativesReturned = negativesReturned(qs, arm)
	if m.Passage, err = passageFigures(answerable, arm); err != nil {
		return nil, err
	}
	s.metrics = m
	return s, nil
}

// passageFigures are the figures by passage over the examples judged by passage, in the set's order as
// the file figures are — a sum of reciprocals depends on it at the last digit. None judged: nil.
func passageFigures(answerable []Question, arm map[string]Hits) (*PassageFigures, error) {
	p := &PassageFigures{Rank: map[string]int{}}
	cut := make([]int, 0, len(answerable))
	reciprocal := 0.0
	for _, q := range answerable {
		hits := arm[q.ID]
		if q.Passage.none() || !hits.judged() {
			continue
		}
		want, err := goldFilesOf(q)
		if err != nil {
			return nil, err
		}
		r := hits.passageRank(want)
		p.Rank[q.ID] = r
		cut = append(cut, r)
		if r >= 1 && r <= 10 {
			reciprocal += 1 / float64(r)
		}
	}
	if len(cut) == 0 {
		return nil, nil
	}
	p.Judged = len(cut)
	p.R1, p.R3, p.R5, p.R10 = recall(cut, 1), recall(cut, 3), recall(cut, 5), recall(cut, 10)
	p.MRR10 = rounded(reciprocal/float64(p.Judged), 3)
	return p, nil
}

// judged says a run judged the hit list: a flag for every hit. An answer with no hit is judged.
func (h Hits) judged() bool { return len(h.Passage) == len(h.Paths) }

// passageRank is the 1-based place, among the first distinct files, of the first gold file whose hit —
// the file's first, the excerpt an answer opens on — was judged right; 0 when none is.
func (h Hits) passageRank(gold map[scoredFile]struct{}) int {
	seen := make(map[scoredFile]struct{}, len(h.Paths))
	place := 0
	for i, path := range h.Paths {
		f := scoredFile{other: h.OtherBundles[i], path: path}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		place++
		if _, ok := gold[f]; ok && h.Passage[i] {
			return place
		}
	}
	return 0
}

// WrongExcerpt is the ids, sorted, of the judged questions whose right file is among the first five of
// the answer and opens a wrong excerpt there: the file's place is not a passage hit's. Nil for a
// document that was not judged by passage.
func wrongExcerpt(doc *Scored) []string {
	if doc.Passage == nil {
		return nil
	}
	var out []string
	for _, id := range slices.Sorted(maps.Keys(doc.Passage.Rank)) {
		if r := doc.Rank[id]; r >= 1 && r <= 5 && doc.Passage.Rank[id] != r {
			out = append(out, id)
		}
	}
	return out
}

// answerables is the set's questions with a gold file, in the set's order; a question id twice is
// refused at the second one.
func answerables(qs []Question) ([]Question, error) {
	var answerable []Question
	seen := make(map[string]struct{}, len(qs))
	for _, q := range qs {
		if _, dup := seen[q.ID]; dup {
			return nil, fmt.Errorf("%w: %s", errDuplicateID, q.ID)
		}
		seen[q.ID] = struct{}{}
		if len(q.Gold) > 0 {
			answerable = append(answerable, q)
		}
	}
	return answerable, nil
}

// scoredFile identifies a document relative to the corpus. Its source directory
// may have been imported under a different slug. Other bundles still occupy ranks.
type scoredFile struct {
	other string
	path  string
}

func goldFilesOf(q Question) (map[scoredFile]struct{}, error) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	want := make(map[scoredFile]struct{}, len(q.Gold))
	for _, g := range q.Gold {
		_, rest, found := strings.Cut(g, "/")
		if !found {
			return nil, fmt.Errorf("%w: question %s", errGoldPath, q.ID)
		}
		want[scoredFile{path: strings.TrimSuffix(rest, ".md")}] = struct{}{}
	}
	return want, nil
}

// ranksOf is each answerable question's rank — the 1-based position of its first gold file among
// the first distinct files of its answer, 0 when none is one — and how many answers the arm lacks.
func ranksOf(answerable []Question, arm map[string]Hits) (byQuestion map[string]int, lacking int, err error) {
	ranks := make(map[string]int, len(answerable))
	var missing int
	for _, q := range answerable {
		hits, ok := arm[q.ID]
		if !ok {
			missing++
			continue
		}
		want, err := goldFilesOf(q)
		if err != nil {
			return nil, missing, err
		}
		ranks[q.ID] = rank(hits.distinct(), want)
	}
	return ranks, missing, nil
}

// recallByCategory is R@5 by category: the known ones in categories' order, then any other, by name.
func recallByCategory(answerable []Question, ranks map[string]int) []categoryScore {
	grouped := make(map[string][]int)
	for _, q := range answerable {
		if q.Category != "" {
			grouped[q.Category] = append(grouped[q.Category], ranks[q.ID])
		}
	}
	var out []categoryScore
	for _, c := range categories {
		if of := grouped[c]; len(of) > 0 {
			out = append(out, categoryScore{Category: c, R5: recall(of, 5), N: len(of)})
			delete(grouped, c)
		}
	}
	for _, c := range slices.Sorted(maps.Keys(grouped)) {
		of := grouped[c]
		out = append(out, categoryScore{Category: c, R5: recall(of, 5), N: len(of)})
	}
	return out
}

// negativesReturned is how many questions without a gold file got an answer.
func negativesReturned(qs []Question, arm map[string]Hits) int {
	var n int
	for _, q := range qs {
		if len(q.Gold) == 0 && len(arm[q.ID].Paths) > 0 {
			n++
		}
	}
	return n
}

// distinct keeps each file once, in the order of its first appearance: a hit is looked for among
// the first k.
func (h Hits) distinct() []scoredFile {
	seen := make(map[scoredFile]struct{}, len(h.Paths))
	out := make([]scoredFile, 0, len(h.Paths))
	for i, path := range h.Paths {
		f := scoredFile{other: h.OtherBundles[i], path: path}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

// rank is the 1-based position of the first gold file among the files, and 0 when none of them is one.
func rank(files []scoredFile, gold map[scoredFile]struct{}) int {
	for i, f := range files {
		if _, ok := gold[f]; ok {
			return i + 1
		}
	}
	return 0
}

// recall is the script's: a hundred times the share of the ranks within the cut (1 to k), to one decimal.
func recall(ranks []int, k int) float64 {
	hits := 0
	for _, r := range ranks {
		if r >= 1 && r <= k {
			hits++
		}
	}
	return rounded(100*float64(hits)/float64(len(ranks)), 1)
}

// rounded is Python's round(x, n): the binary double cut to n decimals, a tie
// to an even last digit. strconv rounds the exact decimal expansion of the
// double the way Python's does, so a figure lands where the script's did.
func rounded(x float64, n int) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', n, 64), 64)
	return v
}

// LoadQuestions reads a question set from its JSON file: a list of questions.
func LoadQuestions(path string) ([]Question, error) {
	raw, err := os.ReadFile(path) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return nil, fmt.Errorf("read the question set: %w", err)
	}
	var qs []Question
	if err := json.Unmarshal(raw, &qs); err != nil {
		return nil, shapeError("the question set is not a list of questions", err)
	}
	return qs, nil
}

// LoadArm reads a hit list in the runner's shape — {"raw": {id: {"paths": …,
// "mode": …}}} — as evalrun.py and `capsa eval run --raw` write it.
func LoadArm(path string) (map[string]Hits, error) {
	raw, err := os.ReadFile(path) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return nil, fmt.Errorf("read the hit list: %w", err)
	}
	var kept struct {
		Raw map[string]Hits `json:"raw"`
	}
	if err := json.Unmarshal(raw, &kept); err != nil {
		return nil, shapeError("the hit list is not in the runner's shape", err)
	}
	if kept.Raw == nil {
		return nil, errors.New("the hit list has no \"raw\": it is not in the runner's shape")
	}
	return kept.Raw, nil
}

// shapeError words a file that is not what it should be without quoting it:
// a JSON syntax error's message carries a character of the file, and a
// question set is private material. Its offset is kept — where it broke.
func shapeError(what string, err error) error {
	if se, ok := errors.AsType[*json.SyntaxError](err); ok {
		return fmt.Errorf("%s: not valid JSON, a syntax error at byte %d", what, se.Offset)
	}
	return fmt.Errorf("%s: %w", what, err)
}
