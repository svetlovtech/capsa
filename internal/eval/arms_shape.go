package eval

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The shape arms: three shapes of an answer that cost no model — a cap on how many hits one folder may
// take, the query's terms ANDed over the word leg's own answer, and the query read as keywords, each
// embedded by itself. Each rides one leg of the product's search, asked as a server without a reranker
// answers it, and reorders or filters what the leg returned: nothing here changes the search. The forms
// are competitors' — agentmemory's cap a session, engram's `match_mode: all / any`, codebase-memory-mcp's
// minimum cosine over keywords — the ideas, never a line.

// The shape arms `--arm` takes.
const (
	// ArmCap2 takes a hit while its folder has fewer than capPerFolder taken,
	// the rest follow in the leg's order: the same hits, reordered.
	armCap2 = "cap-2"
	// ArmAll keeps, of the word leg's answer, the chunks whose text carries
	// every term of the query; the `any` list answers when none does.
	ArmAll = "all"
	// ArmKwMin embeds every keyword of the query — split on whitespace — by
	// itself and scores a chunk the minimum cosine over the keywords.
	armKwMin = "kw-min"
	// CapPerFolder is the cap's; topFolders the window the folder share reads.
	capPerFolder = 2
	topFolders   = 5
	// CapMode, allMode and kwMinMode are the modes a shape answer is recorded
	// under, as the service records `vector+rerank`; `all` falls back to the
	// leg's own `fts`.
	capMode   = "vector+cap-2"
	allMode   = "fts+all"
	kwMinMode = "vector+kw-min"
)

// ShapeArms is every shape arm `--arm` takes, in the order the document's
// tables carry them. rareCounts are the two rare-word queries of the all arm:
// the question's two rare words apart, then its three.
var (
	ShapeArms  = []string{armCap2, ArmAll, armKwMin}
	rareCounts = []int{2, 3}
)

// IsShape says whether an arm name is a shape arm's.
func IsShape(name string) bool { return slices.Contains(ShapeArms, name) }

// ShapeWordsOnly says whether every arm of a list is the all arm: it rides the words alone, so such a
// list needs no embeddings endpoint — `--mode fts` is its way too.
func ShapeWordsOnly(arms []Fusion) bool {
	return len(arms) > 0 && !slices.ContainsFunc(arms, func(a Fusion) bool { return a.Fusion != ArmAll })
}

// Shape is what a run asked of a shape arm and what the arm counted, in the
// run's memory.
type Shape struct {
	Name string
	// asked is the keywords kw-min searched for, failed those the provider
	// could not embed — the leg answered as another, or errored —, none the
	// questions whose text cut to no keyword.
	asked, failed, none int
	// fallback is the answers of all in which no chunk carried every term.
	fallback int
	// rareFigures is the all arm's rare-word queries, by their count of words.
	rareFigures map[int]*rareFigures
}

// NewShape is the shape arm's counter.
func NewShape(name string) *Shape { return &Shape{Name: name, rareFigures: map[int]*rareFigures{}} }

// ShapeFigures is what a run's JSON carries of an answer's shape, for every
// arm alike: aggregates and ids only, never a term, a keyword or a path.
type ShapeFigures struct {
	// Folders2Top5 is the share, in percent, of the answers that are not
	// empty whose first five hits hold two or more folders; Answers is how
	// many were read.
	Folders2Top5 float64 `json:"folders2_top5"`
	Answers      int     `json:"answers"`
	// All is the all arm's counts; kwMin the kw-min arm's.
	All   *allFigures   `json:"all,omitempty"`
	KwMin *kwMinFigures `json:"kw_min,omitempty"`
}

// AllFigures is what the all arm did.
type allFigures struct {
	// Fallback is the answers in which no chunk carried every term and the
	// `any` list answered.
	Fallback int `json:"fallback"`
	// Rare2 and Rare3 are the rare-word queries of two and of three words.
	Rare2 *rareFigures `json:"rare2,omitempty"`
	Rare3 *rareFigures `json:"rare3,omitempty"`
}

