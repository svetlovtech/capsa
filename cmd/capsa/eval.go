package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/eval"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// noRerank is `--rerank`'s word for no reranker, whatever CAPSA_RERANK_BASE_URL says.
const noRerank = "none"

func newEvalCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Measure retrieval through the product",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newEvalRunCmd(c), newEvalScoreCmd(c), newEvalCompareCmd(c), newEvalReplayCmd(), newEvalSessionCmd(c))
	return cmd
}

// newEvalScoreCmd is `capsa eval score`: no server, no token.
func newEvalScoreCmd(_ *cli) *cobra.Command {
	var questions, out, split string
	cmd := &cobra.Command{
		Use:   "score HITS.json",
		Short: "Score a kept answer over a question set",
		Args:  cobra.ExactArgs(1),
		// Files alone: no configuration is read.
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
	f.StringVar(&questions, "questions", "", "the question set: a JSON list of {id, question, category, gold[, passage: {heading, fact}]}")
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

// newEvalCompareCmd is `capsa eval compare`: AFTER defaults to the last run
// under BEFORE's directory. With --gate FILE the gate is the file's, and an
// after document run under another content of the file is refused.
func newEvalCompareCmd(_ *cli) *cobra.Command {
	var asJSON bool
	var maxDrop float64
	var split, gate string
	cmd := &cobra.Command{
		Use:   "compare BEFORE.json [AFTER.json] [--split FILE.json] [--gate FILE.json]",
		Short: "One scored document against another, with a gate",
		Args:  cobra.RangeArgs(1, 2),
		// Files alone: no configuration is read.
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

func compareUsage(g *eval.Gate, cmd *cobra.Command, split string) error {
	switch {
	case g != nil && cmd.Flags().Changed("max-drop-r5"):
		// The threshold is written in one place: the file or the flag.
		return usagef("--gate carries its threshold: --max-drop-r5 is not given with it")
	case g != nil && split == "":
		return usagef("--gate judges the holdout's column: name the split with --split")
	}
	return nil
}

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

// judge: the gate on the holdout's questions, and the gate file's.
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

// regressed is the exit code: on the holdout when there is one, else the whole set.
func regressed(cmp *eval.Comparison) bool {
	return cmp.Holdout != nil && cmp.Holdout.Regression || cmp.Holdout == nil && cmp.Regression
}

// newEvalReplayCmd is `capsa eval replay`: the documents kept under directories, compared two by
// two where they scored the same questions, with the four figures beside the paired counts. Files
// alone, as compare: no configuration is read and no search is asked.
func newEvalReplayCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "replay DIR|FILE...",
		Short: "Every pair of kept documents over the same questions, with the four figures",
		// Not MinimumNArgs: its error is not known as a usage error by main.
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usagef("eval replay needs a directory or a file")
			}
			return nil
		},
		// Files alone: no configuration is read.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			docs, err := replayDocuments(args)
			if err != nil {
				return fmt.Errorf("eval replay: %w", err)
			}
			rows, err := eval.Replay(docs)
			if err != nil {
				return fmt.Errorf("eval replay: %w", err)
			}
			if asJSON {
				printJSON(rows)
				return nil
			}
			if _, err := fmt.Fprint(cmd.OutOrStdout(), eval.ReplayText(rows)); err != nil {
				return fmt.Errorf("eval replay: write the rows: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "the rows as one JSON document")
	return cmd
}

// replayDocuments is every document the arguments name: a file as it is; under a directory, its
// last.json and those of its immediate subdirectories, the directory's own first. A directory
// without one is passed over, and a file named twice is read once.
func replayDocuments(args []string) ([]eval.ReplayDocument, error) {
	var out []eval.ReplayDocument
	seen := make(map[string]bool)
	add := func(path string) error {
		path = filepath.Clean(path)
		if seen[path] {
			return nil
		}
		doc, err := eval.LoadScored(path)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.ToSlash(path), err)
		}
		seen[path] = true
		out = append(out, eval.ReplayDocument{Name: filepath.ToSlash(path), Doc: doc})
		return nil
	}
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.ToSlash(arg), err)
		}
		if !info.IsDir() {
			if err := add(arg); err != nil {
				return nil, err
			}
			continue
		}
		var paths []string
		if _, err := os.Stat(filepath.Join(arg, eval.LastFile)); err == nil {
			paths = append(paths, filepath.Join(arg, eval.LastFile))
		}
		entries, err := os.ReadDir(arg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.ToSlash(arg), err)
		}
		for _, e := range entries {
			if e.IsDir() {
				if p := filepath.Join(arg, e.Name(), eval.LastFile); fileExists(p) {
					paths = append(paths, p)
				}
			}
		}
		for _, p := range paths {
			if err := add(p); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// fileExists says whether path is a file (not a directory).
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// newEvalRunCmd is `capsa eval run`: the questions are asked of the service's
// search in process, the call `memory_search` makes. The arm's knobs are the
// server's own settings: the command sets none.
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
	f.StringVar(&in.questions, "questions", "", "the question set: a JSON list of {id, question, category, gold[, passage: {heading, fact}]}")
	f.StringVar(&in.slug, "slug", "", "the bundle the corpus is imported under (default eval-<the directory's name>; required with --no-import and no --corpus)")
	f.StringVarP(&in.mode, "mode", "m", eval.ModeVector, "the search asked: "+eval.ModeVector+" (the configured embeddings model), "+eval.ModeHybrid+" (both, fused by reciprocal rank — the server's default) or "+eval.ModeFTS+" (the words, no endpoint)")
	f.StringVar(&in.rerank, "rerank", "", "the reranker's model, on CAPSA_RERANK_BASE_URL, asked for on every question whatever CAPSA_RERANK_VECTOR says; "+noRerank+" for none (default: as configured)")
	f.IntVarP(&in.limit, "limit", "l", eval.DefaultLimit, "hits a question asks for, 1 to 50")
	f.StringVarP(&in.out, "out", "o", "", "write <UTC time>-<mode>.json and last.json under this directory")
	f.BoolVar(&in.noImport, "no-import", false, "the bundle is stored already: ask the questions, import nothing")
	f.BoolVar(&in.restrict, "restrict", false, "ask every search as a token restricted to the bundle --slug names is asked over /mcp: what that bundle's agent sees while other bundles are stored beside it")
	f.StringVar(&in.split, "split", "", "the dev/holdout split of the question set (eval/splits/<set>.json): the figures over dev, over holdout and over the whole set")
	f.StringVar(&in.arm, "arm", "", "a second ranking over what the search returned, no model in it: "+strings.Join(slices.Concat(eval.Arms, eval.PPRArms, eval.SubstrArms, eval.ShapeArms, eval.PageArms, eval.WordArms, eval.AcronymArms), "|")+", the fusions each with +"+eval.Cut05+", or several apart by commas, asked in one process; the fusions ask the vectors and the words, the page's arms ride the mode's own answer")
	f.StringVar(&in.gate, "gate", "", "the gate file the run is judged by (a JSON file written before the run, as docs/benchmark.md, \"The gate\", says): its SHA-256 is recorded in the run's JSON; with a list of arms or of priors, as many files as of them, apart by commas")
	f.StringVar(&in.prior, "prior", "", "a second ranking over the door's own answer, no model in it: "+strings.Join(eval.Priors, "|")+", each with a dash and λ of the grid (00, 05, 10, 20), or several apart by commas; use and age are fed by the dev half of the questions")
	f.BoolVarP(&in.wrap, "wrap", "w", true, "the directory's plain markdown becomes concepts, as an import's --wrap does")
	f.BoolVar(&in.allowSecrets, "allow-secrets", false, "import the corpus although a line looks like a secret (CAPSA-W007); the run is refused before anything is written otherwise, as an import is")
	f.StringVar(&in.baseline, "baseline", "", "a baseline beside the product's arm, no search asked: "+strings.Join(eval.Baselines, "|")+" (docs/benchmark.md, \"What these figures are\")")
	f.IntVar(&in.contextTokens, "context-tokens", 0, "with --baseline "+eval.BaselineFull+": the answering model's context window, in tokens — the concepts are taken longest first until it is full")
	f.StringVar(&in.raw, "raw", "", "also write the answers (the paths: private) in the runner's shape to this file, 0600")
	f.StringVar(&in.cases, "cases", "", "the reviewed set of the base, by its slug: its stored cases are the questions, each asked in the mode it was kept in and judged by its file and section, in place of --questions; each case's result is written back and the regressed are listed; with no --corpus the bundle is asked as it stands")
	return cmd
}

