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

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The fusion arms: two legs the runner already asks — the vectors and the words — fused by a formula
// with no model in it, and a cut on the fused order. Nothing here changes the search. Each leg is the
// service's own answer to `service.Query{Mode: …}`, scored as the service scores it, and the fusion is
// a second ranking over the chunks of the two: a chunk found by one leg alone has that leg's score and
// none of the other's. The vector leg's score is the service's — the cosine with its key-term boost on
// top — which is the vector arm every published number was measured on.
//
// rrf-doc tests agreement across sections of a file. rrf-60+dedupe is the
// chunk fusion with the file key applied after it: of the fused order, the
// first chunk of a file alone stays — a file whose best chunk differs between
// the legs holds one place instead of two single-list ones, each at most one
// sixty-first. The other arms follow
// competitors' forms: fusion-abs is MilaMem's `(1−w)·BM25_norm + w·cosine` at w = 0,5,
// rrf-60 the RRF of k = 60 that xerj measured, w-06 the 0,6 / 0,4 weighting of MemPalace and maxmin-03
// Basic Memory's `max(v,f) + 0,3·min(v,f)`. The ideas, never a line.

// The fusions `--arm` takes.
const (
	// ArmFusionAbs is the fusion of absolute scores: half the cosine in
	// [0, 1], half the BM25 divided by the query's bound (Σ idf × (k1 + 1)
	// over its terms) — Options.BM25Max, which the store does not export.
	armFusionAbs = "fusion-abs"
	// ArmRRF60 is the reciprocal rank fusion at k = 60: a chunk's ranks in
	// the two legs, each as 1 / (60 + rank), summed.
	armRRF60 = "rrf-60"
	// ArmRRF60Dedupe is ArmRRF60 with the file key applied after the fusion:
	// of the fused order, the first chunk of a file alone stays.
	armRRF60Dedupe = "rrf-60+dedupe"
	// ArmRRFDoc gives each distinct file one rank per leg, even when the legs matched different chunks.
	armRRFDoc = "rrf-doc"
	// ArmW06 is 0,6 of the vectors and 0,4 of the words, each divided by
	// its leg's best score among the candidates.
	armW06 = "w-06"
	// ArmMaxMin03 is the larger of the two scores and 0,3 of the smaller:
	// the cosine in [0, 1], the BM25 divided by its best among the
	// candidates.
	armMaxMin03 = "maxmin-03"
	// Cut05 is the cut, a switch on every fusion: of the first ten fused
	// hits, the ones scoring at least half the best — the first one always.
	Cut05 = "cut-05"
	// FusionMode is the mode a fused answer is recorded under, in the
	// service's own words for the two legs — `vector` and `fts` — as it
	// records `vector+rerank`.
	fusionMode = "vector+fts"
)

// CutTop and cutShare are the cut's: the window it looks at and the share of
// the best a hit keeps.
const (
	cutTop   = 10
	cutShare = 0.5
)

// Arms is every fusion `--arm` takes, in the order the document's tables
// carry them: the six fusion arms, then the fusion's parameters over the
// file key (ParamArms).
var Arms = slices.Concat([]string{armFusionAbs, armRRF60, armRRF60Dedupe, armRRFDoc, armW06, armMaxMin03}, ParamArms)

// The fusion's parameters as arms, every one over the file key as `rrf-doc`
// ranks it — the first chunk of a file in a leg is the file's — so the key is
// not confounded with the parameter; `rrf-doc` is their control.
const (
	// ArmRRFDocK00 to ArmRRFDocK20 are the reciprocal rank fusion at k = 0,
	// 10 and 20: sixty was fixed on thirty lists (Bruch), and zero bounds the curve.
	armRRFDocK00 = "rrf-doc-k00"
	armRRFDocK10 = "rrf-doc-k10"
	armRRFDocK20 = "rrf-doc-k20"
	// ArmRRFDocW03 to ArmRRFDocW07 are the weighted ranks at sixty: w over
	// (sixty + the vector rank) plus one minus w over (sixty + the word
	// rank), w the vector leg's share — 0,3, 0,5 and 0,7; at a half it is
	// `rrf-doc`'s order.
	armRRFDocW03 = "rrf-doc-w03"
	armRRFDocW05 = "rrf-doc-w05"
	armRRFDocW07 = "rrf-doc-w07"
	// ArmDBSF03 to ArmDBSF07 are the distribution-based score fusion: each
	// leg's scores as z-scores over its own list, the fused score alpha times
	// the vector's plus one minus alpha times the word's, alpha 0,3, 0,5 and
	// 0,7.
	armDBSF03 = "dbsf-03"
	armDBSF05 = "dbsf-05"
	armDBSF07 = "dbsf-07"
)

