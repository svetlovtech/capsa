package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/eval"
	"github.com/svetlovtech/capsa/internal/service"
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
	f.StringVar(&split, "split", "", "the dev/holdout split of the question set (docs/eval/splits/<set>.json): the figures over dev, over holdout and over the whole set")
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
			switch {
			case g != nil && cmd.Flags().Changed("max-drop-r5"):
				// The threshold is written in one place: the file, before
				// the run, or the command line.
				return usagef("--gate carries its threshold: --max-drop-r5 is not given with it")
			case g != nil && split == "":
				return usagef("--gate judges the holdout's column: name the split with --split")
			}
			before := args[0]
			// AFTER defaults to the last run under BEFORE's directory.
			after := filepath.Join(filepath.Dir(before), eval.LastFile)
			if len(args) == 2 {
				after = args[1]
			}
			a, err := eval.LoadScored(before)
			if err != nil {
				return fmt.Errorf("eval compare: %w", err)
			}
			b, err := eval.LoadScored(after)
			if err != nil {
				return fmt.Errorf("eval compare: %w", err)
			}
			cmp, err := eval.Compare(a, b, filepath.Base(before), filepath.Base(after))
			if err != nil {
				return fmt.Errorf("eval compare: %w", err)
			}
			cmp.Gate(maxDrop)
			sp, err := loadSplit(split)
			if err != nil {
				return fmt.Errorf("eval compare: %w", err)
			}
			if sp != nil {
				// The gate is on the holdout: the exit code is its verdict.
				if err := cmp.OnHoldout(sp, a, b, maxDrop); err != nil {
					return fmt.Errorf("eval compare: %w", err)
				}
			}
			if g != nil {
				// The gate file's threshold, on its metric, over the holdout.
				if err := cmp.Judge(g, sp, b); err != nil {
					return fmt.Errorf("eval compare: %w", err)
				}
			}
			if asJSON {
				printJSON(cmp)
			} else if _, err := fmt.Fprint(os.Stdout, cmp.Text()); err != nil {
				return fmt.Errorf("eval compare: write the comparison: %w", err)
			}
			if cmp.Holdout != nil && cmp.Holdout.Regression || cmp.Holdout == nil && cmp.Regression {
				return fmt.Errorf("eval compare: %s", strings.TrimSuffix(cmp.Verdict(), "\n"))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&asJSON, "json", false, "the comparison as one JSON document")
	f.Float64Var(&maxDrop, "max-drop-r5", eval.DefaultMaxDrop, "the most a run may drop, in questions (0: a gate on one import); not with --gate")
	f.StringVar(&split, "split", "", "the dev/holdout split of the question set (docs/eval/splits/<set>.json): the gate is on the holdout's questions")
	f.StringVar(&gate, "gate", "", "the gate file the after document was run under (docs/eval/capsa-eval.md, \"The gate is written before the run\"): its metric and threshold on the holdout are the exit code")
	return cmd
}