type evalRunFlags struct {
	corpus, questions, slug, mode, rerank, out, raw, split, gate, arm, prior, baseline, cases string
	limit, contextTokens                                                                      int
	wrap, noImport, allowSecrets, restrict                                                    bool
}

// evalRun is one `eval run` in progress.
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
	// asked is the reranker the run named, "" for none: every question of the
	// product's own arm asks for it, and the run is refused when no answer came
	// in its order.
	asked string
	// recorded is the configuration the reports carry (secrets masked).
	recorded map[string]string
	// several: a list of arms or of priors, each written under a name of its own.
	several bool
	// literal reads the substring arm's matches; nil when no arm needs it.
	literal eval.Literal
	// words is how the arms of the words reach the store — the databases their search asks; nil when no arm needs it.
	words eval.WordsOf
	// longForms is how the arm of the acronyms reaches the table — the databases the search asks; nil when no arm needs it.
	longForms eval.LongForms
}

// evalRunPrepared refuses what the usage rules out before anything is read or
// opened. The client it answers is the caller's to close: nil when no arm needs it.
func (c *cli) evalRunPrepared(cmd *cobra.Command, in *evalRunFlags) (*evalRun, func(), error) {
	r := &evalRun{flags: *in, slug: in.slug}
	base, err := parseBaseline(in.baseline)
	if err != nil {
		return nil, nil, usagef("%s", strings.TrimPrefix(err.Error(), "capsa eval: "))
	}
	// A baseline asks no search: it takes no reranker and no fusion. No memory
	// needs no corpus; the full context is imported as any arm's bundle is.
	if err := in.checkFlags(base, cmd.Flags().Changed); err != nil {
		return nil, nil, err
	}
	if r.fused, r.priors, err = c.evalRunArms(in); err != nil {
		return nil, nil, err
	}
	r.base = base
	if r.flags.cases != "" && r.flags.corpus == "" {
		// The reviewed set names the base: with no directory the bundle is asked as it stands.
		r.flags.noImport = true
	}
	if err := r.readInputs(c); err != nil {
		return nil, nil, err
	}
	r.recorded = recordedConfiguration(&c.cfg)
	if err := r.openService(c); err != nil {
		return nil, nil, err
	}
	if r.words, err = c.wordsResolver(r.fused, r.svc); err != nil {
		return nil, nil, err
	}
	r.longForms = c.longFormsResolver(r.fused, r.svc)
	var closeLiteral func()
	if r.literal, closeLiteral, err = c.substringLiteral(cmd, r.fused, in.limit); err != nil {
		return nil, nil, err
	}
	// Every arm in this one process: a question's vector is made once, and the
	// import is the first arm's alone.
	r.several = len(r.fused) > 1 || len(r.priors) > 1
	return r, closeLiteral, nil
}

