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
	// SearchFTSGrown is the word search asked with the query grown by terms that stand as the index's words already.
	SearchFTSGrown(ctx context.Context, text string, terms []string, f *store.Filter, limit int) ([]store.Hit, error)
	TermDocs(ctx context.Context, terms []string) (int, map[string]int, error)
	IndexWords(text string) []string
}

// WordsOf is how the run reaches the store of every database its search asks — the service's own selection, a base's
// database of its own among them, never a store opened by the configuration alone: ask stands on each in turn, its
// error ends the walk. The caller gives it in Options.WordsOf; the run binds it to its token once the import wrote the
// corpus (bindWords).
type WordsOf func(ctx context.Context, tok *store.Token, ask func(Words) error) error

// everyWords is Words over the databases the run's search asks: the dual index made and filled on each before a
// question is asked; a question asked on each and the answers made one — best first, a tie keeping the earlier
// database's hit, the limit's first, as the service makes the legs' answers one —; the terms' document frequency
// summed over them; and the normaliser the first database's: one rule makes the index's words of the query and of
// its candidates, wherever the chunk stands.
type everyWords struct {
	of   WordsOf
	tok  *store.Token
	norm Words
}

// each stands ask on the store of every database the search asks, and keeps the first as the normaliser's.
func (e *everyWords) each(ctx context.Context, ask func(Words) error) error {
	return e.of(ctx, e.tok, func(w Words) error {
		if e.norm == nil {
			e.norm = w
		}
		return ask(w)
	})
}

func (e *everyWords) EnsureDualWords(ctx context.Context) error {
	return e.each(ctx, func(w Words) error { return w.EnsureDualWords(ctx) })
}

func (e *everyWords) FillDualWords(ctx context.Context) (int, error) {
	var total int
	err := e.each(ctx, func(w Words) error {
		n, err := w.FillDualWords(ctx)
		if err != nil {
			return fmt.Errorf("a database: %w", err)
		}
		total += n
		return nil
	})
	return total, err
}

// merged is a search asked on every database and the answers made one: best first, a tie keeping the earlier
// database's hit, the limit's first.
func (e *everyWords) merged(ctx context.Context, limit int, ask func(Words) ([]store.Hit, error)) ([]store.Hit, error) {
	var out []store.Hit
	err := e.each(ctx, func(w Words) error {
		hits, err := ask(w)
		out = append(out, hits...)
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b store.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return out[:min(len(out), max(limit, 0))], nil
}

func (e *everyWords) SearchFTSDual(ctx context.Context, text string, f *store.Filter, limit int) ([]store.Hit, error) {
	return e.merged(ctx, limit, func(w Words) ([]store.Hit, error) { return w.SearchFTSDual(ctx, text, f, limit) })
}

func (e *everyWords) SearchFTSGrown(ctx context.Context, text string, terms []string, f *store.Filter, limit int) ([]store.Hit, error) {
	return e.merged(ctx, limit, func(w Words) ([]store.Hit, error) { return w.SearchFTSGrown(ctx, text, terms, f, limit) })
}

func (e *everyWords) TermDocs(ctx context.Context, terms []string) (indexed int, docs map[string]int, err error) {
	docs = make(map[string]int, len(terms))
	err = e.each(ctx, func(w Words) error {
		n, d, err := w.TermDocs(ctx, terms)
		if err != nil {
			return fmt.Errorf("a database: %w", err)
		}
		indexed += n
		for t, c := range d {
			docs[t] += c
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return indexed, docs, nil
}

func (e *everyWords) IndexWords(text string) []string {
	if e.norm == nil {
		return nil
	}
	return e.norm.IndexWords(text)
}

// errNoWords: an arm of the words without the store's doors.
var errNoWords = errors.New("capsa eval: the arms of the words read the store's own index: open the database")

// bindWords is the arms' door bound to the run's token, once the import wrote the corpus and before a question is
// asked: the store of every database the run's search asks (WordsOf), or the one given ready (Words). For the
// dual-token arm alone the dual index is made and filled on each — never by a start and never by the ledger.
// Nothing runs for another arm.
func bindWords(ctx context.Context, opts *Options, tok *store.Token) error {
	if opts.Arm == nil || !IsWordArm(opts.Arm.Fusion) {
		return nil
	}
	if opts.WordsOf != nil {
		e := &everyWords{of: opts.WordsOf, tok: tok}
		if err := e.each(ctx, func(Words) error { return nil }); err != nil {
			return fmt.Errorf("the databases of the search: %w", err)
		}
		if e.norm == nil {
			return errNoWords
		}
		opts.Words = e
	}
	return makeDualWords(ctx, opts)
}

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

// askDualToken is one question's search over the dual index: the store's statement, every database the run reads —
// the token's restriction among them, through wordFilter — and the hits as the service gives a word leg's: a
// chunk's place, heading and text, its score.
func askDualToken(ctx context.Context, words Words, tok *store.Token, text string, limit int) (*service.Result, error) {
	hits, err := words.SearchFTSDual(ctx, text, wordFilter(tok), limit)
	if err != nil {
		return nil, fmt.Errorf("the dual word search: %w", err)
	}
	return &service.Result{Mode: dualMode, Hits: wordHits(hits)}, nil
}

// wordHits is the store's hits as the service gives a word leg's: a chunk's place, heading and text, its score.
func wordHits(hits []store.Hit) []service.Hit {
	out := make([]service.Hit, 0, len(hits))
	for i := range hits {
		h := &hits[i]
		out = append(out, service.Hit{Bundle: h.BundleSlug, Path: h.Path, Ord: h.Ord, Heading: h.Heading, Text: h.Text, Title: h.Title, Score: h.Score})
	}
	return out
}

// askPRFWords is one question's search with the pseudo-relevance feedback of the word leg: the first pass is the
// word search as the run's mode asks it, and growWords asks the second.
func askPRFWords(ctx context.Context, svc *service.Service, tok *store.Token, words Words, text string, limit int) (*service.Result, error) {
	first, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: service.ModeWord, SkipRerank: true})
	if err != nil {
		return nil, fmt.Errorf("the search: %w", err)
	}
	if first.Mode != ModeFTS {
		return nil, fmt.Errorf("%w: the words answered as %s", errLegFellBack, first.Mode)
	}
	return growWords(ctx, words, tok, text, first, limit)
}

// growWords is the second pass of the pseudo-relevance feedback over the first pass's answer: the candidates are the
// words of its top k chunks as the index's normaliser made them, their document frequency is the store's, the terms
// chosen (chooseExpansion) join the question — as they stand, never normalised again (SearchFTSGrown): a stem cut a
// second time is another word —, under the first pass's filter, and the answer blends the two passes. With no term
// to join, the first pass is the answer.
func growWords(ctx context.Context, words Words, tok *store.Token, text string, first *service.Result, limit int) (*service.Result, error) {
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
	hits, err := words.SearchFTSGrown(ctx, text, expansion, wordFilter(tok), limit)
	if err != nil {
		return nil, fmt.Errorf("the word search, grown by the terms: %w", err)
	}
	return &service.Result{Mode: prfMode, Hits: blendPasses(first.Hits, wordHits(hits), limit)}, nil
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
