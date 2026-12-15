package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Scored is what a comparison reads: the figures of one arm over a question set and the rank of the
// gold of every answerable question, by id. A run's JSON (Report, schema 1) carries these fields under
// these names, and `capsa eval score` writes exactly them for a kept answer — one reader takes both.
// Aggregates and ids only.
type Scored struct {
	Schema int       `json:"schema"`
	At     time.Time `json:"at"`
	// Source is the hit list the document was scored from (its base name); "" for a run, whose arm is in its own document.
	Source     string          `json:"source,omitempty"`
	Answerable int             `json:"answerable"`
	Negative   int             `json:"negative"`
	Metrics    Figures         `json:"metrics"`
	ByCategory []CategoryScore `json:"by_category"`
	Rank       map[string]int  `json:"rank"`
	// Modes counts, over a kept answer's questions, the mode each answer came in as the tool reported it.
	Modes map[string]int `json:"modes,omitempty"`
	// Split is the figures over dev, over holdout and over the whole set
	// against a split file (--split): nil for a document scored without one.
	Split *Columns `json:"split,omitempty"`
	// Arm is the arm a run's JSON names — its search mode and its reranker — as a gate matches it: nil for
	// a scored hit list, which names none.
	Arm *Arm `json:"arm,omitempty"`
	// Gate is the gate file the run was run under (run --gate): nil without one and for a scored hit list.
	Gate *GateRecord `json:"gate,omitempty"`
	// Passage is the figures by passage — nil for a document that judged none, and then a comparison
	// reads no passage of it.
	Passage *PassageFigures `json:"passage,omitempty"`

	// column says the document is one column of a split (OnHoldout): no negative is counted in it.
	column bool
}

// DefaultMaxDrop is the most a comparison lets a run drop, in questions: one — the noise of a second
// import, which moves one or two questions. A gate on one import asks for 0.
const DefaultMaxDrop = 1.0

var (
	// ErrNotScored: a file that is not a document of `capsa eval`, or one without the rank of every answerable question.
	ErrNotScored = errors.New("capsa eval: not a document of capsa eval")
	// ErrDifferentQuestions: two documents that scored different questions.
	ErrDifferentQuestions = errors.New("capsa eval: the two documents scored different questions")
)

// ScoreKept scores a kept answer in the runner's shape over a question set: the document a comparison
// reads, as a run's JSON does. Source names the hit list.
func ScoreKept(qs []Question, arm map[string]Hits, source string, at time.Time) (*Scored, error) {
	s, err := Score(qs, arm)
	if err != nil {
		return nil, err
	}
	doc := &Scored{
		Schema: Schema, At: at, Source: source,
		Answerable: s.Answerable, Negative: s.Negative,
		Metrics:    Figures{R1: s.R1, R3: s.R3, R5: s.R5, R10: s.R10, MRR10: s.MRR10, NegativesReturned: s.NegativesReturned},
		ByCategory: s.ByCategory, Rank: s.Ranks, Passage: s.Passage, Modes: map[string]int{},
	}
	for _, h := range arm {
		if h.Mode != "" {
			doc.Modes[h.Mode]++
		}
	}
	return doc, nil
}

// LoadScored reads a run's JSON or a scored hit list. Unknown fields are left alone: a run's document
// carries its arm, its import and its corpus. A file without the rank of every answerable question is
// refused: the paired counts and the gate are computed from the ranks.
func LoadScored(path string) (*Scored, error) {
	raw, err := os.ReadFile(path) // #nosec G703 -- the operator's file, read-only
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	var doc Scored
	if err := json.Unmarshal(raw, &doc); err != nil {
		// The worded error is joined as text: a document's syntax error is
		// ErrNotScored's to name, and no caller unwraps a character of it.
		return nil, fmt.Errorf("%w: %s", ErrNotScored, shapeError(filepath.Base(path), err).Error())
	}
	switch {
	case doc.Schema != Schema:
		return nil, fmt.Errorf("%w: %s (schema %d; this binary reads %d)", ErrNotScored, filepath.Base(path), doc.Schema, Schema)
	case len(doc.Rank) == 0 || len(doc.Rank) != doc.Answerable:
		return nil, fmt.Errorf("%w: %s carries the rank of %d questions and says %d answerable — score it first", ErrNotScored, filepath.Base(path), len(doc.Rank), doc.Answerable)
	}
	return &doc, nil
}