func (in *evalRunFlags) checkFlags(base string, changed func(string) bool) error {
	if err := in.checkCases(base, changed); err != nil {
		return err
	}
	if err := in.checkBaseline(base, changed); err != nil {
		return err
	}
	if err := in.checkInputs(base); err != nil {
		return err
	}
	return in.checkSearch()
}

// checkCases: the reviewed set is asked in place of a question file, each case in the mode it was
// kept in, and measures the product's own arm; it names the base, so --slug is not given with it.
func (in *evalRunFlags) checkCases(base string, changed func(string) bool) error {
	if in.cases == "" {
		return nil
	}
	switch {
	case in.questions != "":
		return usagef("--cases asks the reviewed set in place of --questions")
	case changed("mode"):
		return usagef("each case is asked in the mode it was kept in: --mode is not given with --cases")
	case in.arm != "" || in.prior != "" || base != "":
		return usagef("--cases measures the product's own arm: it takes no --arm, --prior or --baseline")
	case changed("slug"):
		return usagef("--cases names the base by its slug: --slug is not given with it")
	}
	return nil
}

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

// shapesSearch: --mode and --limit count only when given, not as defaults.
func (in *evalRunFlags) shapesSearch(changed func(string) bool) bool {
	return in.arm != "" || in.prior != "" || in.rerank != "" && in.rerank != noRerank || changed("mode") || changed("limit")
}