// ParamArms is the parameters' arms in the document's order.
var ParamArms = []string{armRRFDocK00, armRRFDocK10, armRRFDocK20, armRRFDocW03, armRRFDocW05, armRRFDocW07, armDBSF03, armDBSF05, armDBSF07}

// rrfK is the sixty the weights are read at, as the service's fusion reads it.
const rrfK = 60

// Errors of the arms.
var (
	// ErrUnknownArm: a name `--arm` does not take.
	errUnknownArm = errors.New("capsa eval: not an arm")
	// ErrNoBM25Max: fusion-abs without the word score's bound of a query.
	errNoBM25Max = errors.New("capsa eval: fusion-abs needs the BM25 bound of a query, and none is given")
	// ErrLegFellBack: a leg answered as another — the vector leg fell back
	// to the words, and a fusion of the words with the words is no arm.
	errLegFellBack = errors.New("capsa eval: a leg of the fusion answered in another mode")
)

// Fusion is what `--arm` asked: a fusion and, when asked, the cut.
type Fusion struct {
	Fusion string
	Cut    bool
}

// String is the arm as a run's JSON names it: the fusion, `+cut-05` with the
// cut.
func (a Fusion) String() string {
	if a.Cut {
		return a.Fusion + "+" + Cut05
	}
	return a.Fusion
}

// ParseArm reads what `--arm` takes: one of Arms, then `+cut-05` at most once.
func ParseArm(s string) (Fusion, error) {
	// Only +cut-05 ends an arm's name: a name may carry a plus of its own.
	name, cut := s, ""
	found := strings.HasSuffix(s, "+"+Cut05)
	if found {
		name, cut = strings.TrimSuffix(s, "+"+Cut05), Cut05
	}
	// The PPR arms (arms_ppr.go), the substring arms (arms_substr.go), the
	// shape arms (arms_shape.go), the page arms (arms_page.go) and the arms of
	// the words (arms_words.go) ride the same flag, without the cut.
	if !slices.Contains(Arms, name) && !isPPR(name) && !IsSubstring(name) && !IsShape(name) && !IsPage(name) && !IsWordArm(name) && !IsAcronym(name) {
		return Fusion{}, fmt.Errorf("%w: %q — %s", errUnknownArm, s, strings.Join(slices.Concat(Arms, PPRArms, SubstrArms, ShapeArms, PageArms, WordArms, AcronymArms), ", "))
	}
	if found && (cut != Cut05 || IsSubstring(name) || IsShape(name) || IsPage(name) || IsWordArm(name) || IsAcronym(name)) {
		// The substring, the shape, the page and the words' arms ride without the cut, as the PPR arms do.
		return Fusion{}, fmt.Errorf("%w: %q — the switch is +%s, and not for this arm", errUnknownArm, s, Cut05)
	}
	return Fusion{Fusion: name, Cut: found}, nil
}

