package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/eval"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// noRerank is what `--rerank` takes for no reranker at all: the vectors'
// order stands, whatever CAPSA_RERANK_BASE_URL says.
const noRerank = "none"

// newEvalCmd is `capsa eval`: measure retrieval through the product.
func newEvalCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Measure retrieval through the product",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newEvalRunCmd(c), newEvalScoreCmd(c), newEvalCompareCmd(c))
	return cmd
}

// newEvalScoreCmd is `capsa eval score`: a kept answer in the runner's shape
// — evalrun.py's, `capsa eval run --raw`'s — is scored over a question set
// by the same definitions, and becomes the document a comparison reads: how
// the answers of a run before the command enter one. No server, no token.
func newEvalScoreCmd(_ *cli) *cobra.Command {
	var questions, out, split string
	cmd := &cobra.Command{
		Use:   "score HITS.json",
		Short: "Score a kept answer over a question set",
		Args:  cobra.ExactArgs(1),
		// Files alone: no configuration is read, as `capsa lint --dir` reads
		// none.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(_ *cobra.Command, args []string) error {
			if questions == "" {
				return usagef("eval score needs --questions")
			}
			set, err := eval.LoadQuestions(questions)
			if err != nil {
				return fmt.Errorf("eval score: %w", err)
			}
			hits, err := eval.LoadArm(args[0])
			if err != nil {
				return fmt.Errorf("eval score: %w", err)
			}
			doc, err := eval.ScoreKept(set, hits, filepath.Base(args[0]), time.Now().UTC())
			if err != nil {
				return fmt.Errorf("eval score: %w", err)
			}
			sp, err := loadSplit(split)
			if err != nil {
				return fmt.Errorf("eval score: %w", err)
			}
			if sp != nil {
				if doc.Split, err = sp.Columns(doc.Rank, doc.Metrics, ""); err != nil {
					return fmt.Errorf("eval score: %w", err)
				}
			}
			if out != "" {
				if err := eval.WriteScored(out, doc); err != nil {
					return fmt.Errorf("eval score: %w", err)
				}
			}
			printJSON(doc)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&questions, "questions", "", "the question set: a JSON list of {id, question, category, gold}")
	f.StringVarP(&out, "out", "o", "", "also write the document to this file")
	f.StringVar(&split, "split", "", "the dev/holdout split of the question set (eval/splits/<set>.json): the figures over dev, over holdout and over the whole set")
	return cmd
}

// loadSplit reads --split: nil when no split is named.
func loadSplit(path string) (*eval.Split, error) {
	if path == "" {
		return nil, nil
	}
	sp, err := eval.LoadSplit(path)
	if err != nil {
		return nil, fmt.Errorf("--split: %w", err)
	}
	return sp, nil
}

// loadGate reads --gate: nil when no gate file is named.
func loadGate(path string) (*eval.Gate, error) {
	if path == "" {
		return nil, nil
	}
	g, err := eval.LoadGate(path)
	if err != nil {
		return nil, fmt.Errorf("--gate: %w", err)
	}
	return g, nil
}

// newEvalCompareCmd is `capsa eval compare`: one scored document against
// another, after against before — a run's JSON, a scored hit list — every
// metric with its difference, R@5 by category and the paired counts at R@1,
// R@5 and R@10. The gate: exit 1 when R@5 or MRR@10 dropped by more than
// --max-drop-r5 questions; 0 for a gate on one import. AFTER defaults to the
// last run under BEFORE's directory. With --split FILE the gate is on the
// holdout's column; with --gate FILE it is the gate file's — written before
// the run — and the after document is refused when it was run under another
// content of the file.
func newEvalCompareCmd(_ *cli) *cobra.Command {
	var asJSON bool
	var maxDrop float64
	var split, gate string
	cmd := &cobra.Command{
		Use:   "compare BEFORE.json [AFTER.json] [--split FILE.json] [--gate FILE.json]",
		Short: "One scored document against another, with a gate",
		Args:  cobra.RangeArgs(1, 2),
		// Files alone: no configuration is read, as `capsa lint --dir` reads
		// none.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			if maxDrop < 0 || math.IsNaN(maxDrop) || math.IsInf(maxDrop, 0) {
				return usagef("--max-drop-r5 is a number of questions, 0 or more")
			}
			g, err := loadGate(gate)
			if err != nil {
				return fmt.Errorf("eval compare: %w", err)
			}
			if err := compareUsage(g, cmd, split); err != nil {
				return err
			}
			cmp, err := compareDocuments(args, split, maxDrop, g)
			if err != nil {
				return err
			}
			if err := printCompare(asJSON, cmp); err != nil {
				return err
			}
			if regressed(cmp) {
				return fmt.Errorf("eval compare: %s", strings.TrimSuffix(cmp.Verdict(), "\n"))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&asJSON, "json", false, "the comparison as one JSON document")
	f.Float64Var(&maxDrop, "max-drop-r5", eval.DefaultMaxDrop, "the most a run may drop, in questions (0: a gate on one import); not with --gate")
	f.StringVar(&split, "split", "", "the dev/holdout split of the question set (eval/splits/<set>.json): the gate is on the holdout's questions")
	f.StringVar(&gate, "gate", "", "the gate file the after document was run under (a JSON file written before the run, as docs/benchmark.md, \"The gate\", says): its metric and threshold on the holdout are the exit code")
	return cmd
}