const evalRunNeedsCorpus = "eval run needs --corpus and --questions; with --no-import, --questions and --slug ask a bundle that is stored already; --cases asks a base's reviewed set, with --corpus or as it stands"

// checkInputs: without a directory there is no default name for the bundle — and the reviewed set
// names its base.
func (in *evalRunFlags) checkInputs(base string) error {
	switch {
	case in.questions == "" && in.cases == "":
		return usagef("%s", evalRunNeedsCorpus)
	case in.cases == "" && base != eval.BaselineNone && in.corpus == "" && (!in.noImport || in.slug == ""):
		return usagef("%s", evalRunNeedsCorpus)
	}
	return nil
}

func (in *evalRunFlags) checkSearch() error {
	switch {
	case in.mode != eval.ModeVector && in.mode != eval.ModeFTS && in.mode != eval.ModeHybrid:
		return usagef("--mode is %s, %s or %s", eval.ModeVector, eval.ModeHybrid, eval.ModeFTS)
	case in.limit < 1 || in.limit > 50:
		return usagef("--limit is 1 to 50")
	}
	return nil
}

// evalRunArms reads `--arm` and `--prior` and refuses what the usage rules out for them.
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

// checkArms: the fusion is without a model, so it takes no reranker; the PPR
// arms over the words alone need no provider.
func (in *evalRunFlags) checkArms(fused []eval.Fusion) error {
	if len(fused) == 0 {
		return nil
	}
	if in.mode != eval.ModeVector && !wordsOnlyArms(fused) {
		return usagef("--arm asks the vectors and the words: it goes with --mode %s (or --mode %s for an arm over the words alone: %s, %s, the substring arms and the page's but %s)", eval.ModeVector, eval.ModeFTS, strings.Join(eval.PPRArms[1:], "|"), eval.ArmAll, eval.ArmBigram025)
	}
	if in.rerank != "" && in.rerank != noRerank {
		return usagef("--arm fuses the two legs as the search ranked them: it takes no --rerank model")
	}
	return nil
}

// wordsOnlyArms says whether every arm of a list asks the words alone — the search as the run's mode
// names it, no embeddings endpoint — each arm asked apart: an arm of a word family stands beside
// another's and beside a page arm that rides the mode. The bigram and a fusion ask the two legs.
func wordsOnlyArms(fused []eval.Fusion) bool {
	return len(fused) > 0 && !slices.ContainsFunc(fused, func(a eval.Fusion) bool {
		one := []eval.Fusion{a}
		return !eval.PPRWordsOnly(one) && !eval.SubstringWordsOnly(one) && !eval.ShapeWordsOnly(one) && !eval.PageArmsRideTheMode(one) &&
			!eval.WordArmsWordsOnly(one) && !eval.IsAcronym(a.Fusion)
	})
}

func (c *cli) checkRerankEndpoint(in *evalRunFlags) error {
	if in.rerank != "" && in.rerank != noRerank && c.cfg.RerankBaseURL == "" {
		return errors.New("eval run: --rerank names a model of the rerank endpoint, and CAPSA_RERANK_BASE_URL is empty")
	}
	return nil
}

// checkPriors: a prior fed by the dev half needs the split, said before the import costs anything.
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