// RareFigures is one count of rare-word queries: the questions asked, the
// mean hits of the `any` answer and of the `all` one, the fallbacks, and R@5
// of the question's own gold in each, over the answerable ones.
type rareFigures struct {
	Questions  int     `json:"questions"`
	Answerable int     `json:"answerable"`
	HitsAny    float64 `json:"hits_any"`
	HitsAll    float64 `json:"hits_all"`
	Fallback   int     `json:"fallback"`
	R5Any      float64 `json:"r5_any"`
	R5All      float64 `json:"r5_all"`
	// WithoutWords is the questions whose query left no rare word among
	// the candidates: nothing is asked, and they are in neither mean.
	WithoutWords int `json:"without_words"`
}

// KwMinFigures is what the kw-min arm cost and did.
type kwMinFigures struct {
	// Keywords is the keyword searches asked — one embedding each at its
	// first ask; Failed the keywords the provider could not embed; None the
	// questions no keyword answered.
	Keywords int `json:"keywords"`
	Failed   int `json:"failed"`
	None     int `json:"none"`
}

// folderOf is a hit's folder: its path without the last segment. A path of
// one segment has the folder "".
func folderOf(path string) string {
	if folder, _, found := strings.CutLast(path, "/"); found {
		return folder
	}
	return ""
}

// Cap takes the hits in their order while their folder has fewer than most of
// them taken; the ones left follow in their own order — the backfill. The
// answer holds the leg's own hits, reordered: none is dropped.
func Cap(hits []service.Hit, most int) []service.Hit {
	if most < 1 || len(hits) == 0 {
		return hits
	}
	taken := map[string]int{}
	out := make([]service.Hit, 0, len(hits))
	rest := make([]service.Hit, 0)
	for i := range hits {
		f := folderOf(hits[i].Path)
		if taken[f] < most {
			taken[f]++
			out = append(out, hits[i])
			continue
		}
		rest = append(rest, hits[i])
	}
	return append(out, rest...)
}

// All keeps, of a word leg's answer in its order, the chunks whose text
// carries every term of the query, cut as the engine's tokeniser cuts them.
// ok is false when no chunk does: the caller answers the `any` list and
// counts the fallback. A query of no term is carried by every chunk.
func all(hits []service.Hit, query string) (kept []service.Hit, ok bool) {
	terms := termsOf(query)
	for i := range hits {
		if carries(hits[i].Text, terms) {
			kept = append(kept, hits[i])
		}
	}
	return kept, len(kept) > 0
}

// carries says whether a text carries every term: a term set is built only
// when there is something to find.
func carries(text string, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	have := map[string]struct{}{}
	for _, t := range termsOf(text) {
		have[t] = struct{}{}
	}
	for _, t := range terms {
		if _, ok := have[t]; !ok {
			return false
		}
	}
	return true
}

// rareTerms is the n terms of a query that the fewest of a word leg's candidates carry — the question's
// rare words, as no document frequency is readable through the product — among the terms at least one
// candidate carries: a term none carries is not a word of the answer. A tie keeps the query's order;
// fewer when the query has fewer.
func rareTerms(query string, candidates []service.Hit, n int) []string {
	count := map[string]int{}
	for i := range candidates {
		for _, t := range termsOf(candidates[i].Text) {
			count[t]++
		}
	}
	terms := slices.DeleteFunc(termsOf(query), func(t string) bool { return count[t] == 0 })
	slices.SortStableFunc(terms, func(a, b string) int { return cmp.Compare(count[a], count[b]) })
	return terms[:min(n, len(terms))]
}

// KwMin ranks the chunks the keywords' answers returned: a chunk every
// keyword returned is scored the minimum of the leg's cosines over them, best
// first; a chunk some returned is scored 0 and follows, the most keywords
// first; a tie keeps the order of first appearance. A chunk no keyword
// returned is no candidate.
func kwMin(answers [][]service.Hit) []service.Hit {
	type chunk struct {
		hit      service.Hit
		min      float64
		keywords int
	}
	byKey := map[string]*chunk{}
	order := make([]*chunk, 0)
	for _, ans := range answers {
		for i := range ans {
			k := chunkKey(&ans[i])
			c, ok := byKey[k]
			if !ok {
				c = &chunk{hit: ans[i], min: legScore(&ans[i]), keywords: 1}
				byKey[k], order = c, append(order, c)
				continue
			}
			c.min, c.keywords = min(c.min, legScore(&ans[i])), c.keywords+1
		}
	}
	if len(answers) == 0 {
		return nil
	}
	// order is the order of first appearance: a stable sort keeps it on a tie.
	var full, part []*chunk
	for _, c := range order {
		if c.keywords == len(answers) {
			full = append(full, c)
		} else {
			part = append(part, c)
		}
	}
	slices.SortStableFunc(full, func(x, y *chunk) int { return cmp.Compare(y.min, x.min) })
	slices.SortStableFunc(part, func(x, y *chunk) int { return cmp.Compare(y.keywords, x.keywords) })
	out := make([]service.Hit, 0, len(order))
	for _, c := range full {
		c.hit.Score = float32(c.min)
		out = append(out, c.hit)
	}
	for _, c := range part {
		// A chunk some keywords returned: the lowest score, 0.
		c.hit.Score = 0
		out = append(out, c.hit)
	}
	return out
}

