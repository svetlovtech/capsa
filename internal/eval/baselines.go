package eval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
)

// The two baselines beside the product's arm (docs/eval/locomo.md, "The two
// baselines"). A baseline asks no search: its answer is the same for every
// question, and what the run records is retrieval-only — the share of the
// questions whose answer-bearing concept is in the answer, and what the
// answer costs. The quality of an answer is a judge's to say, and a judge is
// a generative model: the harness's to call, never the product's — capsa
// calls no model.
const (
	// BaselineNone is no memory: the question and nothing else.
	BaselineNone = "no-memory"
	// BaselineFull is the full context: every concept of the corpus inside
	// the context window, longest first until it is full.
	BaselineFull = "full-context"
)

// Baselines is what `--baseline` takes.
var Baselines = []string{BaselineNone, BaselineFull}

// Errors of the baselines.
var (
	// ErrBaseline: a name that is not one of the two.
	ErrBaseline = errors.New("capsa eval: --baseline is no-memory or full-context")
	// ErrNoWindow: the full-context arm and no context window named. The
	// command looks no model's window up: whoever runs the arm names it.
	ErrNoWindow = errors.New("capsa eval: the full-context arm needs the context window, in tokens")
)

// ParseBaseline reads what `--baseline` takes: "" is no baseline — the
// product's arm — and else one of Baselines.
func ParseBaseline(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if slices.Contains(Baselines, s) {
		return s, nil
	}
	return "", fmt.Errorf("%w: %s", ErrBaseline, s)
}

// EstimateTokens is what a text is taken to cost a model: its bytes over
// four, rounded up. It is what the full-context arm fills a window by, and it
// is an estimate, never a count — it is not measured for any model, and a
// text not in the Latin script may cost more per byte. The tokens an answer
// costs are the answering model's own usage, which the harness that asks it
// records.
func EstimateTokens(text string) int {
	return (len(text) + 3) / 4
}

// Context is the full-context arm's window: what it holds and how much of
// the corpus it holds.
type Context struct {
	// Tokens is the window the run was given: the answering model's own.
	Tokens int `json:"tokens"`
	// EstimatedTokens is what the window holds by EstimateTokens — an
	// estimate, not a model's count; Bytes is what it holds.
	EstimatedTokens int `json:"estimated_tokens"`
	Bytes           int `json:"bytes"`
	// Concepts is how many of the corpus's concepts are in the window; Of
	// is how many the corpus holds.
	Concepts int `json:"concepts"`
	Of       int `json:"of"`
}

// FitScore is the share of the answerable questions of one category whose
// answer-bearing concept is in the answer.
type FitScore struct {
	Category string  `json:"category"`
	Fits     float64 `json:"fits"`
	N        int     `json:"n"`
}

// BaselineFigures is what a baseline's run records beside the scorer's
// figures: the one answer, and the questions it serves.
type BaselineFigures struct {
	// Name is the arm: BaselineNone or BaselineFull.
	Name string `json:"name"`
	// Window is the full-context arm's; nil for no memory.
	Window *Context `json:"window,omitempty"`
	// Fits is the share, in per cent, of the answerable questions with a
	// gold concept in the answer — for the full context, in the window.
	// FitsAll is the share with every gold concept of the question in it: a
	// multi-hop question needs more than one.
	Fits    float64 `json:"fits"`
	FitsAll float64 `json:"fits_all"`
	// ByCategory is Fits over the answerable questions of one category, in
	// the scorer's order.
	ByCategory []FitScore `json:"fits_by_category"`
	// AnswerTokens is what one answer costs by EstimateTokens: the window's
	// for the full context, 0 for no memory. The question is not counted.
	AnswerTokens int `json:"answer_tokens"`
}

