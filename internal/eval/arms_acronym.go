package eval

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/acronym"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The arm of the acronyms: the search as the run's mode names it, asked again with the query grown — an
// acronym-shaped term of the question that the table of the acronyms knows (the pairs an import read out of
// the corpus, internal/acronym) is followed by its long form's words, the acronym kept — and the second
// answer is the arm's. A question with no acronym the table knows is answered as the search answers it. No
// model is in it, and nothing here changes the search: the table is the run's to read (LongForms), under the
// token's restriction by base as on every read.

const (
	// ArmAcronyms is the name `--arm` takes.
	ArmAcronyms = "acronyms"
	// acronymsSuffix ends the mode a grown answer is recorded under, as the service records `vector+rerank`.
	acronymsSuffix = "+acronyms"
)

// AcronymArms is every arm of the acronyms `--arm` takes.
var AcronymArms = []string{ArmAcronyms}

// IsAcronym says whether an arm name is the arm of the acronyms'.
func IsAcronym(name string) bool { return slices.Contains(AcronymArms, name) }

// errNoLongForms: the arm without the table of the acronyms.
var errNoLongForms = errors.New("capsa eval: --arm acronyms reads the table of the acronyms, and none is given")

// LongForms is where the arm reads the long forms from: the store's own, of every acronym asked — a bundle's
// among bundleIDs alone, nil standing for no restriction, the token's.
type LongForms func(ctx context.Context, bundleIDs, acronyms []string) (map[string][]string, error)

// grow is the question grown by the table's long forms: the text asked and whether a term was known.
func grow(ctx context.Context, long LongForms, tok *store.Token, text string) (grown string, found bool, err error) {
	terms := acronym.Terms(text)
	if len(terms) == 0 {
		return text, false, nil
	}
	forms, err := long(ctx, tok.BundleIDs, terms)
	if err != nil {
		return "", false, fmt.Errorf("the acronyms: %w", err)
	}
	g, ok := acronym.Expand(text, func(a string) ([]string, bool) {
		l, known := forms[a]
		return l, known
	})
	return g, ok, nil
}

// askAcronyms is one question's answer under the arm: the search as the run's mode asks it, asked again with the
// question grown; a question the table grows nothing is answered as the search answers it. The reranker is not
// asked, as a leg of a fusion is not.
func askAcronyms(ctx context.Context, svc *service.Service, tok *store.Token, text string, limit int, mode string, long LongForms) (*service.Result, error) {
	if long == nil {
		return nil, errNoLongForms
	}
	grown, found, err := grow(ctx, long, tok, text)
	if err != nil {
		return nil, err
	}
	if !found {
		res, err := svc.Search(ctx, tok, &service.Query{Text: text, Limit: limit, Mode: mode, SkipRerank: true})
		if err != nil {
			return nil, fmt.Errorf("the search: %w", err)
		}
		return res, nil
	}
	res, err := svc.Search(ctx, tok, &service.Query{Text: grown, Limit: limit, Mode: mode, SkipRerank: true})
	if err != nil {
		return nil, fmt.Errorf("the search: %w", err)
	}
	res.Mode += acronymsSuffix
	return res, nil
}
