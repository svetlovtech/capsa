package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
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
	Metrics    figures         `json:"metrics"`
	ByCategory []categoryScore `json:"by_category"`
	Rank       map[string]int  `json:"rank"`
	// Modes counts, over a kept answer's questions, the mode each answer came in as the tool reported it.
	Modes map[string]int `json:"modes,omitempty"`
	// Split is the figures over dev, over holdout and over the whole set
	// against a split file (--split): nil for a document scored without one.
	Split *columns `json:"split,omitempty"`
	// Arm is the arm a run's JSON names — its search mode and its reranker — as a gate matches it: nil for
	// a scored hit list, which names none.
	Arm *arm `json:"arm,omitempty"`
	// Gate is the gate file the run was run under (run --gate): nil without one and for a scored hit list.
	Gate *gateRecord `json:"gate,omitempty"`
	// Passage is the figures by passage — nil for a document that judged none, and then a comparison
	// reads no passage of it.
	Passage *PassageFigures `json:"passage,omitempty"`
	// Categories is the category of every answerable question, by id — a name, never a question: what
	// the paired counts by category are read from. nil for a document written before it was kept.
	Categories map[string]string `json:"categories,omitempty"`

	// column says the document is one column of a split (onHoldout): no negative is counted in it.
	column bool
}

// DefaultMaxDrop is the most a comparison lets a run drop, in questions: one — the noise of a second
// import, which moves one or two questions. A gate on one import asks for 0.
const DefaultMaxDrop = 1.0

var (
	// ErrNotScored: a file that is not a document of `capsa eval`, or one without the rank of every answerable question.
	errNotScored = errors.New("capsa eval: not a document of capsa eval")
	// ErrDifferentQuestions: two documents that scored different questions.
	errDifferentQuestions = errors.New("capsa eval: the two documents scored different questions")
)

// ScoreKept scores a kept answer in the runner's shape over a question set: the document a comparison
// reads, as a run's JSON does. Source names the hit list.
func ScoreKept(qs []Question, arm map[string]Hits, source string, at time.Time) (*Scored, error) {
	s, err := score(qs, arm)
	if err != nil {
		return nil, err
	}
	doc := &Scored{
		Schema: schema, At: at, Source: source,
		Answerable: s.Answerable, Negative: s.Negative,
		Metrics:    figures{R1: s.R1, R3: s.R3, R5: s.R5, R10: s.R10, MRR10: s.MRR10, NegativesReturned: s.NegativesReturned},
		ByCategory: s.ByCategory, Rank: s.Ranks, Passage: s.Passage, Modes: map[string]int{},
		Categories: categoriesOf(qs),
	}
	for _, h := range arm {
		if h.Mode != "" {
			doc.Modes[h.Mode]++
		}
	}
	return doc, nil
}

