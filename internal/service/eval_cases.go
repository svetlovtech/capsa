package service

// The reviewed set: a search miss an editor kept as a regression case of its base. A case is kept from a logged
// search — the question, the base, the tool and the mode are read from the log, never sent by a client — and is
// scoped to that base: a token outside it learns nothing of it, as of an unknown base.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ErrEvalCaseNoBase marks a keep from a logged search that asked every base: a case is scoped to one base, and a
// search of all of them names none.
var ErrEvalCaseNoBase = errors.New("capsa: the logged search asked every base; a case is kept from a search of one base")

// EvalCaseView is one case of the reviewed set as the routes answer it: the base by its slug, the question, the
// tool and the mode asked, the intended file and its section, who kept it and when, the last run's result with
// the time it was written, and whether the case regressed at that run. The question's text is in the answer
// alone: it never reaches a log line, an error or a URL.
type EvalCaseView struct {
	ID        int64                `json:"id"`
	Bundle    string               `json:"bundle"`
	Query     string               `json:"query"`
	Tool      string               `json:"tool"`
	Mode      string               `json:"mode"`
	Path      string               `json:"path"`
	Section   string               `json:"section,omitempty"`
	FromEntry int64                `json:"from_entry"`
	KeptBy    string               `json:"kept_by"`
	KeptAt    time.Time            `json:"kept_at"`
	Result    store.EvalCaseResult `json:"result"`
	ResultAt  *time.Time           `json:"result_at,omitempty"`
	Regressed bool                 `json:"regressed"`
}

func evalCaseView(slug string, c *store.EvalCase) EvalCaseView {
	return EvalCaseView{ID: c.ID, Bundle: slug, Query: c.Query, Tool: c.Tool, Mode: c.Mode, Path: c.Path, Section: c.Section,
		FromEntry: c.FromEntry, KeptBy: c.KeptBy, KeptAt: c.KeptAt, Result: c.Result, ResultAt: c.ResultAt, Regressed: c.Regressed}
}

// slugOfBase names a base by its id; one the registry no longer holds is not found.
func (s *Service) slugOfBase(ctx context.Context, id string) (string, error) {
	names, err := s.repo.BundleSlugs(ctx, []string{id})
	if err != nil {
		return "", wrap("the names of the bases", err)
	}
	if slug, ok := names[id]; ok {
		return slug, nil
	}
	return "", fmt.Errorf("%w: the base is gone", store.ErrNotFound)
}

// baseOfID answers the base of an id the caller never named — a logged search's, a case's — that the token may
// read. A base outside the reach is a bare ErrNoBundle: the message names no slug the token was not given.
func (s *Service) baseOfID(ctx context.Context, tok *store.Token, id string) (*store.Bundle, error) {
	slug, err := s.slugOfBase(ctx, id)
	if err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, ErrNoBundle
	}
	return b, nil
}

// EvalCases answers the cases of one base, oldest first: ErrNoBundle for an unknown base and for one outside the
// token's reach alike.
func (s *Service) EvalCases(ctx context.Context, tok *store.Token, bundle string) ([]EvalCaseView, error) {
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	cases, err := s.repo.EvalCases(ctx, []string{b.ID})
	if err != nil {
		return nil, fmt.Errorf("eval cases: %w", err)
	}
	out := make([]EvalCaseView, 0, len(cases))
	for i := range cases {
		out = append(out, evalCaseView(b.Slug, &cases[i]))
	}
	return out, nil
}

// foldHeading is a heading as the eval's judgment reads one: lower case, a run of whitespace one space, the ends
// trimmed.
func foldHeading(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// evalHeading answers the section of a file as the file writes it — "" when none is named — or refuses: a file
// that does not stand in the base is not found, and a heading the file does not have is ErrSectionNotFound.
func (s *Service) evalHeading(ctx context.Context, b *store.Bundle, path, section string) (string, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return "", err
	}
	c, err := repo.GetConcept(ctx, b.ID, NormalizePath(path))
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("%w: the intended file is not in the base", store.ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("the intended file: %w", err)
	}
	if section == "" {
		return "", nil
	}
	want := foldHeading(section)
	outline := okf.SplitSections(c.Body)
	for i := range outline.Len() {
		if title := outline.At(i).Title; foldHeading(title) == want {
			return title, nil
		}
	}
	return "", fmt.Errorf("%w: the section is not a heading of the file", ErrSectionNotFound)
}

// EvalTarget says whether a case's target stands in its base: the file, and the section when one is named. A run
// over the reviewed set asks it of every case — a target that does not stand is target missing, apart from a
// regression — and a keep asks it before anything is written. ErrNoBundle for a base outside the token's reach.
func (s *Service) EvalTarget(ctx context.Context, tok *store.Token, bundle, path, section string) error {
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return err
	}
	_, err = s.evalHeading(ctx, b, path, section)
	return err
}