// WriteScored writes a scored document to path, replaced, through a
// temporary file of its directory — made when it is not there yet.
func WriteScored(path string, doc *Scored) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("the output directory: %w", err)
	}
	return writeJSON(path, doc, 0o644)
}

// Comparison is one scored document against another: after against before. The figures are the two
// documents' as they record them; the paired counts, the ranks changed and the drop are computed from
// their ranks. A drop is positive: what the after-document lost.
type Comparison struct {
	Schema int `json:"schema"`
	// Before and After are the two files' base names.
	Before     string `json:"before"`
	After      string `json:"after"`
	Answerable int    `json:"answerable"`
	// Metrics is every metric with its difference, after less before.
	Metrics []MetricDiff `json:"metrics"`
	// ByCategory is R@5 by category with its difference, for the categories both documents name.
	ByCategory []CategoryDiff `json:"by_category"`
	// Paired is, at each cut, how many questions are within it in both documents, in the before one alone and in the after one alone.
	Paired []Paired `json:"paired"`
	// RankChanged is how many questions have another rank.
	RankChanged int  `json:"rank_changed"`
	Drop        Drop `json:"drop"`
	// MaxDrop is the most a run may drop, in questions (--max-drop-r5); Regression says whether it did.
	MaxDrop    float64 `json:"max_drop_questions"`
	Regression bool    `json:"regression"`
	// Holdout is the same comparison over the holdout's questions alone
	// (OnHoldout): nil without a split. The gate is its verdict when it is there.
	Holdout *Comparison `json:"holdout,omitempty"`
	// Split is the split the holdout was read by — on the holdout's own comparison alone.
	Split string `json:"split,omitempty"`
	// Judged is the verdict of a gate file on the holdout's comparison (Judge): nil without one.
	Judged *GateVerdict `json:"gate,omitempty"`
	// Passage is every figure by passage with its difference, when both documents were judged by
	// passage; nil otherwise. The gate reads none of them.
	Passage []MetricDiff `json:"passage,omitempty"`
	// PassageJudged is how many examples each document's figures by passage are read over, when both
	// carry them.
	PassageJudged *PassageJudged `json:"passage_judged,omitempty"`
	// WrongExcerptBefore and WrongExcerptAfter are the ids — sorted, alone — of the questions whose
	// right file is among the first five and opens a wrong excerpt there, in each document: nil for one
	// that was not judged by passage.
	WrongExcerptBefore []string `json:"wrong_excerpt_before,omitempty"`
	WrongExcerptAfter  []string `json:"wrong_excerpt_after,omitempty"`
}

// PassageJudged is the count of the examples judged by passage in each of the two documents.
type PassageJudged struct {
	Before int `json:"before"`
	After  int `json:"after"`
}

// MetricDiff is one metric in the two documents and its difference.
type MetricDiff struct {
	Metric string  `json:"metric"`
	Before float64 `json:"before"`
	After  float64 `json:"after"`
	Diff   float64 `json:"diff"`
}

// CategoryDiff is R@5 of one category in the two documents.
type CategoryDiff struct {
	Category string  `json:"category"`
	Before   float64 `json:"before"`
	After    float64 `json:"after"`
	Diff     float64 `json:"diff"`
	N        int     `json:"n"`
}

// Paired is one cut's counts: both · only the before · only the after.
type Paired struct {
	Cut        int `json:"cut"`
	Both       int `json:"both"`
	OnlyBefore int `json:"only_before"`
	OnlyAfter  int `json:"only_after"`
}

