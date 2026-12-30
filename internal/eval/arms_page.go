package eval

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The page's arms: four shapes of the page a search answers, each read off the search's own answer, in
// process — a cut where the scores fall most between two files, a fold of a concept whose chunk repeats a
// kept one's words, a bonus for two query terms adjacent, and a concept whose title holds a query term on
// top. Nothing here changes the search and no model is asked: an arm rides the answer the service gives
// (the run's mode, without a reranker) and reorders or cuts what came back; the bigram arm asks the two
// legs apart, as a fusion does, and fuses them as the service fuses them. The words are read as the
// engine's tokeniser cuts them (`termsOf`): lower case, no stem. The forms are the literature's — the
// elbow cut of an adaptive k, the near-duplicates of a page, the expanded span of two adjacent terms, the
// title match — the ideas, never a line.

// The page's arms `--arm` takes.
const (
	// ArmElbow10, ArmElbow15 and ArmElbow20 cut the page where the answer's scores fall most between two
	// files — a relative drop beyond theta, 0,1, 0,15 and 0,2 — within the places four to twelve; no such
	// drop keeps the fixed eight files.
	ArmElbow10 = "elbow-10"
	ArmElbow15 = "elbow-15"
	ArmElbow20 = "elbow-20"
	// ArmFoldLex05 drops a concept whose chunk's words overlap a kept concept's by more than half (the
	// Jaccard of the two sets); ArmDemoteLex05 moves it below the kept eight instead.
	ArmFoldLex05   = "fold-lex-05"
	ArmDemoteLex05 = "demote-lex-05"
	// ArmBigram025 adds a quarter of a term's contribution to a chunk of the word leg holding two query
	// terms adjacent, orders the leg again and fuses it with the vectors.
	ArmBigram025 = "bigram-025"
	// ArmTitleTop lifts to the top of the answer the concepts whose title holds a query term.
	ArmTitleTop = "title-top"

	// pageKept is the page's fixed width in files: what the product's order keeps ahead of the rest.
	pageKept = 8
	// elbowFrom and elbowTo are the places a knee is looked for between: the drop from the file at a
	// place to the next one, the place four to twelve.
	elbowFrom, elbowTo = 4, 12
	// lexShare is the Jaccard above which two chunks are near-duplicates.
	lexShare = 0.5
	// bigramShare is the share of a term's contribution the bigram adds.
	bigramShare = 0.25
)

// elbowTheta is each elbow arm's theta.
var elbowTheta = map[string]float64{ArmElbow10: 0.10, ArmElbow15: 0.15, ArmElbow20: 0.20}

// PageArms is every page arm `--arm` takes, in the order the document carries them.
var PageArms = []string{ArmElbow10, ArmElbow15, ArmElbow20, ArmFoldLex05, ArmDemoteLex05, ArmBigram025, ArmTitleTop}

// IsPage says whether an arm name is a page arm's.
func IsPage(name string) bool { return slices.Contains(PageArms, name) }

// PageArmsRideTheMode says whether every arm of a list rides the answer the run's mode gives: the page's
// arms but the bigram's ask the search as the run names it — hybrid, vector or fts — so such a list
// needs the vectors alone for nothing. A fusion in the list, or the bigram, asks the two legs.
func PageArmsRideTheMode(arms []Fusion) bool {
	return len(arms) > 0 && !slices.ContainsFunc(arms, func(a Fusion) bool { return !IsPage(a.Fusion) || a.Fusion == ArmBigram025 })
}

// Page counts what a page arm did, in the run's memory.
type Page struct {
	Name    string
	answers int
	// knee is the elbow's answers cut at a drop, files the files their pages hold.
	knee, files int
	// folded is the answers in which a concept was folded; demoted the answers in which one moved below
	// the kept eight — a near-duplicate already there is no demotion.
	folded, demoted int
	// lifted is the hits of the word leg the bigram raised.
	lifted int
}

// NewPage is the page arm's counter.
func NewPage(name string) *Page { return &Page{Name: name} }