// categoriesOf is the category of every answerable question by id: a question whose category is empty
// is in no group, as in R@5 by category.
func categoriesOf(qs []Question) map[string]string {
	out := make(map[string]string, len(qs))
	for _, q := range qs {
		if len(q.Gold) > 0 && q.Category != "" {
			out[q.ID] = q.Category
		}
	}
	return out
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
		return nil, fmt.Errorf("%w: %s", errNotScored, shapeError(filepath.Base(path), err).Error())
	}
	switch {
	case doc.Schema != schema:
		return nil, fmt.Errorf("%w: %s (schema %d; this binary reads %d)", errNotScored, filepath.Base(path), doc.Schema, schema)
	case len(doc.Rank) == 0 || len(doc.Rank) != doc.Answerable:
		return nil, fmt.Errorf("%w: %s carries the rank of %d questions and says %d answerable — score it first", errNotScored, filepath.Base(path), len(doc.Rank), doc.Answerable)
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
	ByCategory []categoryDiff `json:"by_category"`
	// Paired is, at each cut, how many questions are within it in both documents, in the before one alone and in the after one alone.
	Paired []paired `json:"paired"`
	// Sign is the exact two-sided sign test on the wins and the losses of the cut of five — the
	// questions one document found within five and the other did not.
	Sign sign `json:"sign"`
	// Interval is the ninety-five percent interval of the paired difference of proportions at the cut
	// of five, after less before, in points.
	Interval interval `json:"interval"`
	// MDE is the minimum detectable effect at the cut of five: the smallest difference, in points and in
	// questions, this stand could tell from none at eighty questions in a hundred — Underpowered when
	// the difference observed is under it.
	MDE mde `json:"mde"`
	// RankChanged is how many questions have another rank.
	RankChanged int  `json:"rank_changed"`
	Drop        drop `json:"drop"`
	// MaxDrop is the most a run may drop, in questions (--max-drop-r5); Regression says whether it did.
	MaxDrop    float64 `json:"max_drop_questions"`
	Regression bool    `json:"regression"`
	// Holdout is the same comparison over the holdout's questions alone
	// (onHoldout): nil without a split. The gate is its verdict when it is there.
	Holdout *Comparison `json:"holdout,omitempty"`
	// Split is the split the holdout was read by — on the holdout's own comparison alone.
	Split string `json:"split,omitempty"`
	// Judged is the verdict of a gate file on the holdout's comparison (Judge): nil without one.
	Judged *gateVerdict `json:"gate,omitempty"`
	// Passage is every figure by passage with its difference, when both documents were judged by
	// passage; nil otherwise. The gate reads none of them.
	Passage []MetricDiff `json:"passage,omitempty"`
	// PassageJudged is how many examples each document's figures by passage are read over, when both
	// carry them.
	PassageJudged *passageJudged `json:"passage_judged,omitempty"`
	// WrongExcerptBefore and WrongExcerptAfter are the ids — sorted, alone — of the questions whose
	// right file is among the first five and opens a wrong excerpt there, in each document: nil for one
	// that was not judged by passage.
	WrongExcerptBefore []string `json:"wrong_excerpt_before,omitempty"`
	WrongExcerptAfter  []string `json:"wrong_excerpt_after,omitempty"`
}