// askShape is one question's answer under a shape arm: the leg is asked by
// name, as a server without a reranker answers it (SkipRerank: the arm is
// without a model), and a leg that answered as another refuses the arm. sh
// counts; nil is one of the arm's own, thrown away.
func askShape(ctx context.Context, svc *service.Service, tok *store.Token, q Question, limit int, opts *Options) (*service.Result, error) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	arm, sh := opts.Arm.Fusion, opts.Shape
	if sh == nil {
		sh = NewShape(arm)
	}
	switch arm {
	case armCap2:
		return shapeCap(ctx, svc, tok, q, limit)
	case ArmAll:
		return shapeAll(ctx, svc, tok, q, limit, sh, opts.Slug)
	case armKwMin:
		return shapeKwMin(ctx, svc, tok, q, limit, sh)
	}
	return nil, fmt.Errorf("%w: %q — %s", errUnknownArm, arm, strings.Join(ShapeArms, ", "))
}

// askLeg is one leg's search under a shape arm: by name, as a server without
// a reranker answers it (SkipRerank: the arm is without a model), and a leg
// that answered as another refuses the arm.
func askLeg(ctx context.Context, svc *service.Service, tok *store.Token, mode, text string, limit int) (*service.Result, error) {
	res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: mode, SkipRerank: true})
	if err != nil {
		// The reason names no query: the service's errors name none either.
		return nil, fmt.Errorf("the search: %w", err)
	}
	want := ModeVector
	if mode == service.ModeWord {
		want = ModeFTS
	}
	if res.Mode != want {
		return nil, fmt.Errorf("%w: the %s leg answered as %s", errLegFellBack, mode, res.Mode)
	}
	return res, nil
}

// shapeCap is the cap arm's answer: the vector leg's, capped per folder.
func shapeCap(ctx context.Context, svc *service.Service, tok *store.Token, q Question, limit int) (*service.Result, error) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	res, err := askLeg(ctx, svc, tok, service.ModeVector, q.Question, limit)
	if err != nil {
		return nil, err
	}
	res.Hits, res.Mode = Cap(res.Hits, capPerFolder), capMode
	return res, nil
}

// shapeAll is the all arm's answer: the word leg's, kept where every keyword
// of the question is met — or the leg's own, the fallback counted — and the
// question's rare words asked apart.
func shapeAll(ctx context.Context, svc *service.Service, tok *store.Token, q Question, limit int, sh *Shape, slug string) (*service.Result, error) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	res, err := askLeg(ctx, svc, tok, service.ModeWord, q.Question, limit)
	if err != nil {
		return nil, err
	}
	leg := res.Hits
	if kept, ok := all(leg, q.Question); ok {
		res.Hits, res.Mode = kept, allMode
	} else {
		sh.fallback++
	}
	if err := sh.rare(ctx, svc, tok, q, leg, limit, slug); err != nil {
		return nil, err
	}
	return res, nil
}

// shapeKwMin is the keywords arm's answer: the vector leg asked for each keyword of the question, the
// minimum over the answers.
func shapeKwMin(ctx context.Context, svc *service.Service, tok *store.Token, q Question, limit int, sh *Shape) (*service.Result, error) { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	var answers [][]service.Hit
	for kw := range strings.FieldsSeq(q.Question) {
		res, err := askLeg(ctx, svc, tok, service.ModeVector, kw, limit)
		if err != nil {
			// A keyword the provider could not embed: counted, and the
			// minimum is taken over the ones embedded.
			sh.failed++
			continue
		}
		sh.asked++
		answers = append(answers, res.Hits)
	}
	if len(answers) == 0 {
		sh.none++
	}
	return &service.Result{Mode: kwMinMode, Hits: kwMin(answers)}, nil
}