// compareUsage refuses a gate file without the split whose holdout it
// judges, and a threshold given twice: the file's and the flag's.
func compareUsage(g *eval.Gate, cmd *cobra.Command, split string) error {
	switch {
	case g != nil && cmd.Flags().Changed("max-drop-r5"):
		// The threshold is written in one place: the file, before the run,
		// or the command line.
		return usagef("--gate carries its threshold: --max-drop-r5 is not given with it")
	case g != nil && split == "":
		return usagef("--gate judges the holdout's column: name the split with --split")
	}
	return nil
}

// compareDocuments compares BEFORE with AFTER — the second argument, or the
// last run under BEFORE's directory — and judges the comparison by what the
// flags name: the gate on the holdout's questions, and the gate file.
func compareDocuments(args []string, split string, maxDrop float64, g *eval.Gate) (*eval.Comparison, error) {
	before := args[0]
	// AFTER defaults to the last run under BEFORE's directory.
	after := filepath.Join(filepath.Dir(before), eval.LastFile)
	if len(args) == 2 {
		after = args[1]
	}
	a, err := eval.LoadScored(before)
	if err != nil {
		return nil, fmt.Errorf("eval compare: %w", err)
	}
	b, err := eval.LoadScored(after)
	if err != nil {
		return nil, fmt.Errorf("eval compare: %w", err)
	}
	cmp, err := eval.Compare(a, b, filepath.Base(before), filepath.Base(after))
	if err != nil {
		return nil, fmt.Errorf("eval compare: %w", err)
	}
	cmp.Gate(maxDrop)
	if err := judge(cmp, a, b, split, maxDrop, g); err != nil {
		return nil, err
	}
	return cmp, nil
}

// judge applies to a comparison what its files say: with a split, the gate
// is on the holdout — the exit code is its verdict; with a gate file, its
// threshold, on its metric, over the holdout.
func judge(cmp *eval.Comparison, a, b *eval.Scored, split string, maxDrop float64, g *eval.Gate) error {
	sp, err := loadSplit(split)
	if err != nil {
		return fmt.Errorf("eval compare: %w", err)
	}
	if sp != nil {
		if err := cmp.OnHoldout(sp, a, b, maxDrop); err != nil {
			return fmt.Errorf("eval compare: %w", err)
		}
	}
	if g != nil {
		if err := cmp.Judge(g, sp, b); err != nil {
			return fmt.Errorf("eval compare: %w", err)
		}
	}
	return nil
}

// printCompare prints the comparison: one JSON document, or its text.
func printCompare(asJSON bool, cmp *eval.Comparison) error {
	if asJSON {
		printJSON(cmp)
		return nil
	}
	if _, err := fmt.Fprint(os.Stdout, cmp.Text()); err != nil {
		return fmt.Errorf("eval compare: write the comparison: %w", err)
	}
	return nil
}

// regressed tells whether the comparison's verdict is a regression — on the
// holdout when there is one, else on the whole set: the exit code.
func regressed(cmp *eval.Comparison) bool {
	return cmp.Holdout != nil && cmp.Holdout.Regression || cmp.Holdout == nil && cmp.Regression
}