// Drop is what the after-document lost, in questions: R@5 by the questions
// that left its first five and were not replaced; MRR@10 by the reciprocal
// rank lost — a question at rank 1 being one, at rank 5 a fifth.
type Drop struct {
	R5    int     `json:"R@5_questions"`
	MRR10 float64 `json:"MRR@10_questions"`
}

// cuts are the cuts the paired counts are made at.
var cuts = [3]int{1, 5, 10}

// Compare sets after against before: the two documents must have scored the same answerable
// questions, by id — a comparison of different questions says nothing. The names are the files', for the document.
func Compare(before, after *Scored, beforeName, afterName string) (*Comparison, error) {
	if len(before.Rank) != len(after.Rank) || !slices.Equal(slices.Sorted(maps.Keys(before.Rank)), slices.Sorted(maps.Keys(after.Rank))) {
		return nil, fmt.Errorf("%w: %s and %s, %d ids in both", ErrDifferentQuestions, beforeName, afterName, common(before.Rank, after.Rank))
	}
	c := &Comparison{Schema: Schema, Before: beforeName, After: afterName, Answerable: before.Answerable}
	c.Metrics = metricDiffs(before, after)
	c.ByCategory = categoryDiffs(before, after)
	c.Passage = passageDiffs(before, after)
	if c.Passage != nil {
		c.PassageJudged = &PassageJudged{Before: before.Passage.Judged, After: after.Passage.Judged}
	}
	c.WrongExcerptBefore, c.WrongExcerptAfter = WrongExcerpt(before), WrongExcerpt(after)
	c.pair(before, after)
	return c, nil
}

// passageDiffs is every figure by passage before and after, when both documents carry them.
func passageDiffs(before, after *Scored) []MetricDiff {
	if before.Passage == nil || after.Passage == nil {
		return nil
	}
	b, a := before.Passage, after.Passage
	vals := []metricDiff{
		{"R@1", b.R1, a.R1}, {"R@3", b.R3, a.R3}, {"R@5", b.R5, a.R5}, {"R@10", b.R10, a.R10}, {mrr10Metric, b.MRR10, a.MRR10},
	}
	out := make([]MetricDiff, 0, len(vals))
	for _, m := range vals {
		out = append(out, MetricDiff{Metric: m.name, Before: m.before, After: m.after, Diff: difference(m.after, m.before, decimalsOf(m.name))})
	}
	return out
}

type metricDiff struct {
	name          string
	before, after float64
}

// metricDiffs is every metric before and after, with its difference at the metric's decimals. A
// negative has no rank: a column of a split counts the negatives returned as well.
func metricDiffs(before, after *Scored) []MetricDiff {
	vals := []metricDiff{
		{"R@1", before.Metrics.R1, after.Metrics.R1},
		{"R@3", before.Metrics.R3, after.Metrics.R3},
		{"R@5", before.Metrics.R5, after.Metrics.R5},
		{"R@10", before.Metrics.R10, after.Metrics.R10},
		{mrr10Metric, before.Metrics.MRR10, after.Metrics.MRR10},
	}
	if !before.column {
		vals = append(vals, metricDiff{"negative_returned", float64(before.Metrics.NegativesReturned), float64(after.Metrics.NegativesReturned)})
	}
	out := make([]MetricDiff, 0, len(vals))
	for _, m := range vals {
		out = append(out, MetricDiff{Metric: m.name, Before: m.before, After: m.after, Diff: difference(m.after, m.before, decimalsOf(m.name))})
	}
	return out
}

// categoryDiffs is R@5 by category for the categories both documents have, in before's order.
func categoryDiffs(before, after *Scored) []CategoryDiff {
	afterBy := make(map[string]CategoryScore, len(after.ByCategory))
	for _, cat := range after.ByCategory {
		afterBy[cat.Category] = cat
	}
	var out []CategoryDiff
	for _, b := range before.ByCategory {
		if a, ok := afterBy[b.Category]; ok {
			out = append(out, CategoryDiff{Category: b.Category, Before: b.R5, After: a.R5, Diff: difference(a.R5, b.R5, 1), N: b.N})
		}
	}
	return out
}