// PageFigures is what a run's JSON carries of an answer's page: aggregates alone.
type PageFigures struct {
	// Answers is how many were read; Knee the elbow's answers cut at a drop and Files the mean files
	// of their pages.
	Answers int     `json:"answers"`
	Knee    int     `json:"knee,omitempty"`
	Files   float64 `json:"files,omitempty"`
	// Folded and Demoted are the answers in which a concept was folded, or demoted below the kept eight.
	Folded  int `json:"folded,omitempty"`
	Demoted int `json:"demoted,omitempty"`
	// Lifted is the mean hits of the word leg the bigram raised, a question.
	Lifted float64 `json:"lifted,omitempty"`
}

// figures is the counter's document.
func (p *Page) figures() *PageFigures {
	f := &PageFigures{Answers: p.answers, Knee: p.knee, Folded: p.folded, Demoted: p.demoted}
	if p.answers > 0 {
		f.Files, f.Lifted = mean(float64(p.files), p.answers), mean(float64(p.lifted), p.answers)
	}
	return f
}

// concepts groups an answer's hits by concept in the answer's order: each concept's key and the
// places of its hits.
type concepts struct {
	keys []string
	hits [][]int
	// of is each hit's concept, by its place: a hit's is found without the key being made again.
	of []int
}

// byConcept is the answer's concepts, a concept's first hit the first of its places.
func byConcept(hits []service.Hit) concepts {
	g := concepts{keys: []string{}, hits: [][]int{}, of: make([]int, len(hits))}
	at := map[string]int{}
	for i := range hits {
		k := priorKey(&hits[i])
		j, ok := at[k]
		if !ok {
			j = len(g.keys)
			at[k] = j
			g.keys, g.hits = append(g.keys, k), append(g.hits, nil)
		}
		g.hits[j] = append(g.hits[j], i)
		g.of[i] = j
	}
	return g
}

// inOrder is the hits of the concepts in the order of their places, each concept's in its own order —
// the arms that move a concept, so its chunks travel with it.
func inOrder(hits []service.Hit, g concepts, order []int) []service.Hit {
	out := make([]service.Hit, 0, len(hits))
	for _, j := range order {
		for _, i := range g.hits[j] {
			out = append(out, hits[i])
		}
	}
	return out
}

// inTheirOrder is the answer's own hits, in their order, whose concept is among the places — the arms
// that take concepts out and move none: a file kept stays where the search put each of its chunks, a
// later one after the files that follow it.
func inTheirOrder(hits []service.Hit, g concepts, kept []int) []service.Hit {
	stay := make([]bool, len(g.keys))
	for _, j := range kept {
		stay[j] = true
	}
	out := make([]service.Hit, 0, len(hits))
	for i := range hits {
		if stay[g.of[i]] {
			out = append(out, hits[i])
		}
	}
	return out
}

// Elbow cuts the page where the answer's scores fall most between two files: of the drops from the file
// at a place to the next one, the places elbowFrom to elbowTo, the greatest beyond theta cuts the page
// after that place — a file's score is its first hit's, in the answer's order. No drop beyond theta keeps
// the first pageKept files. The hits are the answer's own, in their order.
func Elbow(hits []service.Hit, theta float64) []service.Hit {
	g := byConcept(hits)
	place, _ := elbowPlace(hits, g, theta)
	return inTheirOrder(hits, g, placesUpTo(len(g.keys), place))
}

// elbowPlace is where the page is cut — the files it keeps — and whether a drop was found there.
func elbowPlace(hits []service.Hit, g concepts, theta float64) (place int, knee bool) {
	place, best := pageKept, 0.0
	for k := elbowFrom; k <= elbowTo && k < len(g.keys); k++ {
		prev, next := legScore(&hits[g.hits[k-1][0]]), legScore(&hits[g.hits[k][0]])
		if prev <= 0 {
			continue
		}
		drop := (prev - next) / prev
		if drop > theta && drop > best {
			place, best, knee = k, drop, true
		}
	}
	return place, knee
}