// readInputs: the gate files are read first, as many as a list of arms names.
func (r *evalRun) readInputs(c *cli) error {
	var err error
	if r.gates, err = loadGates(r.flags.gate, max(len(r.fused), len(r.priors))); err != nil {
		return err
	}
	if err := c.checkEmbeddingsEndpoint(&r.flags, r.base); err != nil {
		return err
	}
	if r.flags.cases == "" {
		if r.questions, err = eval.LoadQuestions(r.flags.questions); err != nil {
			return fmt.Errorf("eval run: %w", err)
		}
	}
	switch {
	case r.flags.cases != "":
		r.slug = r.flags.cases
	case r.slug == "" && r.base != eval.BaselineNone:
		r.slug = eval.Slug(r.flags.corpus)
	}
	if r.split, err = loadSplit(r.flags.split); err != nil {
		return fmt.Errorf("eval run: %w", err)
	}
	return checkGateSets(r.gates, r.split)
}

// A reviewed set asks each case in the mode it was kept in: the words answer a word case with no
// embeddings endpoint, so the endpoint is asked of a vector arm alone.
func (c *cli) checkEmbeddingsEndpoint(in *evalRunFlags, base string) error {
	if in.cases == "" && base == "" && in.mode == eval.ModeVector && c.cfg.EmbeddingsBaseURL == "" {
		return fmt.Errorf("eval run: a vector arm needs an embeddings endpoint (CAPSA_EMBEDDINGS_BASE_URL); --mode %s measures the word search", eval.ModeFTS)
	}
	return nil
}

func checkGateSets(gates []*eval.Gate, sp *eval.Split) error {
	for _, g := range gates {
		if g != nil && sp != nil && g.Set != sp.Set {
			return usagef("--gate is written for the set %s and --split is %s's", g.Set, sp.Set)
		}
	}
	return nil
}

// openService opens the service the questions are asked of. No memory opens
// nothing: a nil service is the run's to take.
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

// substringLiteral opens the store the substring arm reads through; the index
// is built here, never by a start. The answered function closes the store.
func (c *cli) substringLiteral(cmd *cobra.Command, fused []eval.Fusion, limit int) (eval.Literal, func(), error) {
	if !slices.ContainsFunc(fused, func(a eval.Fusion) bool { return eval.IsSubstring(a.Fusion) }) {
		return nil, nil, nil
	}
	st, _, _, err := c.openStore(cmd.Context(), &c.cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("open the database: %w", err)
	}
	if err := st.EnsureSubstring(cmd.Context()); err != nil {
		_ = st.Close()
		return nil, nil, fmt.Errorf("the substring index: %w", err)
	}
	literal := func(ctx context.Context, needle string) ([]store.Hit, error) {
		// One more than the rare arm's bound, so it can tell a full answer.
		return st.SearchGrep(ctx, needle, &store.Filter{}, max(limit, eval.SubstrRare+1))
	}
	return literal, func() { _ = st.Close() }, nil
}

// wordsResolver is how the arms of the words reach the store: the databases their search asks — the service's own
// selection, walked after the import wrote the corpus, a base's database of its own among them — never a store the
// command opens by the configuration alone, which is the home's: an import that writes a base into a database of its
// own leaves the home without a chunk of the corpus. nil when no arm needs it. An arm of the words is refused here,
// where the normalisation is off: the store refuses it after, and the import would have written the corpus.
func (c *cli) wordsResolver(fused []eval.Fusion, svc *service.Service) (eval.WordsOf, error) {
	if !slices.ContainsFunc(fused, func(a eval.Fusion) bool { return eval.IsWordArm(a.Fusion) }) {
		return nil, nil
	}
	if !c.cfg.FTSNorm {
		return nil, errors.New("an arm of the words asks the index the normaliser of the words makes: CAPSA_FTS_NORM is off")
	}
	return func(ctx context.Context, tok *store.Token, ask func(eval.Words) error) error {
		return svc.WalkSearchStores(ctx, tok, "eval", func(st store.Store) error {
			w, ok := st.(eval.Words)
			if !ok {
				return errors.New("the store has no door of the words")
			}
			return ask(w)
		})
	}, nil
}

