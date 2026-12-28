package eval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The priors, without a model: three signals that need none — what the search gave before (use), how old
// a concept is (age) and how many links point at it (links) — added to the score of each hit of an
// answer, a second ranking over what the search returned. Nothing here changes the search. The counter
// lives in the run's memory alone and nothing is written to the store: a counter in the store is a
// change of the schema, the owner's to give.
//
// The forms are competitors': use is MemOS's `importance_score` and Honcho's `times_derived`; age is
// agentmemory's `retention = min(1, salience·e^(−λ·days) + σ·Σ 1/days since an access)` with salience 1
// and no access term; links is PageRank's one step, by hand. The ideas, never a line.

// The priors `--prior` takes.
const (
	// PriorUse counts, by bundle and path, what the search gave the dev half
	// of the questions; a hit's score becomes `score + λ·count / max(count)`
	// — the max over the concepts of its own answer.
	priorUse = "use"
	// PriorAge adds `e^(−λ·days)` — the formula's weight is 1 — with the age
	// measured from the newest date among the dev half's answers: a corpus
	// three years old is dead time, not age.
	priorAge = "age"
	// PriorLinks adds `λ·links / max(links)`: the concepts that point at the
	// hit's, as `memory_get` reads neighbours, the max over the answer.
	priorLinks = "links"
)

// PriorLambdas is the grid of λ, written before the first run: 0 is the
// control — every prior at 0 is the arm it rides on.
var (
	Priors       = []string{priorUse, priorAge, priorLinks}
	priorLambdas = []float64{0, 0.05, 0.1, 0.2}
)

// UseTop is the hits of a dev answer the counter counts, a question at a time.
const useTop = 8

// Errors of the priors.
var (
	// ErrUnknownPrior: a name or a λ `--prior` does not take.
	errUnknownPrior = errors.New("capsa eval: not a prior")
	// ErrPriorNeedsSplit: use and age are fed by the dev half of the
	// questions, and no split was named.
	errPriorNeedsSplit = errors.New("capsa eval: the prior is fed by the dev half of the questions: name the split with --split")
)

// Prior is what `--prior` asked: a prior and its λ. The counter and what it
// read of the concepts live here, in the run's memory.
type Prior struct {
	Name   string
	Lambda float64

	// counts is use's counter, by bundle and path.
	counts map[string]int
	// read caches a concept's incoming links and its date: a run reads a
	// concept once.
	read map[string]conceptPrior
	// reference is the clock the age is measured from.
	reference time.Time
	fed       int

	// inOf and dateOf read a concept through the service; prepare sets them,
	// and a test gives its own.
	inOf   func(ctx context.Context, slug, path string) (int, error)
	dateOf func(ctx context.Context, slug, path string) (time.Time, error)
}

// conceptPrior is what a concept carries for the priors.
type conceptPrior struct {
	in   int
	date time.Time
}

// PriorFigures is what a prior did, in the run's JSON.
type priorFigures struct {
	Name   string  `json:"name"`
	Lambda float64 `json:"lambda"`
	// Fed is the dev questions asked to feed the prior; Counted the concepts
	// its counter holds; Read the concepts read, Dated those with a date.
	Fed     int `json:"fed"`
	Counted int `json:"counted"`
	Read    int `json:"read"`
	Dated   int `json:"dated"`
}

// NDCGColumns is nDCG@10 over the answerable questions of the whole set and
// of each column: binary gains over the distinct files of an answer's first
// ten, the ideal being as many as the question has gold files, ten at most.
type nDCGColumns struct {
	All     float64 `json:"all"`
	Dev     float64 `json:"dev"`
	Holdout float64 `json:"holdout"`
}

// String is the prior as a run's JSON names it: the name, a dash and λ in
// hundredths (`use-05`, `age-00`).
func (p *Prior) String() string {
	return fmt.Sprintf("%s-%02d", p.Name, int(math.Round(p.Lambda*100)))
}