// pair fills the ranks changed, the paired counts of each cut and the drop
// from one walk of the ids, in their order: a sum of reciprocals depends on
// it at the last digit.
func (c *Comparison) pair(before, after *Scored) {
	var withinBefore, withinAfter, both [len(cuts)]int
	var reciprocal [2]float64
	for _, id := range slices.Sorted(maps.Keys(before.Rank)) {
		b, a := before.Rank[id], after.Rank[id]
		if a != b {
			c.RankChanged++
		}
		reciprocal[0] += reciprocalRank(b)
		reciprocal[1] += reciprocalRank(a)
		for i, k := range cuts {
			wb, wa := within(b, k), within(a, k)
			withinBefore[i] += wb
			withinAfter[i] += wa
			both[i] += wb & wa
		}
	}
	for i, k := range cuts {
		c.Paired = append(c.Paired, Paired{Cut: k, Both: both[i], OnlyBefore: withinBefore[i] - both[i], OnlyAfter: withinAfter[i] - both[i]})
	}
	c.Drop = Drop{R5: withinBefore[1] - withinAfter[1], MRR10: rounded(reciprocal[0]-reciprocal[1], 3)}
}

// OnHoldout sets the same comparison over the holdout's questions alone, by a split: the paired
// counts, the ranks changed and the drop are the holdout column's, and the gate — the exit code of
// `capsa eval compare` — is its verdict. The documents are refused when a question of either is in
// neither column of the split, or when one was split as another set.
func (c *Comparison) OnHoldout(split *Split, before, after *Scored, maxDrop float64) error {
	cb, err := split.Columns(before.Rank, before.Metrics, splitOf(before))
	if err != nil {
		return fmt.Errorf("%s: %w", c.Before, err)
	}
	ca, err := split.Columns(after.Rank, after.Metrics, splitOf(after))
	if err != nil {
		return fmt.Errorf("%s: %w", c.After, err)
	}
	hold, err := Compare(OnHoldout(before, split, cb), OnHoldout(after, split, ca), c.Before, c.After)
	if err != nil {
		return err
	}
	hold.Split, hold.MaxDrop = split.String(), maxDrop
	hold.Gate(maxDrop)
	c.Holdout = hold
	return nil
}

// splitOf is the set a document's own columns were made against: "" when it was scored without a split.
func splitOf(doc *Scored) string {
	if doc.Split == nil {
		return ""
	}
	return doc.Split.Set
}

// Gate judges the comparison: a regression when R@5 or MRR@10 dropped by
// more than maxDrop questions. The MRR@10 drop is rounded to three decimals
// before it is compared: a sum of reciprocals is not exact, and one question
// at rank 1 lost is exactly one.
func (c *Comparison) Gate(maxDrop float64) {
	c.MaxDrop, c.Regression = maxDrop, float64(c.Drop.R5) > maxDrop || rounded(c.Drop.MRR10, 3) > maxDrop
}

func common(a, b map[string]int) int {
	n := 0
	for id := range a {
		if _, ok := b[id]; ok {
			n++
		}
	}
	return n
}

// difference is after less before, to the metric's decimals, and never a negative zero.
func difference(after, before float64, decimals int) float64 {
	if d := rounded(after-before, decimals); d != 0 {
		return d
	}
	return 0
}

func within(r, k int) int {
	if r >= 1 && r <= k {
		return 1
	}
	return 0
}

// reciprocalRank is a rank's share of MRR@10: 1/rank from 1 to 10, 0 beyond.
func reciprocalRank(r int) float64 {
	if w := within(r, 10); w > 0 {
		return 1 / float64(r)
	}
	return 0
}