// rare asks a question's rare words apart — two, then three — of the words
// and of the all arm, and counts the hits of each answer, the fallbacks and
// whether the question's own gold is within the first five. A word search
// is one call, no model; the terms are never written anywhere.
func (sh *Shape) rare(ctx context.Context, svc *service.Service, tok *store.Token, q Question, candidates []service.Hit, limit int, slug string) error { //nolint:gocritic // hugeParam: a Question by value in every arm, as the set holds it
	want, err := goldFilesOf(q)
	if err != nil {
		return err
	}
	for _, n := range rareCounts {
		words := rareTerms(q.Question, candidates, n)
		f := sh.rareFigures[n]
		if f == nil {
			f = &rareFigures{}
			sh.rareFigures[n] = f
		}
		if len(words) == 0 {
			// Nothing to ask: a query whose terms none of the candidates
			// carries (a question of stop words alone, or of another
			// alphabet) is not searched — the service refuses an empty
			// query — and ends no run.
			f.WithoutWords++
			continue
		}
		text := strings.Join(words, " ")
		res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: service.ModeWord, SkipRerank: true})
		if err != nil {
			return fmt.Errorf("the rare words' search: %w", err)
		}
		if res.Mode != ModeFTS {
			return fmt.Errorf("%w: the words answered as %s", errLegFellBack, res.Mode)
		}
		kept, ok := all(res.Hits, text)
		if !ok {
			kept = res.Hits
		}
		f.countRare(corpusHits(res.Hits, slug), corpusHits(kept, slug), ok, want)
	}
	return nil
}

// countRare counts one answer of the rare words: its hits, a fallback of the
// "all" arm, and, for a question with gold, whether the gold is within the
// first five.
func (f *rareFigures) countRare(found, kept Hits, all bool, want map[scoredFile]struct{}) {
	f.Questions++
	f.HitsAny += float64(len(found.Paths))
	f.HitsAll += float64(len(kept.Paths))
	if !all {
		f.Fallback++
	}
	if len(want) > 0 {
		f.Answerable++
		if r := rank(found.distinct(), want); r > 0 && r <= 5 {
			f.R5Any++
		}
		if r := rank(kept.distinct(), want); r > 0 && r <= 5 {
			f.R5All++
		}
	}
}

// shapeFigures is what a run's JSON carries of its answers' shape: the folder
// share of every arm, and the counts of the shape arm it ran, if one did.
func shapeFigures(arm map[string]Hits, sh *Shape) *ShapeFigures {
	f := &ShapeFigures{}
	answers, many := answersSpanningFolders(arm)
	f.Answers = answers
	if f.Answers > 0 {
		f.Folders2Top5 = rounded(100*float64(many)/float64(f.Answers), 1)
	}
	if sh == nil {
		return f
	}
	switch sh.Name {
	case ArmAll:
		f.All = &allFigures{Fallback: sh.fallback, Rare2: sh.rareFigures[rareCounts[0]], Rare3: sh.rareFigures[rareCounts[1]]}
		for _, r := range []*rareFigures{f.All.Rare2, f.All.Rare3} {
			if r == nil {
				continue
			}
			r.HitsAny, r.HitsAll = mean(r.HitsAny, r.Questions), mean(r.HitsAll, r.Questions)
			r.R5Any, r.R5All = recallN(r.R5Any, r.Answerable), recallN(r.R5All, r.Answerable)
		}
	case armKwMin:
		f.KwMin = &kwMinFigures{Keywords: sh.asked, Failed: sh.failed, None: sh.none}
	}
	return f
}

// answersSpanningFolders counts an arm's answers that carry paths and those
// of them whose first folders name two or more: what Folders2Top5 is a share
// of.
func answersSpanningFolders(arm map[string]Hits) (answers, many int) {
	for _, h := range arm {
		if len(h.Paths) == 0 {
			continue
		}
		answers++
		folders := map[string]struct{}{}
		for _, p := range h.Paths[:min(topFolders, len(h.Paths))] {
			folders[folderOf(p)] = struct{}{}
		}
		if len(folders) >= 2 {
			many++
		}
	}
	return answers, many
}

// recallN is a count of questions within the first five as R@5, to one
// decimal; 0 without an answerable question.
func recallN(hits float64, n int) float64 {
	if n == 0 {
		return 0
	}
	return rounded(100*hits/float64(n), 1)
}