// placesUpTo is the places zero to n, cut at the concepts there are.
func placesUpTo(concepts, n int) []int {
	out := make([]int, 0, min(concepts, n))
	for j := range min(concepts, n) {
		out = append(out, j)
	}
	return out
}

// FoldLex drops a concept whose first chunk's words overlap a kept concept's first chunk's by more than
// the share — the Jaccard of the two sets: each later concept is measured against the concepts kept
// before it. The hits left are the answer's own, in their order.
func FoldLex(hits []service.Hit, share float64) []service.Hit {
	g, kept, _ := keptAndMoved(hits, share)
	return inTheirOrder(hits, g, kept)
}

// DemoteLex moves a near-duplicate below the kept eight instead of dropping it: the first pageKept kept
// concepts, the demoted ones, the kept ones beyond.
func DemoteLex(hits []service.Hit, share float64) []service.Hit {
	g, kept, moved := keptAndMoved(hits, share)
	n := min(pageKept, len(kept))
	return inOrder(hits, g, slices.Concat(kept[:n], moved, kept[n:]))
}

// keptAndMoved walks the concepts in order and tells the kept from the near-duplicates.
func keptAndMoved(hits []service.Hit, share float64) (g concepts, kept, moved []int) {
	g = byConcept(hits)
	words := make([][]string, len(g.keys))
	for j := range g.keys {
		words[j] = termsOf(hits[g.hits[j][0]].Text)
	}
	for j := range g.keys {
		if j > 0 && slices.ContainsFunc(kept, func(k int) bool { return jaccard(words[j], words[k]) > share }) {
			moved = append(moved, j)
			continue
		}
		kept = append(kept, j)
	}
	return g, kept, moved
}

// jaccard is the share of two term sets' union they both hold: 0 when either is empty.
func jaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := map[string]struct{}{}
	for _, t := range a {
		set[t] = struct{}{}
	}
	shared := 0
	for _, t := range b {
		if _, ok := set[t]; ok {
			shared++
		}
	}
	return float64(shared) / float64(len(a)+len(b)-shared)
}