// newEvalRunCmd is `capsa eval run`: a corpus is imported under --slug and a
// question set is asked of the service's search — the call `memory_search`
// makes, in process: no server, no token — and the answers are scored by the
// definitions of scripts/recompute_agentops.py. The arm's knobs are the
// server's own settings: the command sets none, and its JSON records the
// configuration it ran under (secrets masked). `--baseline` asks one of the
// two arms beside the product's — no memory, the full context — and no
// search (docs/benchmark.md, "The answer quality").
func newEvalRunCmd(c *cli) *cobra.Command {
	in := &evalRunFlags{mode: eval.ModeVector, wrap: true, limit: eval.DefaultLimit}
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Ask a question set of the search and score the answers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, closeLiteral, err := c.evalRunPrepared(cmd, in)
			if err != nil {
				return err
			}
			if closeLiteral != nil {
				defer closeLiteral()
			}
			return r.write(cmd)
		},
	}
	f := cmd.Flags()
	f.StringVar(&in.corpus, "corpus", "", "the bundle's directory, imported under --slug (optional with --no-import: --slug names what is stored)")
	f.StringVar(&in.questions, "questions", "", "the question set: a JSON list of {id, question, category, gold}")
	f.StringVar(&in.slug, "slug", "", "the bundle the corpus is imported under (default eval-<the directory's name>; required with --no-import and no --corpus)")
	f.StringVarP(&in.mode, "mode", "m", eval.ModeVector, "the search asked: "+eval.ModeVector+" (the configured embeddings model) or "+eval.ModeFTS+" (the words, no endpoint)")
	f.StringVar(&in.rerank, "rerank", "", "the reranker's model, on CAPSA_RERANK_BASE_URL; "+noRerank+" for none (default: as configured)")
	f.IntVarP(&in.limit, "limit", "l", eval.DefaultLimit, "hits a question asks for, 1 to 50")
	f.StringVarP(&in.out, "out", "o", "", "write <UTC time>-<mode>.json and last.json under this directory")
	f.BoolVar(&in.noImport, "no-import", false, "the bundle is stored already: ask the questions, import nothing")
	f.StringVar(&in.split, "split", "", "the dev/holdout split of the question set (eval/splits/<set>.json): the figures over dev, over holdout and over the whole set")
	f.StringVar(&in.arm, "arm", "", "a second ranking over what the search returned, no model in it: "+strings.Join(slices.Concat(eval.Arms, eval.PPRArms, eval.SubstrArms, eval.ShapeArms), "|")+", the fusions each with +"+eval.Cut05+", or several apart by commas, asked in one process; the fusions ask the vectors and the words")
	f.StringVar(&in.gate, "gate", "", "the gate file the run is judged by (a JSON file written before the run, as docs/benchmark.md, \"The gate\", says): its SHA-256 is recorded in the run's JSON; with a list of arms or of priors, as many files as of them, apart by commas")
	f.StringVar(&in.prior, "prior", "", "a second ranking over the door's own answer, no model in it: "+strings.Join(eval.Priors, "|")+", each with a dash and λ of the grid (00, 05, 10, 20), or several apart by commas; use and age are fed by the dev half of the questions")
	f.BoolVarP(&in.wrap, "wrap", "w", true, "the directory's plain markdown becomes concepts, as an import's --wrap does")
	f.BoolVar(&in.allowSecrets, "allow-secrets", false, "import the corpus although a line looks like a secret (CAPSA-W007); the run is refused before anything is written otherwise, as an import is")
	f.StringVar(&in.baseline, "baseline", "", "a baseline beside the product's arm, no search asked: "+strings.Join(eval.Baselines, "|")+" (docs/benchmark.md, \"The answer quality\")")
	f.IntVar(&in.contextTokens, "context-tokens", 0, "with --baseline "+eval.BaselineFull+": the answering model's context window, in tokens — the concepts are taken longest first until it is full")
	f.StringVar(&in.raw, "raw", "", "also write the answers (the paths: private) in the runner's shape to this file, 0600")
	return cmd
}

// evalRunFlags is what `eval run` was given: the values of its flags.
type evalRunFlags struct {
	corpus, questions, slug, mode, rerank, out, raw, split, gate, arm, prior, baseline string
	limit, contextTokens                                                               int
	wrap, noImport, allowSecrets                                                       bool
}