// Fuse ranks the chunks of the two legs by a fusion and, with the cut, keeps
// part of the order. The hits are the legs' own — path, heading and text as
// the service gave them — with Score the fused one, best first; a tie keeps
// the vector leg's order, then the word leg's. bm25max is the query's BM25
// bound, which fusion-abs alone reads; it is read before anything else, so
// an arm that cannot score fails before it is asked.
func fuse(a Fusion, vector, word []service.Hit, bm25max float64) ([]service.Hit, error) {
	if a.Fusion == armFusionAbs && !boundOK(bm25max) {
		return nil, errNoBM25Max
	}
	if a.Fusion == armRRF60 || a.Fusion == armRRF60Dedupe || isFileArm(a.Fusion) {
		var fused []service.Hit
		var scores []float64
		if a.Fusion == armRRF60 || a.Fusion == armRRF60Dedupe {
			// The chunk fusion by the service's own; rrf-60+dedupe applies
			// the file key after it, below.
			fused, scores = service.FuseRRF(vector, word, chunkKey)
		} else {
			fused, scores = fuseFiles(a.Fusion, firstPerFile(vector), firstPerFile(word))
		}
		for i := range fused {
			fused[i].Score, fused[i].Source = float32(scores[i]), fusionMode
		}
		if a.Fusion == armRRF60Dedupe {
			// The file key after the fusion: one place a file, the file's
			// first place — the fused order keeps its score's order.
			fused = firstPerFile(fused)
		}
		if a.Cut {
			fused = Cut(fused, cutTop, cutShare)
		}
		return fused, nil
	}
	u := union(vector, word)
	if len(u) == 0 {
		return nil, nil
	}
	vmax, fmax := 0.0, 0.0
	for _, c := range u {
		vmax, fmax = max(vmax, unit(c.v)), max(fmax, c.f)
	}
	if err := scoreBy(a, u, bm25max, vmax, fmax); err != nil {
		return nil, err
	}
	slices.SortStableFunc(u, func(x, y *candidate) int { return cmp.Compare(y.score, x.score) })
	out := make([]service.Hit, 0, len(u))
	for _, c := range u {
		c.hit.Score, c.hit.Source = float32(c.score), fusionMode
		out = append(out, c.hit)
	}
	if a.Cut {
		out = Cut(out, cutTop, cutShare)
	}
	return out, nil
}

// scoreBy gives every chunk of the union its fused score by the fusion: the
// bound is fusion-abs's alone, vmax and fmax the legs' best. A fusion that is
// no arm is errUnknownArm. Both RRF arms use the service's FuseRRF before
// the union is laid.
func scoreBy(a Fusion, u []*candidate, bm25max, vmax, fmax float64) error {
	switch a.Fusion {
	case armFusionAbs:
		scoreAbs(u, bm25max)
	case armW06:
		scoreWeighted(u, vmax, fmax)
	case armMaxMin03:
		scoreMaxMin(u, fmax)
	default:
		return fmt.Errorf("%w: %q — %s", errUnknownArm, a.Fusion, strings.Join(Arms, ", "))
	}
	return nil
}

func scoreAbs(u []*candidate, bm25max float64) {
	for _, c := range u {
		c.score = 0.5*unit(c.v) + 0.5*unit(ratio(c.f, bm25max))
	}
}

func scoreWeighted(u []*candidate, vmax, fmax float64) {
	for _, c := range u {
		c.score = 0.6*ratio(c.v, vmax) + 0.4*ratio(c.f, fmax)
	}
}

func scoreMaxMin(u []*candidate, fmax float64) {
	for _, c := range u {
		v, f := unit(c.v), ratio(c.f, fmax)
		c.score = max(v, f) + 0.3*min(v, f)
	}
}

// Cut keeps, of the first top hits in their order, the ones scoring at least
// share of the best — the first one always, so an answer is never emptied.
func Cut(hits []service.Hit, top int, share float64) []service.Hit {
	if len(hits) == 0 {
		return nil
	}
	best := max(legScore(&hits[0]), 0)
	out := hits[:1]
	for i := 1; i < min(top, len(hits)); i++ {
		if legScore(&hits[i]) >= share*best {
			out = append(out, hits[i])
		}
	}
	return out
}

// candidate is a chunk of the union of the two legs: the hit of the leg that
// returned it first, each leg's score, and the fused score.
type candidate struct {
	hit   service.Hit
	v, f  float64
	score float64
}

// union lays the two legs' chunks together, keyed by bundle, path and the
// chunk's place in its concept: the vector leg's hits in their order, then
// the word leg's hits the vector leg did not return, in theirs.
func union(vector, word []service.Hit) []*candidate {
	out := make([]*candidate, 0, len(vector)+len(word))
	byKey := make(map[string]*candidate, len(vector)+len(word))
	for i := range vector {
		c := &candidate{hit: vector[i], v: legScore(&vector[i])}
		byKey[chunkKey(&c.hit)] = c
		out = append(out, c)
	}
	for i := range word {
		if c, ok := byKey[chunkKey(&word[i])]; ok {
			c.f = legScore(&word[i])
			continue
		}
		c := &candidate{hit: word[i], f: legScore(&word[i])}
		byKey[chunkKey(&c.hit)] = c
		out = append(out, c)
	}
	return out
}