// fullContext is the full-context arm's answer: the concepts of the bundle
// as the service exports them — the text an agent reads — longest first, the
// first that does not fit ending the window. The export goes to a directory
// of the run's own, removed here: nothing of it is kept, and none of it
// reaches a log, an error or the report.
func fullContext(ctx context.Context, svc *service.Service, slug string, window int) ([]string, Context, error) {
	var c Context
	if window < 1 {
		return nil, c, ErrNoWindow
	}
	if svc == nil {
		return nil, c, errors.New("capsa eval: the full-context arm reads the bundle through the service")
	}
	c.Tokens = window
	dir, err := os.MkdirTemp("", "capsa-eval-")
	if err != nil {
		return nil, c, fmt.Errorf("the full-context arm's directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err = svc.ExportBundle(ctx, slug, dir, false); err != nil {
		return nil, c, fmt.Errorf("the full-context arm: %w", err)
	}
	// Every read below is the root's own, never a path opened again: the
	// export is read back only through it.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, c, fmt.Errorf("the full-context arm's directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	type concept struct {
		path         string
		tokens, size int
	}
	var all []concept
	// index.md is the export's own — a listing it regenerates, not a stored
	// concept: it is not the corpus. A path of the walk is slash-separated
	// and relative to the root.
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() || p == "index.md":
			return nil
		}
		content, err := root.ReadFile(p)
		if err != nil {
			return fmt.Errorf("the export read back: %w", err)
		}
		// As the tool spells a concept: its path without ".md".
		all = append(all, concept{path: strings.TrimSuffix(p, ".md"), tokens: EstimateTokens(string(content)), size: len(content)})
		return nil
	})
	if err != nil {
		return nil, c, fmt.Errorf("the full-context arm: %w", err)
	}
	slices.SortFunc(all, func(a, b concept) int {
		if c := cmp.Compare(b.tokens, a.tokens); c != 0 {
			return c
		}
		return cmp.Compare(a.path, b.path)
	})
	paths := make([]string, 0, len(all))
	c.Of = len(all)
	for _, k := range all {
		if c.EstimatedTokens+k.tokens > window {
			break
		}
		c.EstimatedTokens += k.tokens
		c.Bytes += k.size
		c.Concepts++
		paths = append(paths, k.path)
	}
	return paths, c, nil
}

// baselineFigures is what a baseline's one answer means over a question set:
// the share of the answerable questions whose gold is in it — one concept of
// the question's, and every one — overall and by category, in the scorer's
// order. window is nil for no memory.
func baselineFigures(name string, qs []Question, window *Context, paths []string) *BaselineFigures {
	in := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		in[p] = struct{}{}
	}
	type tally struct{ n, any, all int }
	by := map[string]*tally{}
	var tot tally
	for _, q := range qs {
		if len(q.Gold) == 0 {
			continue
		}
		found := 0
		for _, g := range q.Gold {
			// As the scorer matches a gold file: the bundle dropped, ".md"
			// removed.
			_, rest, _ := strings.Cut(g, "/")
			if _, ok := in[strings.TrimSuffix(rest, ".md")]; ok {
				found++
			}
		}
		add := func(t *tally) {
			t.n++
			if found > 0 {
				t.any++
			}
			if found == len(q.Gold) {
				t.all++
			}
		}
		add(&tot)
		if q.Category != "" {
			if by[q.Category] == nil {
				by[q.Category] = &tally{}
			}
			add(by[q.Category])
		}
	}
	f := &BaselineFigures{Name: name, Window: window, Fits: percent(tot.any, tot.n), FitsAll: percent(tot.all, tot.n)}
	for _, c := range Categories {
		if s := by[c]; s != nil {
			f.ByCategory = append(f.ByCategory, FitScore{Category: c, Fits: percent(s.any, s.n), N: s.n})
			delete(by, c)
		}
	}
	for _, c := range slices.Sorted(maps.Keys(by)) {
		s := by[c]
		f.ByCategory = append(f.ByCategory, FitScore{Category: c, Fits: percent(s.any, s.n), N: s.n})
	}
	if window != nil {
		f.AnswerTokens = window.EstimatedTokens
	}
	return f
}

// percent is k of n in per cent, to one decimal; 0 of nothing.
func percent(k, n int) float64 {
	if n == 0 {
		return 0
	}
	return rounded(100*float64(k)/float64(n), 1)
}