// ParsePrior reads what `--prior` takes: one of Priors, a dash and λ of the
// grid, in hundredths.
func parsePrior(s string) (*Prior, error) {
	name, digits, found := strings.Cut(s, "-")
	if !found || !slices.Contains(Priors, name) {
		return nil, fmt.Errorf("%w: %q — %s", errUnknownPrior, s, strings.Join(Priors, ", "))
	}
	n, err := strconv.Atoi(digits)
	if err != nil || len(digits) != 2 || !slices.ContainsFunc(priorLambdas, func(g float64) bool { return math.Abs(g-float64(n)/100) < 1e-9 }) {
		return nil, fmt.Errorf("%w: %q — λ is the grid's, in hundredths (00, 05, 10, 20)", errUnknownPrior, s)
	}
	return &Prior{Name: name, Lambda: float64(n) / 100, counts: map[string]int{}, read: map[string]conceptPrior{}}, nil
}

// ParsePriors reads a list apart by commas; nil when nothing is named.
func ParsePriors(s string) ([]*Prior, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	out := make([]*Prior, 0, len(parts))
	for _, part := range parts {
		p, err := parsePrior(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// NeedsSplit says whether the prior is fed by the dev half of the questions.
func (p *Prior) NeedsSplit() bool { return p.Name == priorUse || p.Name == priorAge }

// prepare feeds the prior before the questions are asked. Use asks the dev
// half, in the order of the set, and counts what its first useTop hits gave;
// age asks it for the dates of its answers and takes the newest as its clock.
// At λ 0 nothing is asked: the prior is the arm it rides on.
func (p *Prior) prepare(ctx context.Context, svc *service.Service, tok *store.Token, o *Options) error {
	p.inOf, p.dateOf = incomingOf(svc, tok), dateOf(svc, tok)
	if p.Lambda == 0 || !p.NeedsSplit() {
		return nil
	}
	if o.Split == nil {
		return errPriorNeedsSplit
	}
	limit := max(o.Limit, DefaultLimit)
	if p.Name == priorUse {
		limit = useTop
	}
	for _, q := range o.Questions {
		if !slices.Contains(o.Split.Dev, q.ID) {
			continue
		}
		if err := p.feed(ctx, svc, tok, q, limit, serviceMode(o.Mode)); err != nil {
			return err
		}
	}
	return nil
}

// feed asks one question of the dev half and feeds the prior with its answer:
// use counts what its first hits gave, age reads each hit's concept for its
// date. The ask names the run's own mode: the prior rides on the answer that
// mode gave, and the counter of `use` and the clock of `age` must read the
// same search — unnamed, the ask would follow the product's default, and the
// arm's meaning would move when the default moves. An error names the count
// of questions fed before it, never a question.
func (p *Prior) feed(ctx context.Context, svc *service.Service, tok *store.Token, q Question, limit int, mode string) error { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	res, err := svc.Search(ctx, tok, &service.Query{Text: q.Question, Limit: limit, Mode: mode})
	if err != nil {
		// A question is private material: an error quoting it is not
		// shown, as in Run.
		if q.Question != "" && strings.Contains(err.Error(), q.Question) {
			err = errors.New("the feed search failed")
		}
		return fmt.Errorf("the prior's feed, question %d: %w", p.fed+1, err)
	}
	p.fed++
	for i := range res.Hits {
		if p.Name == priorUse {
			p.counts[priorKey(&res.Hits[i])]++
			continue
		}
		if _, err := p.concept(ctx, &res.Hits[i]); err != nil {
			return err
		}
	}
	return nil
}

// rerank adds the prior to each hit's score and orders the hits by it: a tie
// keeps the search's order. A concept's chunks share its bonus. Nothing moves
// at λ 0 or over an empty answer.
func (p *Prior) rerank(ctx context.Context, hits []service.Hit) error {
	if p.Lambda == 0 || len(hits) == 0 {
		return nil
	}
	keys := make([]string, 0, len(hits))
	seen := make(map[string]bool, len(hits))
	for i := range hits {
		k := priorKey(&hits[i])
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	bonus, err := p.bonusOf(ctx, keys)
	if err != nil {
		return err
	}
	for i := range hits {
		hits[i].Score += float32(bonus[priorKey(&hits[i])])
	}
	slices.SortStableFunc(hits, func(a, b service.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return nil
}

// bonusOf is the prior's bonus for each key, by its kind: the count and the
// links are divided by the answer's best; age is the exponential of its days.
func (p *Prior) bonusOf(ctx context.Context, keys []string) (map[string]float64, error) {
	if p.Name == priorAge {
		return p.ageBonus(ctx, keys)
	}
	return p.countBonus(ctx, keys)
}

// countBonus is the count's or the links' bonus, each multiplied by λ and divided by the answer's best.
func (p *Prior) countBonus(ctx context.Context, keys []string) (map[string]float64, error) {
	bonus := make(map[string]float64, len(keys))
	best := 0.0
	for _, k := range keys {
		v := float64(p.counts[k])
		if p.Name == priorLinks {
			c, err := p.concept(ctx, &service.Hit{Bundle: bundleOf(k), Path: pathOf(k)})
			if err != nil {
				return nil, err
			}
			v = float64(c.in)
		}
		bonus[k] = p.Lambda * v
		best = max(best, v)
	}
	if best > 0 {
		for k := range bonus {
			bonus[k] /= best
		}
	}
	return bonus, nil
}

// ageBonus is the age's bonus: exp(−λ · days) from the concept's newest date
// to the prior's clock, a date either side leaves at zero days.
func (p *Prior) ageBonus(ctx context.Context, keys []string) (map[string]float64, error) {
	bonus := make(map[string]float64, len(keys))
	for _, k := range keys {
		c, err := p.concept(ctx, &service.Hit{Bundle: bundleOf(k), Path: pathOf(k)})
		if err != nil {
			return nil, err
		}
		days := 0.0
		if !c.date.IsZero() && !p.reference.IsZero() {
			days = max(p.reference.Sub(c.date).Hours()/24, 0)
		}
		bonus[k] = math.Exp(-p.Lambda * days)
	}
	return bonus, nil
}

// concept reads a concept once: its incoming links and its date, through the
// service as `memory_get` reads a concept. Age keeps the newest date as its
// clock.
func (p *Prior) concept(ctx context.Context, h *service.Hit) (conceptPrior, error) {
	k := priorKey(h)
	if c, ok := p.read[k]; ok {
		return c, nil
	}
	c := conceptPrior{}
	if p.inOf != nil {
		n, err := p.inOf(ctx, h.Bundle, h.Path)
		if err != nil {
			return c, err
		}
		c.in = n
	}
	if p.dateOf != nil {
		d, err := p.dateOf(ctx, h.Bundle, h.Path)
		if err != nil {
			return c, err
		}
		c.date = d
		if d.After(p.reference) {
			p.reference = d
		}
	}
	p.read[k] = c
	return c, nil
}

// figures is what the prior did, for the run's JSON.
func (p *Prior) figures() *priorFigures {
	f := &priorFigures{Name: p.Name, Lambda: p.Lambda, Fed: p.fed, Counted: len(p.counts), Read: len(p.read)}
	for _, c := range p.read {
		if !c.date.IsZero() {
			f.Dated++
		}
	}
	return f
}

// priorKey names a concept of a hit: its bundle and its path.
func priorKey(h *service.Hit) string { return h.Bundle + "\x1f" + h.Path }

// bundleOf and pathOf split a key back.
func bundleOf(k string) string { b, _, _ := strings.Cut(k, "\x1f"); return b }

func pathOf(k string) string { _, p, _ := strings.Cut(k, "\x1f"); return p }

// incomingOf reads a concept's incoming links through the service: the
// neighbours that point at it, of the OKF kind.
func incomingOf(svc *service.Service, tok *store.Token) func(context.Context, string, string) (int, error) {
	return func(ctx context.Context, slug, path string) (int, error) {
		v, err := svc.GetConcept(ctx, tok, slug, path)
		if err != nil {
			return 0, fmt.Errorf("the concept's links: %w", err)
		}
		n := 0
		for _, nb := range v.Neighbors {
			if !nb.Out && nb.Kind == okf.EdgeLink {
				n++
			}
		}
		return n, nil
	}
}

// dateOf reads a concept's date through the service: the frontmatter's
// `x-locomo-date`, `date` or `updated`, the first that parses. A concept
// without one is zero — every concept of a corpus without dates gets the same
// bonus, and the prior moves nothing there.
func dateOf(svc *service.Service, tok *store.Token) func(context.Context, string, string) (time.Time, error) {
	return func(ctx context.Context, slug, path string) (time.Time, error) {
		v, err := svc.GetConcept(ctx, tok, slug, path)
		if err != nil {
			return time.Time{}, fmt.Errorf("the concept's date: %w", err)
		}
		d, _ := conceptDate(v.Content)
		return d, nil
	}
}

// dateLayouts are the ones a frontmatter date is read in. The last is LoCoMo's own, a session's time
// and date as its corpus writes them.
var dateLayouts = []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02", "3:04 pm on 2 January, 2006"}

// conceptDate reads the date of a concept's content: the frontmatter's, as
// the first line of its keys that parses says.
func conceptDate(content string) (time.Time, bool) {
	if !strings.HasPrefix(content, "---\n") {
		return time.Time{}, false
	}
	front, _, found := strings.Cut(content[4:], "\n---")
	if !found {
		return time.Time{}, false
	}
	for line := range strings.SplitSeq(front, "\n") {
		k, v, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		switch strings.TrimSpace(k) {
		case "x-locomo-date", "date", "updated":
			d, err := parseDate(strings.Trim(strings.TrimSpace(v), `"`))
			if err == nil {
				return d, true
			}
		}
	}
	return time.Time{}, false
}

// parseDate reads a date in one of dateLayouts.
func parseDate(s string) (time.Time, error) {
	var last error
	for _, layout := range dateLayouts {
		d, err := time.Parse(layout, s)
		if err == nil {
			return d, nil
		}
		last = err
	}
	return time.Time{}, last
}

// ndcg10 is nDCG@10 over the answerable questions of the whole set and of
// each column of the split: the mean of a question's DCG over its ideal, a
// gain of 1 for a gold file among the first ten distinct files of its answer.
// Rounded as the recall is, to one decimal in percent; a column of no
// answerable question is 0.
func ndcg10(qs []Question, arm map[string]Hits, sp *Split) *nDCGColumns {
	out := &nDCGColumns{}
	var all, dev, holdout []float64
	for _, q := range qs {
		if len(q.Gold) == 0 {
			continue
		}
		hits, ok := arm[q.ID]
		if !ok {
			continue
		}
		x, ok := ndcgOf(q, hits)
		if !ok {
			continue
		}
		all = append(all, x)
		if sp != nil {
			if slices.Contains(sp.Dev, q.ID) {
				dev = append(dev, x)
			} else {
				holdout = append(holdout, x)
			}
		}
	}
	out.All, out.Dev, out.Holdout = pct(all), pct(dev), pct(holdout)
	return out
}

// ndcgOf is a question's nDCG@10: its DCG over its ideal, a gain of 1 for a
// gold file among the first ten distinct files of its answer. ok is false
// when there is no ideal to divide by — no gold file the tool's spelling
// names — and the question is left out of the samples.
func ndcgOf(q Question, hits Hits) (x float64, ok bool) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	want, err := goldFilesOf(q)
	if err != nil {
		return 0, false
	}
	files := hits.distinct()
	dcg := 0.0
	for i, f := range files[:min(len(files), 10)] {
		if _, gold := want[f]; gold {
			dcg += 1 / math.Log2(float64(i+2))
		}
	}
	idcg := 0.0
	for i := range min(len(want), 10) {
		idcg += 1 / math.Log2(float64(i+2))
	}
	if idcg == 0 {
		return 0, false
	}
	return dcg / idcg, true
}

// pct is the mean of the samples as a share, to one decimal; 0 without one.
func pct(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return rounded(100*s/float64(len(xs)), 1)
}