// newEvalRunCmd is `capsa eval run`: a corpus is imported under --slug and a
// question set is asked of the service's search — the call `memory_search`
// makes, in process: no server, no token — and the answers are scored by the
// definitions of docs/eval/recompute_agentops.py. The arm's knobs are the
// server's own settings: the command sets none, and its JSON records the
// configuration it ran under (secrets masked).
func newEvalRunCmd(c *cli) *cobra.Command {
	var corpus, questions, slug, mode, rerank, out, raw, split, gate, arm string
	var limit int
	var noImport bool
	mode, wrap, limit := eval.ModeVector, true, eval.DefaultLimit
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Ask a question set of the search and score the answers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// With --no-import a bundle that is stored is asked: --corpus is
			// optional there and --slug names it — without a directory there
			// is no default name.
			switch {
			case questions == "" || corpus == "" && (!noImport || slug == ""):
				return usagef("eval run needs --corpus and --questions; with --no-import, --questions and --slug ask a bundle that is stored already")
			case mode != eval.ModeVector && mode != eval.ModeFTS:
				return usagef("--mode is %s or %s", eval.ModeVector, eval.ModeFTS)
			case limit < 1 || limit > 50:
				return usagef("--limit is 1 to 50")
			}
			var fused *eval.Fusion
			if arm != "" {
				parsed, err := eval.ParseArm(arm)
				if err != nil {
					return usagef("%s", strings.TrimPrefix(err.Error(), "capsa eval: "))
				}
				// The legs are asked of a service with a provider, as
				// the vector arm's is, and no reranker orders them:
				// the fusion is without a model.
				if mode != eval.ModeVector {
					return usagef("--arm asks the vectors and the words: it goes with --mode %s", eval.ModeVector)
				}
				if rerank != "" && rerank != noRerank {
					return usagef("--arm fuses the two legs as the search ranked them: it takes no --rerank model")
				}
				fused = &parsed
			}
			if rerank != "" && rerank != noRerank && c.cfg.RerankBaseURL == "" {
				return errors.New("eval run: --rerank names a model of the rerank endpoint, and CAPSA_RERANK_BASE_URL is empty")
			}
			if mode == eval.ModeVector && c.cfg.EmbeddingsBaseURL == "" {
				return fmt.Errorf("eval run: a vector arm needs an embeddings endpoint (CAPSA_EMBEDDINGS_BASE_URL); --mode %s measures the word search", eval.ModeFTS)
			}
			set, err := eval.LoadQuestions(questions)
			if err != nil {
				return fmt.Errorf("eval run: %w", err)
			}
			if slug == "" {
				slug = eval.Slug(corpus)
			}
			sp, err := loadSplit(split)
			if err != nil {
				return fmt.Errorf("eval run: %w", err)
			}
			g, err := loadGate(gate)
			if err != nil {
				return fmt.Errorf("eval run: %w", err)
			}
			if g != nil && sp != nil && g.Set != sp.Set {
				return usagef("--gate is written for the set %s and --split is %s's", g.Set, sp.Set)
			}
			recorded := recordedConfiguration(&c.cfg)
			svc, err := c.evalArmService(mode, rerank)
			if err != nil {
				return err
			}
			// The model is recorded as it was asked; the service gets it as
			// given, and a search's answer names it in the service's own word.
			asked := rerank
			if asked == noRerank || fused != nil {
				asked = ""
			}
			rep, err := eval.Run(cmd.Context(), svc, &eval.Options{
				Corpus: corpus, Questions: set, Slug: slug, Mode: mode, Limit: limit, NoImport: noImport, Wrap: wrap,
				Actor: "cli:eval", Reranker: asked, Version: version, Commit: buildCommit(), Configuration: recorded, Split: sp, Gate: g, Arm: fused,
				// The indexing step of `capsa import`: the chunks the import
				// left pending are embedded before a question is asked. The
				// word search waits for no vector: its note is not printed.
				IndexStep: func(ctx context.Context) (eval.IndexStep, error) {
					step, err := embedPending(ctx, svc, false)
					if step.Note != "" && mode == eval.ModeVector {
						fmt.Fprintln(os.Stderr, step.Note)
					}
					noteRefused(os.Stderr, step.IndexResult)
					return eval.IndexStep{Embedded: step.Embedded, Failed: step.Failed}, err
				},
			})
			if err != nil {
				return fmt.Errorf("eval run: %w", err)
			}
			if out != "" {
				if _, err := eval.Write(out, rep); err != nil {
					return fmt.Errorf("eval run: write the report: %w", err)
				}
			}
			if raw != "" {
				if err := eval.WriteRaw(raw, rep); err != nil {
					return fmt.Errorf("eval run: write the answers: %w", err)
				}
			}
			printJSON(rep)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&corpus, "corpus", "", "the bundle's directory, imported under --slug (optional with --no-import: --slug names what is stored)")
	f.StringVar(&questions, "questions", "", "the question set: a JSON list of {id, question, category, gold}")
	f.StringVar(&slug, "slug", "", "the bundle the corpus is imported under (default eval-<the directory's name>; required with --no-import and no --corpus)")
	f.StringVarP(&mode, "mode", "m", eval.ModeVector, "the search asked: "+eval.ModeVector+" (the configured embeddings model) or "+eval.ModeFTS+" (the words, no endpoint)")
	f.StringVar(&rerank, "rerank", "", "the reranker's model, on CAPSA_RERANK_BASE_URL; "+noRerank+" for none (default: as configured)")
	f.IntVarP(&limit, "limit", "l", eval.DefaultLimit, "hits a question asks for, 1 to 50")
	f.StringVarP(&out, "out", "o", "", "write <UTC time>-<mode>.json and last.json under this directory")
	f.BoolVar(&noImport, "no-import", false, "the bundle is stored already: ask the questions, import nothing")
	f.StringVar(&split, "split", "", "the dev/holdout split of the question set (docs/eval/splits/<set>.json): the figures over dev, over holdout and over the whole set")
	f.StringVar(&arm, "arm", "", "a fusion of the two legs, no model in it: "+strings.Join(eval.Arms, "|")+", each with +"+eval.Cut05+" (docs/eval/arms_fusion.md); the vectors and the words are both asked")
	f.StringVar(&gate, "gate", "", "the gate file the run is judged by (docs/eval/capsa-eval.md, \"The gate is written before the run\"): its SHA-256 is recorded in the run's JSON")
	f.BoolVarP(&wrap, "wrap", "w", true, "the directory's plain markdown becomes concepts, as an import's --wrap does")
	f.StringVar(&raw, "raw", "", "also write the answers (the paths: private) in the runner's shape to this file, 0600")
	return cmd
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