// termRun is a text's terms in their order, every one: termsOf without the fold.
func termRun(text string) []string {
	out := []string{}
	var b strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

// adjacent says whether a text holds two query terms next to each other.
func adjacent(text string, query map[string]struct{}) bool {
	run := termRun(text)
	for i := 1; i < len(run); i++ {
		_, a := query[run[i-1]]
		_, b := query[run[i]]
		if a && b && run[i-1] != run[i] {
			return true
		}
	}
	return false
}

// carriesAny says whether a text holds at least one of the terms.
func carriesAny(text string, terms map[string]struct{}) bool {
	for _, t := range termsOf(text) {
		if _, ok := terms[t]; ok {
			return true
		}
	}
	return false
}

// Bigram reorders the word leg: a hit whose text holds two query terms adjacent gets a bonus of a quarter
// of a term's contribution — its score over the query's terms it carries — and the leg is ordered again
// by score, a tie keeping the leg's order. A query of one term orders nothing.
func Bigram(word []service.Hit, query string) (leg []service.Hit, raised int) {
	terms := map[string]struct{}{}
	for _, t := range termsOf(query) {
		terms[t] = struct{}{}
	}
	scored := slices.Clone(word)
	if len(terms) < 2 {
		return scored, 0
	}
	lifted := 0
	for i := range scored {
		if !adjacent(scored[i].Text, terms) {
			continue
		}
		carried := 0
		for _, t := range termsOf(scored[i].Text) {
			if _, ok := terms[t]; ok {
				carried++
			}
		}
		if carried == 0 {
			continue
		}
		scored[i].Score += float32(bigramShare * legScore(&scored[i]) / float64(carried))
		lifted++
	}
	slices.SortStableFunc(scored, func(x, y service.Hit) int { return cmp.Compare(y.Score, x.Score) })
	return scored, lifted
}

// TitleTop lifts to the top of the answer the concepts whose title, normalised, holds a query term —
// each concept's hits in their order, the lifted ones in theirs — and the rest follow in theirs. No
// concept lifted — a query of no term, or one no title holds — and the answer stands as it came: a
// file's later chunk stays after the files that follow it.
func TitleTop(hits []service.Hit, query string) []service.Hit {
	g := byConcept(hits)
	terms := map[string]struct{}{}
	for _, t := range termsOf(query) {
		terms[t] = struct{}{}
	}
	onTop := make([]bool, len(g.keys))
	for j := range g.keys {
		onTop[j] = carriesAny(hits[g.hits[j][0]].Title, terms)
	}
	var lifted, rest []int
	for j := range g.keys {
		if onTop[j] {
			lifted = append(lifted, j)
			continue
		}
		rest = append(rest, j)
	}
	if len(lifted) == 0 {
		return hits
	}
	return inOrder(hits, g, slices.Concat(lifted, rest))
}

// askPage is one question's answer under a page arm: the search as the run's mode names it, as a
// server without a reranker answers it (SkipRerank: the arm is without a model), re-paged in process —
// or, under the bigram, the two legs apart and fused. pg counts; nil is one of the arm's own, thrown
// away.
func askPage(ctx context.Context, svc *service.Service, tok *store.Token, q Question, limit int, opts *Options) (*service.Result, error) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	name := opts.Arm.Fusion
	pg := opts.Page
	if pg == nil {
		pg = NewPage(name)
	}
	if name == ArmBigram025 {
		legs, err := twoLegs(ctx, svc, tok, q.Question, limit)
		if err != nil {
			return nil, err
		}
		word, lifted := Bigram(legs[1], q.Question)
		fused, err := fuse(Fusion{Fusion: armRRF60}, legs[0], word, 0)
		if err != nil {
			return nil, err
		}
		pg.answers, pg.lifted = pg.answers+1, pg.lifted+lifted
		opts.Page = pg
		return &service.Result{Mode: fusionMode, Hits: fused}, nil
	}
	res, err := svc.Search(ctx, tok, &service.Query{Text: q.Question, Limit: limit, Mode: serviceMode(opts.Mode), SkipRerank: true})
	if err != nil {
		// The reason names no query: the service's errors name none either.
		return nil, fmt.Errorf("the search: %w", err)
	}
	res.Hits, err = pg.apply(name, res.Hits, q.Question)
	if err != nil {
		return nil, err
	}
	pg.answers++
	opts.Page = pg
	return res, nil
}

// apply is one answer's page under the arm named: the hits after the arm, read off the search's own
// answer, and what the arm did counted. The bigram asks its answer apart, in askPage; an arm of
// another family is errUnknownArm.
func (p *Page) apply(name string, hits []service.Hit, query string) ([]service.Hit, error) {
	g := byConcept(hits)
	switch name {
	case ArmElbow10, ArmElbow15, ArmElbow20:
		place, knee := elbowPlace(hits, g, elbowTheta[name])
		p.files += min(len(g.keys), place)
		if knee {
			p.knee++
		}
		return inTheirOrder(hits, g, placesUpTo(len(g.keys), place)), nil
	case ArmFoldLex05:
		out := FoldLex(hits, lexShare)
		if len(byConcept(out).keys) < len(g.keys) {
			p.folded++
		}
		return out, nil
	case ArmDemoteLex05:
		out := DemoteLex(hits, lexShare)
		// A demotion is counted when the order of the concepts moved: a near-duplicate already below
		// the kept eight stands where it is.
		if !slices.Equal(g.keys, byConcept(out).keys) {
			p.demoted++
		}
		return out, nil
	case ArmTitleTop:
		return TitleTop(hits, query), nil
	default:
		return nil, fmt.Errorf("%w: %q — %s", errUnknownArm, name, strings.Join(PageArms, ", "))
	}
}
