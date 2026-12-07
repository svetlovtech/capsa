package eval

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The Personalized PageRank arms: a term–chunk graph built by this file over
// the candidates one leg of the product's search returned — never in the store
// — and a PageRank seeded by capsa's own search. Nothing here changes the
// search. The graph is bipartite: a node for every chunk of the leg's answer
// and one for every term a chunk's text carries, an edge «a chunk carries a
// term». The terms are cut as the engine's tokeniser cuts them
// (docs/design.md §3): lowercased runs of Unicode letters and digits,
// everything else separating terms; a test holds the rule against the engine
// itself (arms_ppr_test.go). The forms are HippoRAG's as ideas, never a line
// ([docs/eval/arms_ppr.md]).
//
// How wide the graph is: the product answers at most 50 hits a call, so the
// graph holds the leg's top 50 and their terms alone — a chunk outside them is
// in no graph, and the second step re-ranks the candidates.

// The PPR arms `--arm` takes.
const (
	// ArmPPRPassage seeds every chunk node of the vector leg with its own
	// score — min–max inside the candidates — times PPRPassageSeed; the
	// terms only receive.
	ArmPPRPassage = "ppr-passage"
	// ArmPPRPassageFTS is ArmPPRPassage over the word leg's candidates.
	ArmPPRPassageFTS = "ppr-passage-fts" //nolint:gosec // G101: an arm's name over the words, not a credential
	// ArmPPRTerm seeds the terms of the word leg's graph that the query
	// carries, by exact match; a chunk's score is the sum of its terms' PPR
	// times 1 / the number of candidates carrying the term.
	ArmPPRTerm = "ppr-term"
	// PPRPassageMode and PPRWordMode are the modes a PPR answer is recorded
	// under, as the service records `vector+rerank`.
	PPRPassageMode = "vector+ppr"
	PPRWordMode    = "fts+ppr"
)

// PPRDamping is the damping of both arms, PPRPassageSeed the weight of a
// chunk's seed in HippoRAG 2 (0,05: the best of five in its Table 5);
// pprSteps is the most iterations and pprEpsilon the total change that ends
// them.
const (
	PPRDamping     = 0.5
	PPRPassageSeed = 0.05
	pprSteps       = 200
	pprEpsilon     = 1e-9
)

// PPRArms is every PPR arm `--arm` takes, in the order the document's tables
// carry them; pprWordArms the ones over the word leg's candidates.
var (
	PPRArms     = []string{ArmPPRPassage, ArmPPRPassageFTS, ArmPPRTerm}
	pprWordArms = []string{ArmPPRPassageFTS, ArmPPRTerm}
)

// IsPPR says whether an arm name is a PPR arm's.
func IsPPR(name string) bool { return slices.Contains(PPRArms, name) }

// PPRWordsOnly says whether every arm of a list is one over the word leg's
// candidates: such a list needs no embeddings endpoint — `--mode fts` is its
// door too.
func PPRWordsOnly(arms []Fusion) bool {
	return len(arms) > 0 && !slices.ContainsFunc(arms, func(a Fusion) bool { return !slices.Contains(pprWordArms, a.Fusion) })
}

// termsOf splits a text as the engine's tokeniser does: lowercased runs of
// Unicode letters and digits, everything else separating terms — `_`, `-` and
// an apostrophe split an identifier, camelCase is not split, a run of Han or
// kana characters is one term; no stemming, no prefix. Unique, in their order
// of first appearance.
func termsOf(text string) []string {
	out := []string{}
	seen := map[string]struct{}{}
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		t := b.String()
		b.Reset()
		if _, dup := seen[t]; dup {
			return
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		flush()
	}
	flush()
	return out
}

// pprGraph is the bipartite graph of a leg's candidates: node i under chunks
// is the chunk of hits[i], the nodes after them are the terms; adj lists a
// node's neighbours.
type pprGraph struct {
	chunks int
	adj    [][]int
	term   map[string]int
}

// newPPRGraph builds the graph of a leg's hits: a chunk's terms are those of
// its text — the heading is not in the engine's index and is none of the
// graph's.
func newPPRGraph(hits []service.Hit) *pprGraph {
	g := &pprGraph{chunks: len(hits), adj: make([][]int, len(hits)), term: map[string]int{}}
	for i := range hits {
		for _, t := range termsOf(hits[i].Text) {
			j, ok := g.term[t]
			if !ok {
				j = len(g.adj)
				g.term[t] = j
				g.adj = append(g.adj, nil)
			}
			g.adj[i] = append(g.adj[i], j)
			g.adj[j] = append(g.adj[j], i)
		}
	}
	return g
}