// KeepEvalCase keeps a case from a logged search. The question, the base, the tool and the mode are the entry's —
// a client sends the entry's id, the intended file and, optionally, its section alone. The file must stand in the
// base and the section must be one of its headings, stored as the file writes it. A repeated save answers the case
// that stands, created false, and writes nothing. An entry no row has, one of a base outside the token's reach and
// one whose base is gone are ErrNotFound alike — the caller learns no base it was not given — and one that asked
// every base is ErrEvalCaseNoBase. The audit row is written in the same transaction, last.
func (s *Service) KeepEvalCase(ctx context.Context, tok *store.Token, actor string, entry int64, path, section string) (*EvalCaseView, bool, error) {
	e, err := s.repo.QueryByID(ctx, entry)
	if err != nil {
		return nil, false, fmt.Errorf("the logged search: %w", err)
	}
	if e.Bundle == "" {
		// A token given some bases learns nothing of a search that asked every base: as unknown to it as an id
		// no row has. A token of the whole installation is answered why.
		if len(tok.BundleIDs) > 0 {
			return nil, false, fmt.Errorf("the logged search: %w", store.ErrNotFound)
		}
		return nil, false, ErrEvalCaseNoBase
	}
	b, err := s.baseOfID(ctx, tok, e.Bundle)
	if err != nil {
		return nil, false, err
	}
	heading, err := s.evalHeading(ctx, b, path, section)
	if err != nil {
		return nil, false, err
	}
	c, created, err := s.repo.KeepEvalCase(ctx, &store.EvalCase{BundleID: b.ID, Query: e.Query, Tool: e.Tool, Mode: e.Mode, Path: NormalizePath(path), Section: heading,
		FromEntry: e.ID, KeptBy: actor, KeptAt: s.now().UTC()},
		store.AuditRow{TokenID: tok.ID, Actor: actor, Action: store.ActionEvalCaseKeep})
	if err != nil {
		return nil, false, fmt.Errorf("keep the case: %w", err)
	}
	view := evalCaseView(b.Slug, c)
	return &view, created, nil
}

// DropEvalCase drops a case of a base the token may read, with its audit row: ErrNotFound for an id no case has,
// ErrNoBundle for a case outside the token's reach, alike an unknown one.
func (s *Service) DropEvalCase(ctx context.Context, tok *store.Token, actor string, id int64) error {
	c, err := s.repo.EvalCase(ctx, nil, id)
	if err != nil {
		return fmt.Errorf("the case: %w", err)
	}
	if _, err := s.baseOfID(ctx, tok, c.BundleID); err != nil {
		return err
	}
	if err := s.repo.DropEvalCase(ctx, c, store.AuditRow{TokenID: tok.ID, Actor: actor, Action: store.ActionEvalCaseDrop}); err != nil {
		return fmt.Errorf("drop the case: %w", err)
	}
	return nil
}

// RecordEvalCases writes one run's results on the cases of a base the token may read and answers the ids of
// the cases that regressed at it: solved at the run before, not solved at this one. A target gone from the
// base is no regression. The ids are the write's own, read in no second statement: a case dropped after the
// write is still a regression of that run. The answer is never nil.
func (s *Service) RecordEvalCases(ctx context.Context, tok *store.Token, bundle string, results []store.EvalCaseResultWrite, at time.Time) ([]int64, error) {
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	regressed, err := s.repo.SetEvalCaseResults(ctx, b.ID, results, at)
	if err != nil {
		return nil, fmt.Errorf("write the results: %w", err)
	}
	if regressed == nil {
		return []int64{}, nil
	}
	return regressed, nil
}

// ErrInvalidEvalResult marks a page of a base's eval asked for a result that is not one of the five its address
// names — regressed, not_solved, target_missing, unrun or solved — or with a cursor that names another page.
var ErrInvalidEvalResult = errors.New("capsa: a page of a base's eval is by regressed, not_solved, target_missing, unrun or solved")

// EvalQuery is one page of a base's eval as a door was asked for it. Result filters the page — one of the five
// words the store's EvalRankOf knows, empty for every case; After is where the page before stopped; Limit caps the
// page at store.EvalCasesLimit, and zero is that page.
type EvalQuery struct {
	Result string
	After  store.EvalCasesCursor
	Limit  int
}

// EvalPage is one page of a base's eval as a screen shows it: the base's figures — whatever the page's filter —,
// its rows in the page's order, and Next where the next page starts, the zero value on the last page. Identifiers
// and figures alone: the question's text is in no field of it.
type EvalPage struct {
	Figures store.EvalFigures     `json:"figures"`
	Cases   []store.EvalCaseRow   `json:"cases"`
	Next    store.EvalCasesCursor `json:"-"`
}

// EvalOf is one page of a base's eval — the quality of the search as the last run over the reviewed set left it.
// A figure is the mark `capsa eval run --cases <base>` left on each case of the base: solved when its file is among
// the first five under its section. No run before the last is kept, and nothing is computed here: the store answers
// the counts and the page's rows in one read, and the question's text never leaves it. A result that is not one of
// the five and a cursor that names another page are refused before anything is read, and the token's restriction
// holds as on every read: a bundle it was not given answers as an unknown one.
func (s *Service) EvalOf(ctx context.Context, tok *store.Token, bundle string, q *EvalQuery) (*EvalPage, error) {
	if _, ok := store.EvalRankOf(q.Result); !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidEvalResult, q.Result)
	}
	// A cursor names where its last row stood: one of the five ranks and the row's id. A page of the not solved
	// holds two ranks — the regressed first —, so a cursor's rank is not the filter's alone.
	if q.After != (store.EvalCasesCursor{}) && (q.After.Rank < store.EvalRankRegressed || q.After.Rank > store.EvalRankSolved || q.After.ID < 1) {
		return nil, fmt.Errorf("%w: the cursor is not one this route made; start again without it", ErrInvalidEvalResult)
	}
	if q.Limit <= 0 || q.Limit > store.EvalCasesLimit {
		q.Limit = store.EvalCasesLimit
	}
	b, err := s.readableBundle(ctx, tok, bundle)
	if err != nil {
		return nil, err
	}
	page, err := s.repo.EvalCasesPage(ctx, store.EvalCasesQuery{BundleID: b.ID, Result: q.Result, After: q.After, Limit: q.Limit})
	if err != nil {
		return nil, fmt.Errorf("eval cases: %w", err)
	}
	return &EvalPage{Figures: page.Figures, Cases: page.Cases, Next: page.Next}, nil
}