// longFormsResolver is how the arm of the acronyms reaches the table: the service's own selection of databases, walked as the
// arms of the words walk it — a base's database of its own among them — and the long forms of every one made one. nil when
// no arm needs it.
func (c *cli) longFormsResolver(fused []eval.Fusion, svc *service.Service) eval.LongForms {
	if !slices.ContainsFunc(fused, func(a eval.Fusion) bool { return eval.IsAcronym(a.Fusion) }) {
		return nil
	}
	return func(ctx context.Context, bundleIDs, acronyms []string) (map[string][]string, error) {
		one := map[string][]string{}
		err := svc.WalkSearchStores(ctx, &store.Token{BundleIDs: bundleIDs}, "eval", func(st store.Store) error {
			forms, err := st.LongForms(ctx, bundleIDs, acronyms)
			if err != nil {
				return fmt.Errorf("the acronyms: %w", err)
			}
			mergeLongForms(one, forms)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("the databases of the search: %w", err)
		}
		return one, nil
	}
}

// mergeLongForms grows one table of the long forms by another's, a form at a time and once each: two databases
// may know one acronym by a first form both and by a second form one of them alone, and the second is kept.
func mergeLongForms(one, forms map[string][]string) {
	for a, l := range forms {
		for _, f := range l {
			if !slices.Contains(one[a], f) {
				one[a] = append(one[a], f)
			}
		}
	}
}

// write asks every arm in this one process; a list prints as a list.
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

// armAt is the i-th arm asked with its gate; with no list, the product's arm.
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

func (r *evalRun) options(noImport bool, a *eval.Fusion, p *eval.Prior, g *eval.Gate, shape *eval.Shape) *eval.Options {
	in := &r.flags
	return &eval.Options{
		Corpus: in.corpus, Questions: r.questions, Slug: r.slug, Mode: in.mode, Limit: in.limit, NoImport: noImport, Wrap: in.wrap,
		AllowSecrets: in.allowSecrets, Restrict: in.restrict,
		Actor: "cli:eval", Reranker: r.asked, Version: buildVersion(), Commit: buildCommit(), Configuration: r.recorded, Split: r.split, Gate: g, Arm: a,
		Prior: p, Baseline: r.base, ContextTokens: in.contextTokens, Literal: r.literal, WordsOf: r.words, LongForms: r.longForms, Shape: shape, Cases: in.cases,
		// The chunks the import left pending are embedded before a question is asked;
		// the word search waits for no vector, so its note is not printed.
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

// writeFiles: a list's files go to a directory of each arm's own name.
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

func (r *evalRun) rawPath(name string) (string, error) {
	if !r.several {
		return r.flags.raw, nil
	}
	if err := os.MkdirAll(r.flags.raw, 0o750); err != nil {
		return "", fmt.Errorf("eval run: the answers' directory: %w", err)
	}
	return filepath.Join(r.flags.raw, name+".json"), nil
}

func parseBaseline(s string) (string, error) {
	b, err := eval.ParseBaseline(s)
	if err != nil {
		return "", fmt.Errorf("eval run: %w", err)
	}
	return b, nil
}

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

func parsePriors(s string) ([]*eval.Prior, error) {
	priors, err := eval.ParsePriors(s)
	if err != nil {
		return nil, fmt.Errorf("--prior: %w", err)
	}
	return priors, nil
}

// loadGates reads --gate against the n arms named: with a list, as many files
// as arms, aligned with them. The slice is n long, 1 with no arm.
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

// evalArmService opens the service of an arm over a copy of the configuration:
// no other setting of the process is changed. It mirrors c.wire step by step.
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
	st, _, _, err := c.openStore(ctx, &cfg)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	provider, err := cfg.NewProvider()
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("embeddings configuration: %w", err)
	}
	svc, err := cfg.NewService(st, provider, c.logger)
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("configuration: %w", err)
	}
	c.st, c.svc = st, svc
	return svc, nil
}

// recordedConfiguration is every setting as `capsa config show` prints it, a
// secret as set or empty: what a run's JSON records of the configuration.
func recordedConfiguration(cfg *capsa.Config) map[string]string {
	shown := map[string]string{}
	for _, k := range configSettings {
		shown[k.name] = shownValue(k, cfg)
	}
	return shown
}

// buildCommit is the commit `go build` recorded; "" without the record.
func buildCommit() string { return readBuildInfo().commit }