// firstPerFile ranks distinct files in order of first appearance. FuseRRF keeps
// the vector leg's first chunk when both legs found the file.
func firstPerFile(hits []service.Hit) []service.Hit {
	seen := make(map[string]struct{}, len(hits))
	out := make([]service.Hit, 0, len(hits))
	for i := range hits {
		key := priorKey(&hits[i])
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, hits[i])
	}
	return out
}

// chunkKey names a chunk of a leg's answer.
func chunkKey(h *service.Hit) string {
	return priorKey(h) + "\x1f" + strconv.Itoa(h.Ord)
}

// isFileArm says whether an arm ranks files, the first chunk of a file in a
// leg standing for it: `rrf-doc` and the parameters' arms.
func isFileArm(name string) bool {
	return name == armRRFDoc || slices.Contains(ParamArms, name)
}

// fuseFiles ranks the files of the two legs — each already one chunk a file —
// by `rrf-doc` or by one of its parameters' arms. The control is the service's
// own fusion at its k; a name that is no file arm is errUnknownArm.
func fuseFiles(name string, vector, word []service.Hit) (fused []service.Hit, scores []float64) {
	switch name {
	case armRRFDoc:
		return service.FuseRRF(vector, word, priorKey)
	case armRRFDocK00, armRRFDocK10, armRRFDocK20:
		return FuseRRFK(vector, word, priorKey, kOf[name])
	case armRRFDocW03, armRRFDocW05, armRRFDocW07:
		return fuseRanks(vector, word, priorKey, rrfK, wOf[name], 1-wOf[name])
	case armDBSF03, armDBSF05, armDBSF07:
		return fuseDBSF(vector, word, wOf[name])
	}
	return nil, nil
}

// The parameters' arms read their parameter here: k for the k arms, w and
// alpha for the others.
var (
	kOf = map[string]float64{armRRFDocK00: 0, armRRFDocK10: 10, armRRFDocK20: 20}
	wOf = map[string]float64{armRRFDocW03: .3, armRRFDocW05: .5, armRRFDocW07: .7, armDBSF03: .3, armDBSF05: .5, armDBSF07: .7}
)

// FuseRRFK is the reciprocal rank fusion at k: an item's score is
// 1 / (k + rank) summed over the legs that returned it, each rank one-based;
// best first, a tie keeping the vector leg's order, then the word leg's — the
// service's FuseRRF with its k as a parameter. The service's own k stays the
// service's: this copy is the eval's, for the arms that move it.
func FuseRRFK[T any, K comparable](vector, word []T, keyOf func(*T) K, k float64) (fused []T, scores []float64) {
	return fuseRanks(vector, word, keyOf, k, 1, 1)
}

// fuseRanks is the reciprocal rank fusion with the legs' terms weighted
// apart: wv over (k + the vector rank) plus wf over (k + the word rank), a
// leg that did not return the item adding nothing.
func fuseRanks[T any, K comparable](vector, word []T, keyOf func(*T) K, k, wv, wf float64) (fused []T, scores []float64) {
	type entry struct {
		item   T
		rv, rf int // the item's rank in the leg, one-based; 0 — the leg did not return it
	}
	entries := make([]entry, 0, len(vector)+len(word))
	at := make(map[K]int, len(vector)+len(word))
	for i := range vector {
		k := keyOf(&vector[i])
		at[k] = len(entries)
		entries = append(entries, entry{item: vector[i], rv: i + 1})
	}
	for i := range word {
		k := keyOf(&word[i])
		if p, ok := at[k]; ok {
			entries[p].rf = i + 1
			continue
		}
		at[k] = len(entries)
		entries = append(entries, entry{item: word[i], rf: i + 1})
	}
	score := func(rv, rf int) float64 {
		s := 0.0
		if rv > 0 {
			s += wv / (k + float64(rv))
		}
		if rf > 0 {
			s += wf / (k + float64(rf))
		}
		return s
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if c := cmp.Compare(score(a.rv, a.rf), score(b.rv, b.rf)); c != 0 {
			return -c
		}
		if c := cmp.Compare(rankOrLast(a.rv), rankOrLast(b.rv)); c != 0 {
			return c
		}
		return cmp.Compare(rankOrLast(a.rf), rankOrLast(b.rf))
	})
	fused = make([]T, len(entries))
	scores = make([]float64, len(entries))
	for i := range entries {
		fused[i] = entries[i].item
		scores[i] = score(entries[i].rv, entries[i].rf)
	}
	return fused, scores
}