// PassageJudged is the count of the examples judged by passage in each of the two documents.
type passageJudged struct {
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

// CategoryDiff is R@5 of one category in the two documents, with its paired counts at the cut of
// five — won: found by the after document alone; lost: by the before one alone. Nil when a document
// carries no category an id: one written before they were kept.
type categoryDiff struct {
	Category string  `json:"category"`
	Before   float64 `json:"before"`
	After    float64 `json:"after"`
	Diff     float64 `json:"diff"`
	N        int     `json:"n"`
	Won      *int    `json:"won,omitempty"`
	Lost     *int    `json:"lost,omitempty"`
}

// Paired is one cut's counts: both · only the before · only the after.
type paired struct {
	Cut        int `json:"cut"`
	Both       int `json:"both"`
	OnlyBefore int `json:"only_before"`
	OnlyAfter  int `json:"only_after"`
}

// sign is the exact two-sided sign test on the discordant pairs of a cut: the after document's wins
// (OnlyAfter), the before one's (OnlyBefore) and the two-sided p — two times the sum of the binomial
// terms up to the lesser of the two over two to their sum, capped at one.
type sign struct {
	Won  int     `json:"won"`
	Lost int     `json:"lost"`
	P    float64 `json:"p"`
}

// interval is the ninety-five percent interval of the paired difference of proportions, after less
// before, in points.
type interval struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

// mde is the minimum detectable effect of a comparison: the smallest difference the stand could tell
// from none, at the cut of five — (z of 0.975 + z of 0.8) times the square root of the discordance
// over n, the discordance being (won + lost) over n.
type mde struct {
	Points       float64 `json:"points"`
	Questions    float64 `json:"questions"`
	Underpowered bool    `json:"underpowered"`
}

// Drop is what the after-document lost, in questions: R@5 by the questions
// that left its first five and were not replaced; MRR@10 by the reciprocal
// rank lost — a question at rank 1 being one, at rank 5 a fifth.
type drop struct {
	R5    int     `json:"R@5_questions"`
	MRR10 float64 `json:"MRR@10_questions"`
}

// cuts are the cuts the paired counts are made at.
var cuts = [3]int{1, 5, 10}

// Compare sets after against before: the two documents must have scored the same answerable
// questions, by id — a comparison of different questions says nothing. The names are the files', for the document.
func Compare(before, after *Scored, beforeName, afterName string) (*Comparison, error) {
	if len(before.Rank) != len(after.Rank) || !slices.Equal(slices.Sorted(maps.Keys(before.Rank)), slices.Sorted(maps.Keys(after.Rank))) {
		return nil, fmt.Errorf("%w: %s and %s, %d ids in both", errDifferentQuestions, beforeName, afterName, common(before.Rank, after.Rank))
	}
	c := &Comparison{Schema: schema, Before: beforeName, After: afterName, Answerable: before.Answerable}
	c.Metrics = metricDiffs(before, after)
	c.ByCategory = categoryDiffs(before, after)
	c.Passage = passageDiffs(before, after)
	if c.Passage != nil {
		c.PassageJudged = &passageJudged{Before: before.Passage.Judged, After: after.Passage.Judged}
	}
	c.WrongExcerptBefore, c.WrongExcerptAfter = wrongExcerpt(before), wrongExcerpt(after)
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

// categoryDiffs is R@5 by category for the categories both documents have, in before's order; the
// paired counts of the cut of five are added by pair.
func categoryDiffs(before, after *Scored) []categoryDiff {
	afterBy := make(map[string]categoryScore, len(after.ByCategory))
	for _, cat := range after.ByCategory {
		afterBy[cat.Category] = cat
	}
	var out []categoryDiff
	for _, b := range before.ByCategory {
		if a, ok := afterBy[b.Category]; ok {
			out = append(out, categoryDiff{Category: b.Category, Before: b.R5, After: a.R5, Diff: difference(a.R5, b.R5, 1), N: b.N})
		}
	}
	return out
}

// pair fills the ranks changed, the paired counts of each cut, the drop, the sign test, the interval
// and the minimum detectable effect from one walk of the ids, in their order: a sum of reciprocals
// depends on it at the last digit. The paired counts by category are the same walk's, when both
// documents carry the category of every id.
func (c *Comparison) pair(before, after *Scored) {
	var withinBefore, withinAfter, both [len(cuts)]int
	var reciprocal [2]float64
	byCategory := before.Categories != nil && after.Categories != nil
	var won, lost map[string]int
	if byCategory {
		won, lost = make(map[string]int), make(map[string]int)
	}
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
		if byCategory && within(b, pairedCut) != within(a, pairedCut) {
			if cat := before.Categories[id]; cat != "" {
				if within(a, pairedCut) == 1 {
					won[cat]++
				} else {
					lost[cat]++
				}
			}
		}
	}
	for i, k := range cuts {
		c.Paired = append(c.Paired, paired{Cut: k, Both: both[i], OnlyBefore: withinBefore[i] - both[i], OnlyAfter: withinAfter[i] - both[i]})
	}
	c.Drop = drop{R5: withinBefore[1] - withinAfter[1], MRR10: rounded(reciprocal[0]-reciprocal[1], 3)}
	c.Sign, c.Interval, c.MDE = pairedFigures(both[1], c.Paired[1].OnlyBefore, c.Paired[1].OnlyAfter, len(before.Rank))
	for i := range c.ByCategory {
		if byCategory {
			w, l := won[c.ByCategory[i].Category], lost[c.ByCategory[i].Category]
			c.ByCategory[i].Won, c.ByCategory[i].Lost = &w, &l
		}
	}
}

// pairedCut is the cut the sign test, the interval, the minimum detectable effect and the counts by
// category are read at: five, the figure the gate judges.
const pairedCut = 5

// pairedFigures are the sign test, the interval and the minimum detectable effect of the counts at
// the cut of five, over n questions.
func pairedFigures(both, onlyBefore, onlyAfter, n int) (sign, interval, mde) {
	w, l := onlyAfter, onlyBefore
	pi := 0.0
	if n > 0 {
		pi = float64(w+l) / float64(n)
	}
	questions := mdeOf(pi, n) * float64(n)
	m := mde{Points: rounded(100*mdeOf(pi, n), 1), Questions: rounded(questions, 1), Underpowered: math.Abs(float64(w-l)) < questions}
	iv := newcombe(both, l, w, n)
	iv.Low, iv.High = rounded(iv.Low, 1), rounded(iv.High, 1)
	return sign{Won: w, Lost: l, P: signTest(w, l)}, iv, m
}

// signTest is the exact two-sided sign test on w wins and l losses: two times the sum of the binomial
// terms up to the lesser of the two over two to their sum, capped at one. The sum is made in whole
// numbers, so a p is the fraction it is — 2 over 64 is printed 0.0312, not 0.0313 — on any stand.
func signTest(w, l int) float64 {
	n, k := w+l, min(w, l)
	sum, term := big.NewInt(1), big.NewInt(1)
	for i := 1; i <= k; i++ {
		// n over i from n over i − 1: times n − i + 1, over i.
		term.Mul(term, big.NewInt(int64(n-i+1)))
		term.Div(term, big.NewInt(int64(i)))
		sum.Add(sum, term)
	}
	twoToN := new(big.Int).Lsh(big.NewInt(1), uint(n))
	share, _ := new(big.Float).Quo(new(big.Float).SetInt(sum), new(big.Float).SetInt(twoToN)).Float64()
	return min(1, 2*share)
}

// mdeOf is the minimum detectable effect as a difference of proportions, at a discordance pi over n:
// (z of 0.975 + z of 0.8) — a test at five in a hundred, two-sided, and eighty questions in a hundred
// of power — times the square root of pi over n.
func mdeOf(pi float64, n int) float64 {
	if n == 0 {
		return 0
	}
	return (quantile(0.975) + quantile(0.8)) * math.Sqrt(pi/float64(n))
}

// quantile is the standard normal's: the z of a probability.
func quantile(p float64) float64 { return -math.Sqrt2 * math.Erfcinv(2*p) }

// newcombe is the ninety-five percent interval of the paired difference of proportions at a cut, after
// less before, in points: both, the before document alone (lost) and the after document alone (won),
// over n — Newcombe's method 10 (1998): a Wilson score interval for each margin, joined by the phi
// coefficient of the table with its continuity correction. A closed form: no resampling and no seed.
// The paper's is before less after, so its ends are negated and swapped.
func newcombe(both, lost, won, n int) interval {
	N := float64(n)
	e, f, g, h := float64(both), float64(lost), float64(won), float64(n-both-lost-won)
	z := quantile(0.975)
	l2, u2 := wilson(e+f, N, z)
	l3, u3 := wilson(e+g, N, z)
	phi := 0.0
	if den := math.Sqrt((e + f) * (g + h) * (e + g) * (f + h)); den > 0 {
		num := e*h - f*g
		if e*h >= f*g {
			num = max(num-N/2, 0)
		}
		phi = num / den
	}
	dl2, du2, dl3, du3 := (e+f)/N-l2, u2-(e+f)/N, (e+g)/N-l3, u3-(e+g)/N
	low := math.Sqrt(max(0, dl2*dl2-2*phi*dl2*du3+du3*du3))
	high := math.Sqrt(max(0, du2*du2-2*phi*du2*dl3+dl3*dl3))
	delta := (f - g) / N
	return interval{Low: -100 * (delta + high), High: -100 * (delta - low)}
}

// wilson is the Wilson score interval of k in n at z.
func wilson(k, n, z float64) (low, high float64) {
	p := k / n
	a := z * math.Sqrt(z*z+4*n*p*(1-p))
	return (2*n*p + z*z - a) / (2 * (n + z*z)), (2*n*p + z*z + a) / (2 * (n + z*z))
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
	hold, err := Compare(onHoldout(before, split, cb), onHoldout(after, split, ca), c.Before, c.After)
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
		byCategory := c.ByCategory[0].Won != nil
		if byCategory {
			b.WriteString("R@5 by category       before      after       diff      n    won     lost\n")
		} else {
			b.WriteString("R@5 by category       before      after       diff      n\n")
		}
		for _, cat := range c.ByCategory {
			fmt.Fprintf(&b, "%-18s %11s %11s %11s %6d", cat.Category, figure(cat.Before, 1), figure(cat.After, 1), figure(cat.Diff, 1), cat.N)
			if cat.Won != nil {
				fmt.Fprintf(&b, " %6d %6d", *cat.Won, *cat.Lost)
			}
			b.WriteString("\n")
		}
		if !byCategory {
			b.WriteString("  paired counts by category: a document carries no category an id\n")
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
	fmt.Fprintf(&b, "at R@5: %d won · %d lost — sign test p = %s; 95%% interval of the difference %s to %s points; minimum detectable effect %s points, %s questions\n",
		c.Sign.Won, c.Sign.Lost, figure(c.Sign.P, 4), signed(c.Interval.Low), signed(c.Interval.High), figure(c.MDE.Points, 1), figure(c.MDE.Questions, 1))
	if c.WrongExcerptBefore != nil {
		fmt.Fprintf(&b, "right file, a wrong excerpt among the first five — before %d: %s\n", len(c.WrongExcerptBefore), idsOrNone(c.WrongExcerptBefore))
	}
	if c.WrongExcerptAfter != nil {
		fmt.Fprintf(&b, "right file, a wrong excerpt among the first five — after %d: %s\n", len(c.WrongExcerptAfter), idsOrNone(c.WrongExcerptAfter))
	}
	fmt.Fprintf(&b, "drop: R@5 %d questions, MRR@10 %s (a question at rank 1 is 1); at most %s allowed\n", c.Drop.R5, figure(c.Drop.MRR10, 3), strconv.FormatFloat(c.MaxDrop, 'f', -1, 64))
	if c.Holdout == nil {
		b.WriteString(c.PairedVerdict())
		b.WriteString(c.Verdict())
		return b.String()
	}
	// The whole set's block stands without a verdict: the gate is on the holdout.
	fmt.Fprintf(&b, "the gate is on the holdout — split %s\n", c.Holdout.Split)
	return b.String() + c.Holdout.Text()
}

// PairedVerdict is the words of the paired counts at the cut of five: a gain or a regression only where
// the sign test is under 0.05 and the difference observed is not under the minimum detectable effect;
// everything between is not distinguishable on this stand, whatever the count. The gate's verdict —
// the exit code — is Verdict's, beside it: a drop beyond the most allowed is a drop whatever this says.
func (c *Comparison) PairedVerdict() string {
	net := c.Sign.Won - c.Sign.Lost
	p := "p = " + figure(c.Sign.P, 4) + ", the minimum detectable effect " + figure(c.MDE.Questions, 1) + " questions"
	switch {
	case c.Sign.P < 0.05 && !c.MDE.Underpowered && net > 0:
		return fmt.Sprintf("paired at R@5: a gain — %d questions net, %s\n", net, p)
	case c.Sign.P < 0.05 && !c.MDE.Underpowered && net < 0:
		return fmt.Sprintf("paired at R@5: a regression — %d questions net lost, %s\n", -net, p)
	}
	return fmt.Sprintf("paired at R@5: not distinguishable on this stand — %d questions net, %s\n", net, p)
}

// ReplayDocument is a document a replay reads, under the name it is printed by: its path.
type ReplayDocument struct {
	Name string
	Doc  *Scored
}

// ReplayRow is one pair of a replay: two documents over the same questions, before and after in
// name order, with the days they were written and the comparison's figures at the cut of five.
type ReplayRow struct {
	Before      string   `json:"before"`
	After       string   `json:"after"`
	BeforeDay   string   `json:"before_day"`
	AfterDay    string   `json:"after_day"`
	Answerable  int      `json:"answerable"`
	BeforeR5    float64  `json:"before_r5"`
	AfterR5     float64  `json:"after_r5"`
	Sign        sign     `json:"sign"`
	Interval    interval `json:"interval"`
	MDE         mde      `json:"mde"`
	PairedWords string   `json:"paired_verdict"`
}

// Replay compares the documents two by two, grouped by the set of questions they scored: each
// unordered pair of a group is a row, before and after in name order, and a document whose
// questions no other shares makes none. A comparison is read by its four figures at the cut of
// five and the words beside the gate; no gate is judged here.
func Replay(docs []ReplayDocument) ([]ReplayRow, error) {
	ordered := slices.SortedStableFunc(slices.Values(docs), func(a, b ReplayDocument) int { return strings.Compare(a.Name, b.Name) })
	out := make([]ReplayRow, 0, len(ordered)*(len(ordered)-1)/2)
	for i := range ordered {
		for j := i + 1; j < len(ordered); j++ {
			b, a := ordered[i], ordered[j]
			cmp, err := Compare(b.Doc, a.Doc, b.Name, a.Name)
			if errors.Is(err, errDifferentQuestions) {
				continue
			}
			if err != nil {
				return nil, err
			}
			r5 := cmp.Metrics[slices.IndexFunc(cmp.Metrics, func(m MetricDiff) bool { return m.Metric == "R@5" })]
			out = append(out, ReplayRow{
				Before: b.Name, After: a.Name, BeforeDay: dayOf(b.Doc), AfterDay: dayOf(a.Doc), Answerable: cmp.Answerable,
				BeforeR5: r5.Before, AfterR5: r5.After,
				Sign: cmp.Sign, Interval: cmp.Interval, MDE: cmp.MDE, PairedWords: strings.TrimSuffix(cmp.PairedVerdict(), "\n"),
			})
		}
	}
	return out, nil
}

// dayOf is the day a document was written, in UTC; "" when it carries no time.
func dayOf(doc *Scored) string {
	if doc.At.IsZero() {
		return ""
	}
	return doc.At.UTC().Format(time.DateOnly)
}

// ReplayText is the rows as a person reads them: one line a pair, its columns aligned.
func ReplayText(rows []ReplayRow) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	// The writes go to a Builder: none fails, and the Flush's error is its own.
	_, _ = fmt.Fprintln(w, "before\tday\tafter\tday\tn\tR@5 before\tR@5 after\twon\tlost\tp\t95% low\t95% high\tMDE points\tMDE questions\tunderpowered\tpaired verdict")
	for i := range rows {
		r := &rows[i]
		under := "no"
		if r.MDE.Underpowered {
			under = "yes"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Before, r.BeforeDay, r.After, r.AfterDay, r.Answerable, figure(r.BeforeR5, 1), figure(r.AfterR5, 1),
			r.Sign.Won, r.Sign.Lost, figure(r.Sign.P, 4), signed(r.Interval.Low), signed(r.Interval.High),
			figure(r.MDE.Points, 1), figure(r.MDE.Questions, 1), under, r.PairedWords)
	}
	_ = w.Flush()
	return b.String()
}

// signed is a value to one decimal with its sign: an interval's end.
func signed(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	if !strings.HasPrefix(s, "-") {
		return "+" + s
	}
	return s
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