// evalRun is one `eval run` in progress: its flags and what they resolve to
// before the first question is asked.
type evalRun struct {
	flags evalRunFlags
	// base is the baseline asked: "" for the product's arm.
	base      string
	fused     []eval.Fusion
	priors    []*eval.Prior
	gates     []*eval.Gate
	questions []eval.Question
	// slug is the bundle's name once the default is taken.
	slug  string
	split *eval.Split
	svc   *service.Service
	// asked is the reranker named in a report: "" when none orders the answer.
	asked string
	// recorded is the configuration the reports carry (secrets masked).
	recorded map[string]string
	// several: a list of arms or of priors, each written under a name of its own.
	several bool
	// literal reads the substring arm's matches; nil when no arm needs it.
	literal eval.Literal
}

// evalRunPrepared refuses what the usage rules out — before anything is read
// or opened — then reads the gate files, the question set and the split, and
// opens the service the questions are asked of and, for a substring arm, the
// literal index's client. That client is the caller's to close: nothing is
// opened when no arm needs it.
func (c *cli) evalRunPrepared(cmd *cobra.Command, in *evalRunFlags) (*evalRun, func(), error) {
	r := &evalRun{flags: *in, slug: in.slug}
	base, err := parseBaseline(in.baseline)
	if err != nil {
		return nil, nil, usagef("%s", strings.TrimPrefix(err.Error(), "capsa eval: "))
	}
	// A baseline asks no search: it takes no door, no reranker and no
	// fusion, and no memory needs no corpus at all — the full context is
	// imported as any arm's bundle is (--corpus, or --no-import with --slug
	// for one that is stored) and fills the window it is given.
	if err := in.checkFlags(base, cmd.Flags().Changed); err != nil {
		return nil, nil, err
	}
	if r.fused, r.priors, err = c.evalRunArms(in); err != nil {
		return nil, nil, err
	}
	r.base = base
	if err := r.readInputs(c); err != nil {
		return nil, nil, err
	}
	r.recorded = recordedConfiguration(&c.cfg)
	if err := r.openService(c); err != nil {
		return nil, nil, err
	}
	var closeLiteral func()
	if r.literal, closeLiteral, err = c.substringLiteral(cmd, r.fused, in.limit); err != nil {
		return nil, nil, err
	}
	// Every arm in this one process: a question's vector is made once — the
	// provider's query cache answers the arms after the first — and the
	// import is the first arm's alone. A list writes each arm under --out's
	// own directory of its name.
	r.several = len(r.fused) > 1 || len(r.priors) > 1
	return r, closeLiteral, nil
}

// checkFlags refuses a combination of flags the usage rules out: a baseline's
// knobs, the inputs the run needs and the search's own range.
func (in *evalRunFlags) checkFlags(base string, changed func(string) bool) error {
	if err := in.checkBaseline(base, changed); err != nil {
		return err
	}
	if err := in.checkInputs(base); err != nil {
		return err
	}
	return in.checkSearch()
}

// checkBaseline: a baseline takes no --mode, no --limit, no --rerank model, no
// --arm and no --prior; --context-tokens is the full-context arm's window, and
// that arm needs it.
func (in *evalRunFlags) checkBaseline(base string, changed func(string) bool) error {
	if base == "" {
		return nil
	}
	switch {
	case in.shapesSearch(changed):
		return usagef("--baseline asks no search: it takes no --mode, --limit, --rerank model, --arm or --prior")
	case changed("context-tokens") && base != eval.BaselineFull:
		return usagef("--context-tokens is the full-context arm's window")
	case base == eval.BaselineFull && in.contextTokens < 1:
		return usagef("--baseline %s needs --context-tokens: the answering model's context window", eval.BaselineFull)
	}
	return nil
}

// shapesSearch says whether a flag that shapes a search is set: an arm, a
// prior, a reranker's model, or --mode or --limit given.
func (in *evalRunFlags) shapesSearch(changed func(string) bool) bool {
	return in.arm != "" || in.prior != "" || in.rerank != "" && in.rerank != noRerank || changed("mode") || changed("limit")
}