// rankOrLast reads a leg's rank as the fused order compares them: a leg that
// did not return the item loses to every rank.
func rankOrLast(rank int) int {
	if rank == 0 {
		return math.MaxInt
	}
	return rank
}

// fuseDBSF is the distribution-based score fusion over the files: each leg's
// scores as z-scores over that leg's own list, and the fused score alpha times
// the vector's plus one minus alpha times the word's. A file one leg did not
// return has that leg's term at zero — the mean's. The vector's score is
// Hit.Cosine, the cosine as the vector leg measured it, and the hit's Score
// where it carries none; the word's is its Score. The ties keep the vector
// leg's order, then the word's, as the rank fusions do.
func fuseDBSF(vector, word []service.Hit, alpha float64) (fused []service.Hit, scores []float64) {
	type entry struct {
		hit    service.Hit
		v, f   float64
		rv, rf int
	}
	zv := zScores(vector, vectorScore)
	zf := zScores(word, legScore)
	entries := make([]entry, 0, len(vector)+len(word))
	at := make(map[string]int, len(vector)+len(word))
	for i := range vector {
		at[priorKey(&vector[i])] = len(entries)
		entries = append(entries, entry{hit: vector[i], v: zv[i], rv: i + 1})
	}
	for i := range word {
		if p, ok := at[priorKey(&word[i])]; ok {
			entries[p].f, entries[p].rf = zf[i], i+1
			continue
		}
		at[priorKey(&word[i])] = len(entries)
		entries = append(entries, entry{hit: word[i], f: zf[i], rf: i + 1})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if c := cmp.Compare(alpha*a.v+(1-alpha)*a.f, alpha*b.v+(1-alpha)*b.f); c != 0 {
			return -c
		}
		if c := cmp.Compare(rankOrLast(a.rv), rankOrLast(b.rv)); c != 0 {
			return c
		}
		return cmp.Compare(rankOrLast(a.rf), rankOrLast(b.rf))
	})
	fused = make([]service.Hit, len(entries))
	scores = make([]float64, len(entries))
	for i := range entries {
		fused[i] = entries[i].hit
		scores[i] = alpha*entries[i].v + (1-alpha)*entries[i].f
	}
	return fused, scores
}

// zScores is a leg's scores as z-scores over the leg's own list: the mean
// taken out, divided by the population's standard deviation. A list of one,
// or one of no spread, gives every score zero.
func zScores(hits []service.Hit, scoreOf func(*service.Hit) float64) []float64 {
	out := make([]float64, len(hits))
	if len(hits) < 2 {
		return out
	}
	xs := make([]float64, len(hits))
	sum := 0.0
	for i := range hits {
		xs[i] = scoreOf(&hits[i])
		sum += xs[i]
	}
	n := float64(len(hits))
	mean := sum / n
	// The variance is summed over the deviations from the mean, apart from it:
	// the mean of the squares less the square of the mean loses a spread
	// narrower than the rounding of the square — fifty cosines one float32
	// step apart read as flat.
	squares := 0.0
	for _, x := range xs {
		squares += (x - mean) * (x - mean)
	}
	variance := squares / n
	if variance <= 0 || math.IsNaN(variance) {
		return out
	}
	sd := math.Sqrt(variance)
	for i := range hits {
		out[i] = (xs[i] - mean) / sd
	}
	return out
}

// vectorScore is the vector leg's score of a hit: its cosine where it carries
// one, else its score — never a NaN or an infinity. The cosine is the one the
// leg measured: the service keeps it in Hit.Cosine apart from the score the
// key-term boost raised, so dbsf weighs no boost.
func vectorScore(h *service.Hit) float64 {
	if h.Cosine == nil {
		return legScore(h)
	}
	s := float64(*h.Cosine)
	if math.IsNaN(s) || math.IsInf(s, 0) {
		return 0
	}
	return s
}

// legScore is a hit's score as its leg scored it; a NaN or an infinity is no
// score.
func legScore(h *service.Hit) float64 {
	s := float64(h.Score)
	if math.IsNaN(s) || math.IsInf(s, 0) {
		return 0
	}
	return s
}

// unit is a score in [0, 1]: a cosine below none, above one — the key-term
// boost can carry the best past it — is one.
func unit(x float64) float64 { return min(max(x, 0), 1) }