// ppr is the Personalized PageRank of the graph for a seed vector:
// p = (1 − d)·seed + d·Aᵀp, a neighbour's share of a node's mass — a node
// with no neighbour keeps none — iterated until the total change is under
// pprEpsilon, at most pprSteps times.
func (g *pprGraph) ppr(seed []float64) []float64 {
	p := slices.Clone(seed)
	next := make([]float64, len(seed))
	for range pprSteps {
		clear(next)
		total := 0.0
		for v := range seed {
			next[v] = (1 - PPRDamping) * seed[v]
			for _, u := range g.adj[v] {
				next[v] += PPRDamping * p[u] / float64(len(g.adj[u]))
			}
			total += math.Abs(next[v] - p[v])
		}
		p, next = next, p
		if total <= pprEpsilon {
			break
		}
	}
	return p
}

// Passage ranks a leg's candidates by Personalized PageRank seeded with each
// chunk's own score: min–max inside the candidates — a leg of one score seeds
// every chunk as its best — times PPRPassageSeed; the terms only receive. The
// hits are the leg's own, Score the chunk's PPR, best first; a tie keeps the
// leg's order.
func Passage(hits []service.Hit) []service.Hit {
	if len(hits) == 0 {
		return nil
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for i := range hits {
		lo, hi = min(lo, legScore(&hits[i])), max(hi, legScore(&hits[i]))
	}
	g := newPPRGraph(hits)
	seed := make([]float64, len(g.adj))
	for i := range hits {
		if hi > lo {
			seed[i] = PPRPassageSeed * (legScore(&hits[i]) - lo) / (hi - lo)
		} else {
			seed[i] = PPRPassageSeed
		}
	}
	return rankPPR(hits, g.ppr(seed)[:g.chunks])
}

// Term ranks the word leg's candidates by Personalized PageRank seeded on the
// terms the query carries — by exact match, as the tokeniser cut them — over
// the bipartite graph: a chunk's score is the sum over its terms of the
// term's PPR times 1 / the number of candidates carrying it. A query whose
// terms no candidate carries leaves the leg's order; so does a tie.
func Term(hits []service.Hit, query string) []service.Hit {
	if len(hits) == 0 {
		return nil
	}
	g := newPPRGraph(hits)
	seed := make([]float64, len(g.adj))
	for _, t := range termsOf(query) {
		if j, ok := g.term[t]; ok {
			seed[j] = 1
		}
	}
	p := g.ppr(seed)
	score := make([]float64, g.chunks)
	for i := range hits {
		for _, j := range g.adj[i] {
			score[i] += p[j] / float64(len(g.adj[j]))
		}
	}
	return rankPPR(hits, score)
}

// rankPPR is hits in the order of score, best first, a tie in the leg's
// order; Score is the rank's.
func rankPPR(hits []service.Hit, score []float64) []service.Hit {
	order := make([]int, len(hits))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(score[y], score[x]) })
	out := make([]service.Hit, 0, len(hits))
	for _, i := range order {
		hits[i].Score = float32(score[i])
		out = append(out, hits[i])
	}
	return out
}

// askPPR is one question's search under a PPR arm: the leg is asked by name,
// as a server without a reranker answers it (SkipRerank: the arm is without a
// model), and a leg that answered as another refuses the arm.
func askPPR(ctx context.Context, svc *service.Service, tok *store.Token, text string, limit int, arm string) (*service.Result, error) {
	leg, mode := service.ModeVector, ModeVector
	if slices.Contains(pprWordArms, arm) {
		leg, mode = service.ModeWord, ModeFTS
	}
	res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: leg, SkipRerank: true})
	if err != nil {
		return nil, fmt.Errorf("the %s leg: %w", leg, err)
	}
	if res.Mode != mode {
		return nil, fmt.Errorf("%w: the %s leg answered as %s", ErrLegFellBack, leg, res.Mode)
	}
	answer := PPRWordMode
	switch arm {
	case ArmPPRPassage:
		answer, res.Hits = PPRPassageMode, Passage(res.Hits)
	case ArmPPRPassageFTS:
		res.Hits = Passage(res.Hits)
	case ArmPPRTerm:
		res.Hits = Term(res.Hits, text)
	default:
		return nil, fmt.Errorf("%w: %q — %s", ErrUnknownArm, arm, strings.Join(PPRArms, ", "))
	}
	res.Mode = answer
	return res, nil
}