// evalRunNeedsCorpus is what `eval run` answers when its inputs are not named.
const evalRunNeedsCorpus = "eval run needs --corpus and --questions; with --no-import, --questions and --slug ask a bundle that is stored already"

// checkInputs: the questions are always needed; the corpus is too, unless
// the bundle is stored and --no-import with --slug names it, or no memory is
// asked at all — without a directory there is no default name.
func (in *evalRunFlags) checkInputs(base string) error {
	// With --no-import a bundle that is stored is asked: --corpus is
	// optional there and --slug names it.
	switch {
	case in.questions == "":
		return usagef("%s", evalRunNeedsCorpus)
	case base != eval.BaselineNone && in.corpus == "" && (!in.noImport || in.slug == ""):
		return usagef("%s", evalRunNeedsCorpus)
	}
	return nil
}

// checkSearch: the mode is one of the two, and the limit 1 to 50.
func (in *evalRunFlags) checkSearch() error {
	switch {
	case in.mode != eval.ModeVector && in.mode != eval.ModeFTS:
		return usagef("--mode is %s or %s", eval.ModeVector, eval.ModeFTS)
	case in.limit < 1 || in.limit > 50:
		return usagef("--limit is 1 to 50")
	}
	return nil
}

// evalRunArms reads `--arm` and `--prior` — one fusion or one prior, or a
// list of them apart by commas — and refuses what the usage rules out for
// them. The reranker's endpoint is asked between the two, and a prior that the
// dev half feeds is said to need the split.
func (c *cli) evalRunArms(in *evalRunFlags) ([]eval.Fusion, []*eval.Prior, error) {
	fused, err := parseArms(in.arm)
	if err != nil {
		return nil, nil, usagef("%s", strings.TrimPrefix(strings.TrimPrefix(err.Error(), "--arm: "), "capsa eval: "))
	}
	if err := in.checkArms(fused); err != nil {
		return nil, nil, err
	}
	if err := c.checkRerankEndpoint(in); err != nil {
		return nil, nil, err
	}
	priors, err := parsePriors(in.prior)
	if err != nil {
		return nil, nil, usagef("%s", strings.TrimPrefix(strings.TrimPrefix(err.Error(), "--prior: "), "capsa eval: "))
	}
	return fused, priors, checkPriors(priors, in.split, fused)
}

// checkArms: the legs are asked of a service with a provider, as the vector
// arm's is, and no reranker orders them — the fusion is without a model. The
// PPR arms over the words alone need no provider (arms_ppr.go).
func (in *evalRunFlags) checkArms(fused []eval.Fusion) error {
	if len(fused) == 0 {
		return nil
	}
	if in.mode != eval.ModeVector && !wordsOnlyArms(fused) {
		return usagef("--arm asks the vectors and the words: it goes with --mode %s (or --mode %s for %s and %s alone)", eval.ModeVector, eval.ModeFTS, strings.Join(eval.PPRArms[1:], "|"), eval.ArmAll)
	}
	if in.rerank != "" && in.rerank != noRerank {
		return usagef("--arm fuses the two legs as the search ranked them: it takes no --rerank model")
	}
	return nil
}

// wordsOnlyArms says whether every arm of the list reads the words alone.
func wordsOnlyArms(fused []eval.Fusion) bool {
	return eval.PPRWordsOnly(fused) || eval.SubstringWordsOnly(fused) || eval.ShapeWordsOnly(fused)
}

// checkRerankEndpoint: a reranker's model is asked of the endpoint, so the
// endpoint is configured.
func (c *cli) checkRerankEndpoint(in *evalRunFlags) error {
	if in.rerank != "" && in.rerank != noRerank && c.cfg.RerankBaseURL == "" {
		return errors.New("eval run: --rerank names a model of the rerank endpoint, and CAPSA_RERANK_BASE_URL is empty")
	}
	return nil
}

// checkPriors: a second ranking over the door's own answer (arms_priors.go).
// Use and age are fed by the dev half, so they need the split — said before
// the import costs anything; and a prior ranks no fusion's answer.
func checkPriors(priors []*eval.Prior, split string, fused []eval.Fusion) error {
	for _, p := range priors {
		if p.NeedsSplit() && p.Lambda > 0 && split == "" {
			return usagef("--prior %s is fed by the dev half of the questions: name the split with --split", p)
		}
	}
	if len(fused) > 0 && len(priors) > 0 {
		return usagef("--prior ranks the door's own answer: it takes no --arm")
	}
	return nil
}