// Text is the comparison as a person reads it: every metric with its difference, R@5 by category,
// the paired counts, and the gate's verdict.
func (c *Comparison) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "before %s, after %s: %d answerable questions\n", c.Before, c.After, c.Answerable)
	b.WriteString("metric                before      after       diff\n")
	for _, m := range c.Metrics {
		fmt.Fprintf(&b, "%-18s %11s %11s %11s\n", m.Metric, figure(m.Before, decimalsOf(m.Metric)), figure(m.After, decimalsOf(m.Metric)), figure(m.Diff, decimalsOf(m.Metric)))
	}
	if len(c.ByCategory) > 0 {
		b.WriteString("R@5 by category       before      after       diff      n\n")
		for _, cat := range c.ByCategory {
			fmt.Fprintf(&b, "%-18s %11s %11s %11s %6d\n", cat.Category, figure(cat.Before, 1), figure(cat.After, 1), figure(cat.Diff, 1), cat.N)
		}
	}
	if len(c.Passage) > 0 {
		fmt.Fprintf(&b, "by passage: judged before %d, after %d\n", c.PassageJudged.Before, c.PassageJudged.After)
		for _, m := range c.Passage {
			fmt.Fprintf(&b, "%-18s %11s %11s %11s\n", m.Metric, figure(m.Before, decimalsOf(m.Metric)), figure(m.After, decimalsOf(m.Metric)), figure(m.Diff, decimalsOf(m.Metric)))
		}
	}
	b.WriteString("paired at a cut: both · only before · only after\n")
	for _, p := range c.Paired {
		fmt.Fprintf(&b, "R@%-2d %16d · %11d · %11d\n", p.Cut, p.Both, p.OnlyBefore, p.OnlyAfter)
	}
	fmt.Fprintf(&b, "ranks changed: %d of %d\n", c.RankChanged, c.Answerable)
	if c.WrongExcerptBefore != nil {
		fmt.Fprintf(&b, "right file, a wrong excerpt among the first five — before %d: %s\n", len(c.WrongExcerptBefore), idsOrNone(c.WrongExcerptBefore))
	}
	if c.WrongExcerptAfter != nil {
		fmt.Fprintf(&b, "right file, a wrong excerpt among the first five — after %d: %s\n", len(c.WrongExcerptAfter), idsOrNone(c.WrongExcerptAfter))
	}
	fmt.Fprintf(&b, "drop: R@5 %d questions, MRR@10 %s (a question at rank 1 is 1); at most %s allowed\n", c.Drop.R5, figure(c.Drop.MRR10, 3), strconv.FormatFloat(c.MaxDrop, 'f', -1, 64))
	if c.Holdout == nil {
		b.WriteString(c.Verdict())
		return b.String()
	}
	// The whole set's block stands without a verdict: the gate is on the holdout.
	fmt.Fprintf(&b, "the gate is on the holdout — split %s\n", c.Holdout.Split)
	return b.String() + c.Holdout.Text()
}

// Verdict is the gate's last line: the holdout's when the comparison has one.
func (c *Comparison) Verdict() string {
	if c.Holdout != nil {
		return c.Holdout.Verdict()
	}
	if c.Judged != nil {
		return c.Judged.Text()
	}
	if !c.Regression {
		return "no regression\n"
	}
	return fmt.Sprintf("REGRESSION: R@5 dropped %d questions and MRR@10 %s; at most %s allowed\n", c.Drop.R5, figure(c.Drop.MRR10, 3), strconv.FormatFloat(c.MaxDrop, 'f', -1, 64))
}

// idsOrNone is a list of ids as a person reads it: «none» when it is empty.
func idsOrNone(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, " ")
}

// figure is a value to the metric's decimals: R@k one, MRR@10 three, a count none.
func figure(v float64, decimals int) string { return strconv.FormatFloat(v, 'f', decimals, 64) }

// decimalsOf is the decimals a metric is recorded with: MRR@10 three, a count none, a recall one.
// mrr10Metric is the mean reciprocal rank at ten: the name a gate judges it by.
const mrr10Metric = "MRR@10"

func decimalsOf(metric string) int {
	switch metric {
	case mrr10Metric:
		return 3
	case "negative_returned":
		return 0
	}
	return 1
}