// ratio is x over its leg's best: 0 where the best is nothing to divide by.
func ratio(x, best float64) float64 {
	if best <= 0 || math.IsNaN(best) || math.IsInf(best, 0) {
		return 0
	}
	return x / best
}

// boundOK says whether bm25max is a bound to divide by.
func boundOK(bm25max float64) bool {
	return bm25max > 0 && !math.IsNaN(bm25max) && !math.IsInf(bm25max, 0)
}

// BM25Max is where fusion-abs reads a query's BM25 bound from: Σ idf ×
// (k1 + 1) over the query's terms, as the index counts them. The store
// exports none today.
type bM25Max func(ctx context.Context, text string) (float64, error)

// ask is one question's search: the service's own, or — with a fusion — the
// two legs asked apart and fused. The product's own arm asks the mode the run
// named (mode, as the service's Query reads it), so the hybrid is asked even
// where the default already is, and asks for the reranker the run named
// (rerankOn) on every question, whatever the switch of the mode says; a run
// that named none asks the service as a server's search does. The legs are
// asked as a server without a reranker answers them (SkipRerank: the fusion
// is without a model), the vector leg by name so that a fallback is seen, and
// a leg that answered as another refuses the arm.
func ask(ctx context.Context, svc *service.Service, tok *store.Token, text string, limit int, a *Fusion, bm25max bM25Max, rerankOn bool, mode string) (*service.Result, error) {
	if a == nil || a.Fusion == "" {
		res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: mode, RerankOn: rerankOn})
		if err != nil {
			return nil, fmt.Errorf("the search: %w", err)
		}
		return res, nil
	}
	if isPPR(a.Fusion) {
		// A PPR arm ranks one leg's candidates (arms_ppr.go).
		if a.Cut {
			return nil, fmt.Errorf("%w: %q — %s takes no +%s", errUnknownArm, a.String(), a.Fusion, Cut05)
		}
		return askPPR(ctx, svc, tok, text, limit, a.Fusion)
	}
	legs, err := twoLegs(ctx, svc, tok, text, limit)
	if err != nil {
		return nil, err
	}
	var bound float64
	if a.Fusion == armFusionAbs {
		if bound, err = bm25max(ctx, text); err != nil {
			return nil, err
		}
	}
	fused, err := fuse(*a, legs[0], legs[1], bound)
	if err != nil {
		return nil, err
	}
	return &service.Result{Mode: fusionMode, Hits: fused}, nil
}

// twoLegs asks a fusion's two legs apart, by name, as a server without a reranker answers them
// (SkipRerank: the fusion is without a model): the vector leg by name, so that a fallback is seen. A
// leg that answered as another refuses the arm.
func twoLegs(ctx context.Context, svc *service.Service, tok *store.Token, text string, limit int) ([2][]service.Hit, error) {
	var legs [2][]service.Hit
	for i, leg := range [2][2]string{{service.ModeVector, ModeVector}, {service.ModeWord, ModeFTS}} {
		res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: leg[0], SkipRerank: true})
		if err != nil {
			return legs, fmt.Errorf("the %s leg: %w", leg[0], err)
		}
		if res.Mode != leg[1] {
			// The product's fallback is the vector arm's own; a fusion
			// of the words with the words is no arm. The reason names
			// no query.
			return legs, fmt.Errorf("%w: the %s leg answered as %s", errLegFellBack, leg[0], res.Mode)
		}
		legs[i] = res.Hits
	}
	return legs, nil
}

// serviceMode names a run's mode as the service's Query reads it: the hybrid
// is the service's default, and "" names it.
func serviceMode(mode string) string {
	switch mode {
	case ModeVector:
		return service.ModeVector
	case ModeFTS:
		return service.ModeWord
	default:
		return ""
	}
}

// Answer is what an answer holds, as a mean over the questions asked: its
// hits, and the bytes of their text — heading and chunk, the bytes an agent
// reads. The cut is read here: the hits left and the bytes against R@5.
type answer struct {
	Hits  float64 `json:"hits"`
	Bytes float64 `json:"bytes"`
}

// answerBytes is the bytes of the text of a list of hits.
func answerBytes(hits []service.Hit) int {
	n := 0
	for i := range hits {
		n += len(hits[i].Heading) + len(hits[i].Text)
	}
	return n
}

// mean is a over n, 0 without a sample.
func mean(a float64, n int) float64 {
	if n == 0 {
		return 0
	}
	return round1(a / float64(n))
}