// readInputs reads what the run is judged and asked by — the gate files, the
// question set and the split. The gate files are read before the
// configuration is asked: with a list of arms or of priors there are as many
// of them.
func (r *evalRun) readInputs(c *cli) error {
	var err error
	if r.gates, err = loadGates(r.flags.gate, max(len(r.fused), len(r.priors))); err != nil {
		return err
	}
	if err := c.checkEmbeddingsEndpoint(&r.flags, r.base); err != nil {
		return err
	}
	if r.questions, err = eval.LoadQuestions(r.flags.questions); err != nil {
		return fmt.Errorf("eval run: %w", err)
	}
	if r.slug == "" && r.base != eval.BaselineNone {
		r.slug = eval.Slug(r.flags.corpus)
	}
	if r.split, err = loadSplit(r.flags.split); err != nil {
		return fmt.Errorf("eval run: %w", err)
	}
	return checkGateSets(r.gates, r.split)
}

// checkEmbeddingsEndpoint: a vector arm needs an embeddings endpoint; the
// word search measures without one.
func (c *cli) checkEmbeddingsEndpoint(in *evalRunFlags, base string) error {
	if base == "" && in.mode == eval.ModeVector && c.cfg.EmbeddingsBaseURL == "" {
		return fmt.Errorf("eval run: a vector arm needs an embeddings endpoint (CAPSA_EMBEDDINGS_BASE_URL); --mode %s measures the word search", eval.ModeFTS)
	}
	return nil
}

// checkGateSets: every gate file is written for the split's question set.
func checkGateSets(gates []*eval.Gate, sp *eval.Split) error {
	for _, g := range gates {
		if g != nil && sp != nil && g.Set != sp.Set {
			return usagef("--gate is written for the set %s and --split is %s's", g.Set, sp.Set)
		}
	}
	return nil
}

// openService opens the service the questions are asked of. No memory opens
// nothing: no server is needed, and a nil service is the run's to take. The
// full context reads the bundle as the word search's service would, with no
// embeddings asked; a baseline takes that service and no reranker.
func (r *evalRun) openService(c *cli) error {
	if r.base == eval.BaselineNone {
		return nil
	}
	asked, reranker := r.flags.mode, r.flags.rerank // the product's arm: as named
	if r.base != "" {
		asked, reranker = eval.ModeFTS, noRerank
	}
	svc, err := c.evalArmService(asked, reranker)
	if err != nil {
		return err
	}
	r.svc = svc
	r.asked = r.flags.rerank
	if r.asked == noRerank || len(r.fused) > 0 {
		r.asked = ""
	}
	return nil
}

// substringLiteral opens the repository the substring arm reads the engine's
// literal matches through, over the same server: the index is built here, on
// a server a measurement runs on, never by a start. The client stays open
// while the questions are asked — the returned function closes it.
func (c *cli) substringLiteral(cmd *cobra.Command, fused []eval.Fusion, limit int) (eval.Literal, func(), error) {
	if !slices.ContainsFunc(fused, func(a eval.Fusion) bool { return eval.IsSubstring(a.Fusion) }) {
		return nil, nil, nil
	}
	client, err := c.cfg.NewClient()
	if err != nil {
		return nil, nil, fmt.Errorf("open the database: %w", err)
	}
	repo, err := c.cfg.NewRepo(cmd.Context(), client)
	if err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("configuration: %w", err)
	}
	if err := repo.EnsureSubstring(cmd.Context()); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("the substring index: %w", err)
	}
	literal := func(ctx context.Context, needle string) ([]store.Hit, error) {
		// One more than the rare arm's bound, so it can tell a full answer.
		return repo.SearchGrep(ctx, needle, &store.Filter{}, max(limit, eval.SubstrRare+1))
	}
	return literal, func() { _ = client.Close() }, nil
}

