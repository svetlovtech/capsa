package eval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Two arms of the words — the word leg's own, asked with `--mode fts` — under `capsa eval run --arm`:
//
//   - `dual-token`: a chunk's words indexed as two terms each, the stem the normaliser makes and the surface form,
//     and the query asked so too; the search is the word search's own statement over that column of the store's
//     (the dual index), BM25 as it ranks.
//   - `prf-words`: the pseudo-relevance feedback of the word leg (arms_prf.go): the mid-frequency terms of its top
//     k chunks join the query, and the leg is asked again; the answer blends the two passes.
//
// Both read the store through Words, given by the run; neither moves the default search.

const (
	// ArmDualToken is the arm of the dual index.
	ArmDualToken = "dual-token"
	// dualMode and prfMode are the answers' modes, as the substring's and the fusion's are their own.
	dualMode = "fts+dual"
	prfMode  = "fts+prf"
	// prfSecondWeight is the share of the second pass's score in the answer: a hit's score is its first-pass
	// score and this share of its second-pass one. A default, to be measured against the arm's row.
	prfSecondWeight = 0.25
)

// WordArms is the two arms of the words, as `--arm` names them.
var WordArms = []string{ArmDualToken, ArmPRFWords}

// IsWordArm says whether a name is one of the two arms of the words.
func IsWordArm(name string) bool { return slices.Contains(WordArms, name) }

// WordArmsWordsOnly says whether every arm of a list is an arm of the words: such a list needs no embeddings
// endpoint — `--mode fts` is its search mode.
func WordArmsWordsOnly(arms []Fusion) bool {
	return len(arms) > 0 && !slices.ContainsFunc(arms, func(a Fusion) bool { return !IsWordArm(a.Fusion) })
}

// Words is the store as the two arms read it: the dual index — made and filled by the run (EnsureDualWords,
// FillDualWords) and asked by its search (SearchFTSDual) — the document frequency of terms over the word search's
// index (TermDocs) and the index's normaliser (IndexWords). The store's own type satisfies it; the run refuses an
// arm of the words without it.
type Words interface {
	EnsureDualWords(ctx context.Context) error
	FillDualWords(ctx context.Context) (int, error)
	SearchFTSDual(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error)
	TermDocs(ctx context.Context, terms []string) (int, map[string]int, error)
	IndexWords(text string) []string
}

// errNoWords: an arm of the words without the store's doors.
var errNoWords = errors.New("capsa eval: the arms of the words read the store's own index: open the database")

// makeDualWords is the dual index's stand before the dual-token arm asks a question: made by the run alone, after
// the import wrote the chunks — never by a start and never by the ledger. Nothing runs for another arm.
func makeDualWords(ctx context.Context, opts *Options) error {
	if opts.Arm == nil || opts.Arm.Fusion != ArmDualToken {
		return nil
	}
	if opts.Words == nil {
		return errNoWords
	}
	if err := opts.Words.EnsureDualWords(ctx); err != nil {
		return fmt.Errorf("the dual index: %w", err)
	}
	if _, err := opts.Words.FillDualWords(ctx); err != nil {
		return fmt.Errorf("the dual words: %w", err)
	}
	return nil
}

// wordFilter is the filter an arm of the words asks the store under: the token's restriction by base, as the
// service stands it in the filter of every leg it asks — a restricted run reads its bundle alone, and a foreign
// chunk never enters an arm's answer — and nothing else: the store's exclusion of what is not current knowledge
// holds as on every read.
func wordFilter(tok *store.Token) *store.Filter {
	return &store.Filter{BundleIDs: slices.Clone(tok.BundleIDs)}
}

// askDualToken is one question's search over the dual index: the store's statement, every bundle the run reads —
// the token's restriction among them, through wordFilter — and the hits as the service gives a word leg's: a
// chunk's place, heading and text, its score.
func askDualToken(ctx context.Context, words Words, tok *store.Token, text string, limit int) (*service.Result, error) {
	hits, err := words.SearchFTSDual(ctx, text, wordFilter(tok), limit)
	if err != nil {
		return nil, fmt.Errorf("the dual word search: %w", err)
	}
	out := make([]service.Hit, 0, len(hits))
	for i := range hits {
		h := &hits[i]
		out = append(out, service.Hit{Bundle: h.BundleSlug, Path: h.Path, Ord: h.Ord, Heading: h.Heading, Text: h.Text, Title: h.Title, Score: h.Score})
	}
	return &service.Result{Mode: dualMode, Hits: out}, nil
}

// askPRFWords is one question's search with the pseudo-relevance feedback of the word leg: the first pass is the
// word search as the run's mode asks it, the candidates are the words of its top k chunks as the index's normaliser
// made them, their document frequency is the store's, the terms chosen (chooseExpansion) join the question, and the
// second pass is asked with the query so grown. With no term to join, the first pass is the answer.
func askPRFWords(ctx context.Context, svc *service.Service, tok *store.Token, words Words, text string, limit int) (*service.Result, error) {
	first, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: service.ModeWord, SkipRerank: true})
	if err != nil {
		return nil, fmt.Errorf("the search: %w", err)
	}
	if first.Mode != ModeFTS {
		return nil, fmt.Errorf("%w: the words answered as %s", errLegFellBack, first.Mode)
	}
	first.Mode = prfMode
	top := first.Hits[:min(PRFChunks, len(first.Hits))]
	texts := make([]string, 0, len(top))
	var terms []string
	for i := range top {
		w := words.IndexWords(top[i].Text)
		texts = append(texts, strings.Join(w, " "))
		terms = append(terms, w...)
	}
	indexed, docs, err := words.TermDocs(ctx, terms)
	if err != nil {
		return nil, fmt.Errorf("the terms' document frequency: %w", err)
	}
	expansion := chooseExpansion(words.IndexWords(text), texts, TermDocs{Chunks: indexed, Docs: docs}, PRFChunks, PRFTerms)
	if len(expansion) == 0 {
		return first, nil
	}
	second, err := svc.Search(ctx, tok, &service.Query{Text: text + " " + strings.Join(expansion, " "), Limit: limit, Mode: service.ModeWord, SkipRerank: true})
	if err != nil {
		return nil, fmt.Errorf("the search, grown by the terms: %w", err)
	}
	if second.Mode != ModeFTS {
		return nil, fmt.Errorf("%w: the words answered as %s, grown by the terms", errLegFellBack, second.Mode)
	}
	return &service.Result{Mode: prfMode, Hits: blendPasses(first.Hits, second.Hits, limit)}, nil
}

// blendPasses is the answer of the two passes over their union, by the chunk's place: a hit's score is its
// first-pass score and prfSecondWeight of its second-pass one — a hit of the second pass alone stands at that
// share — best first, a tie keeping the first pass's order, then the second's; the limit's first.
func blendPasses(first, second []service.Hit, limit int) []service.Hit {
	out := slices.Clone(first)
	at := make(map[string]int, len(first))
	for i := range out {
		at[chunkKey(&out[i])] = i
	}
	for i := range second {
		h := &second[i]
		h.Score = float32(prfSecondWeight * float64(h.Score))
		if j, ok := at[chunkKey(h)]; ok {
			out[j].Score += h.Score
			continue
		}
		out = append(out, *h)
	}
	slices.SortStableFunc(out, func(a, b service.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return out[:min(len(out), limit)]
}