// write asks every arm in this one process and prints the reports: one as it
// is, a list as a list.
func (r *evalRun) write(cmd *cobra.Command) error {
	reps := make([]*eval.Report, 0, max(len(r.fused), len(r.priors)))
	for i := range max(max(len(r.fused), len(r.priors)), 1) {
		a, p, g, shape := r.armAt(i)
		rep, err := eval.Run(cmd.Context(), r.svc, r.options(r.flags.noImport || i > 0, a, p, g, shape))
		if err != nil {
			if gate, refused := errors.AsType[*service.SecretsError](err); refused {
				// The import's gate: where and what kind, never a value.
				noteSecrets(cmd.ErrOrStderr(), gate)
			}
			return armError(a, p, err)
		}
		reps = append(reps, rep)
		if err := r.writeFiles(rep, armName(a, p)); err != nil {
			return err
		}
	}
	if len(reps) == 1 {
		printJSON(reps[0])
	} else {
		printJSON(reps)
	}
	return nil
}

// armAt is the i-th arm asked: a fusion or a prior with its gate — a shape
// made for a fusion of that kind — or, with no list, the product's arm under
// the one gate there is.
func (r *evalRun) armAt(i int) (*eval.Fusion, *eval.Prior, *eval.Gate, *eval.Shape) {
	var a *eval.Fusion
	var p *eval.Prior
	var g *eval.Gate
	var shape *eval.Shape
	switch {
	case len(r.fused) > 0:
		a, g = &r.fused[i], r.gates[i]
		if eval.IsShape(a.Fusion) {
			shape = eval.NewShape(a.Fusion)
		}
	case len(r.priors) > 0:
		p, g = r.priors[i], r.gates[i]
	default:
		if len(r.gates) > 0 {
			g = r.gates[0]
		}
	}
	return a, p, g, shape
}

// armError names the arm a failed run was asking.
func armError(a *eval.Fusion, p *eval.Prior, err error) error {
	switch {
	case a != nil:
		return fmt.Errorf("eval run --arm %s: %w", a, err)
	case p != nil:
		return fmt.Errorf("eval run --prior %s: %w", p, err)
	}
	return fmt.Errorf("eval run: %w", err)
}

// armName is the arm's name in the JSON of a list: "" for the product's arm.
func armName(a *eval.Fusion, p *eval.Prior) string {
	switch {
	case a != nil:
		return a.String()
	case p != nil:
		return p.String()
	}
	return ""
}

// options is what `eval.Run` takes for one arm.
func (r *evalRun) options(noImport bool, a *eval.Fusion, p *eval.Prior, g *eval.Gate, shape *eval.Shape) *eval.Options {
	in := &r.flags
	return &eval.Options{
		Corpus: in.corpus, Questions: r.questions, Slug: r.slug, Mode: in.mode, Limit: in.limit, NoImport: noImport, Wrap: in.wrap,
		AllowSecrets: in.allowSecrets,
		Actor:        "cli:eval", Reranker: r.asked, Version: buildVersion(), Commit: buildCommit(), Configuration: r.recorded, Split: r.split, Gate: g, Arm: a,
		Prior: p, Baseline: r.base, ContextTokens: in.contextTokens, Literal: r.literal, Shape: shape,
		// The indexing step of `capsa import`: the chunks the import
		// left pending are embedded before a question is asked. The
		// word search waits for no vector: its note is not printed.
		IndexStep: func(ctx context.Context) (eval.IndexStep, error) {
			step, err := embedPending(ctx, r.svc, false)
			if step.Note != "" && in.mode == eval.ModeVector {
				fmt.Fprintln(os.Stderr, step.Note)
			}
			noteRefused(os.Stderr, step.IndexResult)
			return eval.IndexStep{Embedded: step.Embedded, Failed: step.Failed}, err
		},
	}
}

// writeFiles writes one arm's report under --out and its answers under
// --raw; a list's go to a directory of each arm's own name.
func (r *evalRun) writeFiles(rep *eval.Report, name string) error {
	if r.flags.out != "" {
		dir := r.flags.out
		if r.several {
			dir = filepath.Join(r.flags.out, name)
		}
		if _, err := eval.Write(dir, rep); err != nil {
			return fmt.Errorf("eval run: write the report: %w", err)
		}
	}
	if r.flags.raw != "" {
		path, err := r.rawPath(name)
		if err != nil {
			return err
		}
		if err := eval.WriteRaw(path, rep); err != nil {
			return fmt.Errorf("eval run: write the answers: %w", err)
		}
	}
	return nil
}

// rawPath is the file one arm's answers are written to: --raw, or under it a
// directory of each arm's own name, made here as -o's is.
func (r *evalRun) rawPath(name string) (string, error) {
	if !r.several {
		return r.flags.raw, nil
	}
	if err := os.MkdirAll(r.flags.raw, 0o750); err != nil {
		return "", fmt.Errorf("eval run: the answers' directory: %w", err)
	}
	return filepath.Join(r.flags.raw, name+".json"), nil
}

// parseBaseline reads what `--baseline` takes: nothing, or one of the two.
func parseBaseline(s string) (string, error) {
	b, err := eval.ParseBaseline(s)
	if err != nil {
		return "", fmt.Errorf("eval run: %w", err)
	}
	return b, nil
}

// parseArms reads what `--arm` takes: nothing, one fusion, or a list of them
// apart by commas. A list is asked in one process — a question's vector is
// made once, and the provider's query cache answers every arm after the
// first — so the import is the first arm's alone.
func parseArms(s string) ([]eval.Fusion, error) {
	if s == "" {
		return nil, nil
	}
	names := strings.Split(s, ",")
	arms := make([]eval.Fusion, 0, len(names))
	for _, name := range names {
		a, err := eval.ParseArm(strings.TrimSpace(name))
		if err != nil {
			return nil, fmt.Errorf("--arm: %w", err)
		}
		arms = append(arms, a)
	}
	return arms, nil
}

// parsePriors reads what `--prior` takes: nothing, one prior, or a list of
// them apart by commas — asked in one process, as `--arm`'s are.
func parsePriors(s string) ([]*eval.Prior, error) {
	priors, err := eval.ParsePriors(s)
	if err != nil {
		return nil, fmt.Errorf("--prior: %w", err)
	}
	return priors, nil
}

// loadGates reads --gate against the n arms `--arm` named: one file, or with
// a list as many as arms — apart by commas, aligned with them, an empty one
// naming none. The slice is n long, 1 with no arm.
func loadGates(gate string, n int) ([]*eval.Gate, error) {
	out := make([]*eval.Gate, max(n, 1))
	if gate == "" {
		return out, nil
	}
	parts := strings.Split(gate, ",")
	if n > 1 && len(parts) != n || n <= 1 && len(parts) > 1 {
		return nil, usagef("--gate takes one file, or with a list of arms as many as arms, apart by commas")
	}
	for i, part := range parts {
		g, err := loadGate(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("eval run: %w", err)
		}
		out[i] = g
	}
	return out, nil
}

// evalArmService opens the service of an arm over a configuration of the
// run's own: the word search is a server with no embeddings endpoint,
// `--rerank` names a model of the configured rerank endpoint or none. Every
// other setting is the process's, and none is changed in it. It mirrors
// c.wire step by step, which reads c.cfg itself.
func (c *cli) evalArmService(mode, rerank string) (*service.Service, error) {
	if c.svc != nil {
		return c.svc, nil
	}
	cfg := c.cfg
	if mode == eval.ModeFTS {
		cfg.EmbeddingsBaseURL = ""
	}
	switch rerank {
	case noRerank:
		cfg.RerankBaseURL = ""
	case "":
	default:
		cfg.RerankModel = rerank
	}
	ctx := context.Background()
	client, err := cfg.NewClient()
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	provider, err := cfg.NewProvider()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("embeddings configuration: %w", err)
	}
	repo, err := cfg.NewRepo(ctx, client)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("configuration: %w", err)
	}
	svc, err := cfg.NewService(repo, provider, c.logger)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("configuration: %w", err)
	}
	c.client, c.svc = client, svc
	return svc, nil
}

// recordedConfiguration is every setting in effect as `capsa config show`
// prints it: a secret as set or empty, the server's address with its
// password masked — what a run's JSON records of the configuration.
func recordedConfiguration(cfg *capsa.Config) map[string]string {
	shown := map[string]string{}
	for _, k := range configSettings {
		shown[k.name] = shownValue(k, cfg)
	}
	return shown
}

// buildCommit is the commit the binary was built from, as `go build` records
// it (vcs.revision): "" for a binary built without the record.
func buildCommit() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}
