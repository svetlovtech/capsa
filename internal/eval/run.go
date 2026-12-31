package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The modes a run can ask.
const (
	// ModeHybrid asks the search's default: both legs at once, fused by the
	// service's own reciprocal rank. It needs the embeddings endpoint the
	// way ModeVector does; without one the words answer.
	ModeHybrid = "hybrid"
	// ModeVector asks the search with the configured embeddings provider. A
	// provider that fails is the product's own fallback: the words answer.
	ModeVector = "vector"
	// ModeFTS asks the word search: the service as a server runs with no embeddings endpoint.
	ModeFTS = "fts"
)

// Schema is the version of a run's JSON. A field added is no new version; a
// field renamed, moved or given another meaning is.
const schema = 1

// LastFile is the report of the run that wrote last under a directory
// (`capsa eval run --out DIR`): what the next step reads.
const LastFile = "last.json"

// DefaultLimit is the hits a question asks for (`memory_search`, `limit: 50`).
const DefaultLimit = 50

// Arm is what a run asked and what answered.
type arm struct {
	// Mode is the mode asked: ModeVector or ModeFTS.
	Mode string `json:"mode"`
	// Fusion, with `--arm`, is the arm as it names itself (`rrf-60`, `w-06+cut-05`): the two legs were asked and fused (arms_fusion.go).
	Fusion string `json:"fusion,omitempty"`
	// Reranker is the model that ordered the answers, "" when none did.
	Reranker string `json:"reranker,omitempty"`
	Limit    int    `json:"limit"`
	// Prior, with `--prior`, is the prior as it names itself (`use-05`): each hit's score was re-ranked by it (arms_priors.go).
	Prior string `json:"prior,omitempty"`
	// Restricted is true when the run asked as a token of the bundle alone (`--restrict`).
	Restricted bool `json:"restricted,omitempty"`
	// Modes counts, over the questions, the mode each answer came in as the tool reports it.
	Modes map[string]int `json:"modes"`
	// Configuration is every setting the run was configured by, as `capsa
	// config show` prints it: a secret as set or empty, the server's address with its password masked.
	Configuration map[string]string `json:"configuration"`
}

// Binary is what ran: its version (`capsa version`) and the commit it was
// built from — "" without the record of it.
type binary struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// Corpus is what was measured. Files is how many markdown files the scan of
// the directory reads; Concepts and PendingChunks what the bundle holds
// after the import, the chunks without a vector of the configured model
// among them.
type corpus struct {
	Slug          string `json:"slug"`
	Files         int    `json:"files"`
	Concepts      int64  `json:"concepts"`
	PendingChunks int    `json:"pending_chunks"`
}

// Import is the import of a run: what it stored and how long it took, its
// indexing step included.
type Import struct {
	Ran bool `json:"ran"`
	// WallSeconds is the import's wall.
	WallSeconds float64 `json:"wall_s"`
	// Concepts is how many the directory holds.
	Concepts int `json:"concepts"`
	// Created, Updated and Unchanged are what the import did with them.
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	// PendingChunks is what the import left waiting for a vector.
	PendingChunks int `json:"pending_chunks"`
	// Embedded and Failed are what its indexing step did with them.
	Embedded int `json:"embedded"`
	Failed   int `json:"failed"`
}

// Figures are the metrics of a run.
type figures struct {
	R1                float64 `json:"R@1"`
	R3                float64 `json:"R@3"`
	R5                float64 `json:"R@5"`
	R10               float64 `json:"R@10"`
	MRR10             float64 `json:"MRR@10"`
	NegativesReturned int     `json:"negative_returned"`
}

// Report is the JSON of a run, schema 1: aggregates and ids — the rank of
// the gold file per question id, never a question, a path or a text. The
// answers are private material: WriteRaw writes them where asked.
type Report struct {
	Schema int       `json:"schema"`
	At     time.Time `json:"at"`
	Arm    arm       `json:"arm"`
	Binary binary    `json:"binary"`
	Corpus corpus    `json:"corpus"`
	Import Import    `json:"import"`
	// Answerable and Negative count the question set.
	Answerable int     `json:"answerable"`
	Negative   int     `json:"negative"`
	Metrics    figures `json:"metrics"`
	// ByCategory is R@5 for the question set's named answerable categories.
	ByCategory []categoryScore `json:"by_category"`
	Rank       map[string]int  `json:"rank"`
	// SearchP50Ms and SearchP95Ms are a search's wall through the service —
	// the provider's calls in it — by the nearest rank; SearchN how many.
	SearchP50Ms float64 `json:"search_p50_ms"`
	SearchP95Ms float64 `json:"search_p95_ms"`
	SearchN     int     `json:"search_n"`
	// Split is the figures over dev, over holdout and over the whole set
	// against a split file (--split): nil without one.
	Split *columns `json:"split,omitempty"`
	// Gate is the gate file the run was run under (--gate): its SHA-256,
	// read before the import, and the gate as it was then. nil without one.
	Gate *gateRecord `json:"gate,omitempty"`
	// Answer is what an answer holds, as a mean over the questions: the
	// hits and the bytes of their text (arms_fusion.go).
	Answer answer `json:"answer"`
	// Baseline is the run's when it is one of the two beside the product's
	// (--baseline, baselines.go): nil for the product's own arm.
	Baseline *BaselineFigures `json:"baseline,omitempty"`
	// Prior is what the prior did (arms_priors.go): nil without one.
	Prior *priorFigures `json:"prior,omitempty"`
	// NDCG10 is nDCG@10 over the whole set and over each column, for every
	// arm alike (arms_priors.go).
	NDCG10 *nDCGColumns `json:"ndcg10,omitempty"`
	// Shape is what an answer holds by folder — the share whose first five
	// hold two or more — and, under a shape arm, its counts (arms_shape.go).
	Shape *ShapeFigures `json:"shape,omitempty"`
	// Page is what the page arm did — the cuts, the folds, the lifts (arms_page.go): nil without one.
	Page *PageFigures `json:"page,omitempty"`
	// Passage is the figures by passage — the excerpt judged at run time — over the examples that
	// name one: nil when none does.
	Passage *PassageFigures `json:"passage,omitempty"`
	// Cases is the run over the reviewed set (Options.Cases): the counts and the ids of the cases
	// that regressed — nil for a run over a question file.
	Cases *casesFigures `json:"cases,omitempty"`
	// Categories is the category of every answerable question by id: what a comparison's paired counts
	// by category are read from. A name, never a question.
	Categories map[string]string `json:"categories,omitempty"`

	// raw is every answer — paths, private — for WriteRaw alone.
	raw map[string]Hits
	// bundleID is the id of Slug's bundle as it is stored: what Restrict makes
	// the asking token's restriction.
	bundleID string
}

// IndexStep is what an import's indexing step did.
type IndexStep struct {
	Embedded int
	Failed   int
}

// Options are what a run is asked.
type Options struct {
	// Corpus is the bundle's directory: imported under Slug, unless
	// NoImport asks for the bundle to be there already — then it is optional.
	Corpus    string
	Questions []Question
	Slug      string
	// Mode is the search asked for: ModeHybrid, ModeVector or ModeFTS. The service
	// decides which it is — it is built with a provider or without one.
	Mode string
	// Limit is the hits a question asks for (0: DefaultLimit).
	Limit int
	// NoImport reads the bundle as it is stored.
	NoImport bool
	// Restrict asks every search as a token made for the bundle alone is asked
	// over /mcp: the search's filter keeps Slug's bundle and no other — what
	// that bundle's agent sees while other bundles are stored beside it.
	Restrict bool
	// Wrap turns the directory's plain markdown into concepts, as `capsa import --wrap`.
	Wrap bool
	// AllowSecrets stores the corpus although a line of it looks like a
	// secret (CAPSA-W007): the import's gate stands here too (service.ErrSecrets).
	AllowSecrets bool
	// Actor names the run in the audit log (the import's row).
	Actor string
	// IndexStep is the indexing step of `capsa import` — the chunks the
	// import left pending, embedded — run after the import and timed in the
	// import's wall. nil: none, the word search's case.
	IndexStep func(ctx context.Context) (IndexStep, error)
	// Reranker names the model the run asked for, "" for none: the product's
	// own arm asks for it on every question, whatever the switch of the mode
	// says. arm.Reranker names it only when an answer came in its order.
	Reranker string
	// Version and Commit are the binary's.
	Version string
	Commit  string
	// Configuration is recorded as it is given.
	Configuration map[string]string
	// Split, when the run names one, is what the figures are read by: the
	// document carries a column over dev, one over holdout, beside the whole set's.
	Split *Split
	// Gate, when the run names one, is recorded in the document as read:
	// the file's SHA-256 and its gate, from before the import.
	Gate *Gate
	// Arm, when set, is a fusion of the two legs (arms_fusion.go): every
	// question is asked of the vectors and of the words and the fused order
	// answers. nil: the search Mode names.
	Arm *Fusion
	// BM25Max, with armFusionAbs, is where the query's BM25 bound is read
	// (arms_fusion.go); the arm is refused without it, before the import.
	BM25Max bM25Max
	// Baseline, when set, is one of the two beside the product's arm
	// (baselines.go): BaselineNone or BaselineFull. A baseline asks no
	// search, so Mode, Limit, arm and Reranker mean nothing to it.
	Baseline string
	// ContextTokens, with BaselineFull, is the context window the arm fills:
	// the answering model's own, named by whoever runs the arm.
	ContextTokens int
	// Prior, when set, is a prior without a model over the search's own answer
	// (arms_priors.go): every hit's score gets it and the order is made again.
	// nil: none.
	Prior *Prior
	// Literal, with the substring arm (armSubstring), is where the arm reads
	// the engine's literal matches from (arms_substr.go). nil: none.
	Literal Literal
	// Words, with an arm of the words (arms_words.go), is the store as the arm reads it, given ready: the dual index,
	// the terms' document frequency and the index's normaliser. nil: none — the arm is refused without it or WordsOf.
	Words Words
	// LongForms, with the arm of the acronyms (arms_acronym.go), is where the arm reads the long forms from: the
	// store's table, under the token's restriction. nil: none — the arm is refused without it.
	LongForms LongForms
	// WordsOf, with an arm of the words, is how the run reaches the store of every database its search asks — the
	// service's own selection —, bound to the run's token after the import wrote the corpus. nil: none.
	WordsOf WordsOf
	// Shape, with a shape arm (arms_shape.go), counts what the arm did; the
	// folder share is read for every arm with it or without. nil: none.
	Shape *Shape
	// Page, with a page arm (arms_page.go), counts what the arm did — made by the first question
	// when nil. nil: none.
	Page *Page
	// Cases, when set, is the reviewed set of a base, by its slug: the questions are the base's
	// stored cases, each asked in the mode it was kept in and judged by its target — the file, and
	// its section when it names one — in place of Questions, and each case's result is written
	// back after the arm. It goes with no question file, fusion, prior or baseline.
	Cases string
}

// ErrNoBundle is a bundle that `--no-import` asked for and the store does not hold.
var errNoBundle = errors.New("capsa eval: the bundle is not stored")

// ErrNoCases is a run over the reviewed set and a base that keeps no case.
var errNoCases = errors.New("capsa eval: the base keeps no case")

// ErrCasesWithQuestions: the reviewed set and a question file in one run.
var errCasesWithQuestions = errors.New("capsa eval: the reviewed set is asked in place of a question file")

// ErrCasesOwnArm: the reviewed set measures the product's own arm — no fusion, prior or baseline.
var errCasesOwnArm = errors.New("capsa eval: the reviewed set measures the product's own arm: it takes no arm, prior or baseline")

// CasesFigures is a run over the reviewed set: how many cases the base keeps, how many this run
// solved, did not solve and found with their target gone — the file or the section no longer in the
// base, apart from a regression — and the ids of the cases that regressed: solved at the run
// before and not at this one. Ids and counts alone: no question and no path.
type casesFigures struct {
	Bundle        string  `json:"bundle"`
	Cases         int     `json:"cases"`
	Solved        int     `json:"solved"`
	NotSolved     int     `json:"not_solved"`
	TargetMissing int     `json:"target_missing"`
	Regressed     []int64 `json:"regressed"`
}

// ErrRerankerOrderedNothing: a run named a reranker and no answer came in the
// order it made. Its figures are not a measurement of what the run asked for.
var errRerankerOrderedNothing = errors.New("capsa eval: the reranker ordered no answer")

// Run measures one arm through the product, in process: the corpus is
// imported (unless NoImport), every question is one search of the service —
// the call `memory_search` makes, with no bundle named and Limit hits — and
// the answers are scored. A search is logged like any agent's.
func Run(ctx context.Context, svc *service.Service, opts *Options) (*Report, error) {
	rep := newReport(opts)
	if err := refuseArm(opts); err != nil {
		return nil, err
	}
	if err := refuseCases(opts); err != nil {
		return nil, err
	}
	// The gate is recorded before anything is asked of the store.
	if opts.Gate != nil {
		rep.Gate = opts.Gate.record()
	}
	// No memory returns here: nothing of the corpus is its to read.
	if opts.Baseline == BaselineNone {
		return runBaseline(ctx, svc, opts, rep)
	}
	if err := scanCorpus(opts, rep); err != nil {
		return nil, err
	}
	if err := importCorpus(ctx, svc, opts, rep); err != nil {
		return nil, err
	}
	// The full context reads the bundle the import stored — or the one that
	// was there — and asks no search.
	if opts.Baseline != "" {
		return runBaseline(ctx, svc, opts, rep)
	}
	return runArm(ctx, svc, opts, rep)
}

// newReport is the report before anything ran: the mode as the options name
// it, the hits asked (DefaultLimit for none), and the binary. The reranker is
// not named here: an answer that came in its order names it.
func newReport(opts *Options) *Report {
	rep := &Report{
		Schema: schema, At: time.Now().UTC(),
		Arm:    arm{Mode: opts.Mode, Limit: max(opts.Limit, 1), Modes: map[string]int{}, Configuration: opts.Configuration, Restricted: opts.Restrict},
		Binary: binary{Version: opts.Version, Commit: opts.Commit},
		Rank:   map[string]int{},
	}
	if opts.Limit == 0 {
		rep.Arm.Limit = DefaultLimit
	}
	if opts.Arm != nil {
		rep.Arm.Fusion = opts.Arm.String()
	}
	if opts.Prior != nil {
		rep.Arm.Prior = opts.Prior.String()
	}
	return rep
}

// refuseArm is the arm that cannot score, refused before the import costs
// anything: a fusion by an absolute bound with no bM25Max, the substring arm
// without the engine's literal lookup, a full-context arm with no window to fill.
func refuseArm(opts *Options) error {
	// An arm that cannot score is refused before the import costs anything.
	if opts.Arm != nil && opts.Arm.Fusion == armFusionAbs && opts.BM25Max == nil {
		return errNoBM25Max
	}
	// So is the substring arm without the engine's literal lookup.
	if opts.Arm != nil && IsSubstring(opts.Arm.Fusion) && opts.Literal == nil {
		return errNoLiteral
	}
	// So is the arm of the acronyms without the table.
	if opts.Arm != nil && IsAcronym(opts.Arm.Fusion) && opts.LongForms == nil {
		return errNoLongForms
	}
	// So is an arm of the words without the store's doors.
	if opts.Arm != nil && IsWordArm(opts.Arm.Fusion) && opts.Words == nil && opts.WordsOf == nil {
		return errNoWords
	}
	// So is a full-context arm with no window to fill.
	if opts.Baseline == BaselineFull && opts.ContextTokens < 1 {
		return errNoWindow
	}
	return nil
}

// refuseCases is a run over the reviewed set that would measure something else, refused before the
// import costs anything: beside a question file, a fusion, a prior or a baseline. The reviewed set
// measures the product's own arm, each case in the mode it was kept in.
func refuseCases(opts *Options) error {
	if opts.Cases == "" {
		return nil
	}
	switch {
	case len(opts.Questions) > 0:
		return errCasesWithQuestions
	case opts.Arm != nil || opts.Prior != nil || opts.Baseline != "":
		return errCasesOwnArm
	}
	return nil
}

// scanCorpus counts the directory's files into the report. With NoImport
// and no directory there is nothing to scan: Files stays 0.
func scanCorpus(opts *Options, rep *Report) error {
	rep.Corpus = corpus{Slug: opts.Slug}
	if opts.Corpus != "" || !opts.NoImport {
		b, err := okf.ScanBundle(opts.Corpus)
		if err != nil {
			return fmt.Errorf("the corpus: %w", err)
		}
		rep.Corpus.Files = len(b.Concepts) + len(b.NonConcepts)
	}
	return nil
}

// importCorpus imports the corpus unless NoImport reads the bundle as stored,
// then finds the bundle among the installation's. A bundle that is not
// stored is errNoBundle.
func importCorpus(ctx context.Context, svc *service.Service, opts *Options, rep *Report) error {
	if !opts.NoImport {
		if err := importAndIndex(ctx, svc, opts, rep); err != nil {
			return err
		}
	}
	bundles, err := svc.ListBundles(ctx)
	if err != nil {
		return fmt.Errorf("list bundles: %w", err)
	}
	i := slices.IndexFunc(bundles, func(b service.BundleInfo) bool { return b.Slug == opts.Slug })
	if i < 0 {
		return fmt.Errorf("%w: %s (import it: the same command without --no-import)", errNoBundle, opts.Slug)
	}
	rep.Corpus.Concepts, rep.Corpus.PendingChunks = bundles[i].Concepts, bundles[i].Pending
	rep.bundleID = bundles[i].ID
	return nil
}

// importAndIndex is the import of the corpus and its indexing step, in one
// wall. A failed import leaves what it wrote, as every import does.
func importAndIndex(ctx context.Context, svc *service.Service, opts *Options, rep *Report) error {
	start := time.Now()
	st, err := svc.ImportBundleWith(ctx, opts.Actor, opts.Corpus, opts.Slug,
		service.ImportOptions{Wrap: opts.Wrap, AllowSecrets: opts.AllowSecrets})
	if st != nil {
		rep.Import = Import{Ran: true, Concepts: st.Concepts, Created: st.Created, Updated: st.Updated,
			Unchanged: st.Unchanged, PendingChunks: st.Pending}
	}
	if err != nil {
		if errors.Is(err, service.ErrSecrets) {
			// The import's gate: nothing was written, so nothing stands and nothing is to finish.
			return fmt.Errorf("the corpus: %w", err)
		}
		return fmt.Errorf("%w — created %d, updated %d, unchanged %d of %d concepts; what it wrote stands, and the same run finishes it: an import is not atomic",
			err, rep.Import.Created, rep.Import.Updated, rep.Import.Unchanged, rep.Import.Concepts)
	}
	if opts.IndexStep != nil {
		step, err := opts.IndexStep(ctx)
		rep.Import.Embedded, rep.Import.Failed = step.Embedded, step.Failed
		if err != nil {
			return fmt.Errorf("the import's indexing step: %w", err)
		}
	}
	rep.Import.WallSeconds = round1(float64(time.Since(start)) / float64(time.Second))
	return nil
}

// runArm is the run that asks: a prior is fed first, every question is one
// search, and the answers are scored.
func runArm(ctx context.Context, svc *service.Service, opts *Options, rep *Report) (*Report, error) {
	// The process itself asks: every bundle, no token of the installation.
	tok := &store.Token{Name: opts.Actor}
	// With Restrict the token is the bundle's own: its restriction stands in the
	// filter of every leg asked, as it does for a token made with --bundles.
	if opts.Restrict {
		tok.BundleIDs = []string{rep.bundleID}
	}
	// The arms of the words read the databases this token's search asks: bound here, after the import.
	if err := bindWords(ctx, opts, tok); err != nil {
		return nil, err
	}
	// A prior is fed first: the dev half's answers, for its counter or its
	// clock. Use and age are refused without a split before the import costs.
	if opts.Prior != nil {
		if err := opts.Prior.prepare(ctx, svc, tok, opts); err != nil {
			return nil, err
		}
	}
	// A run over the reviewed set asks the base's cases in place of a question file: each in the
	// mode it was kept in, and a case whose target is gone from the base is not asked.
	var modes []string
	var missing []int64
	if opts.Cases != "" {
		var err error
		if modes, missing, err = reviewedQuestions(ctx, svc, opts, tok, rep); err != nil {
			return nil, err
		}
	}
	if opts.Cases != "" && len(opts.Questions) == 0 {
		// Every case of the base lost its target: nothing is asked, each is written target missing, and the
		// run answers the counts alone.
		return rep, recordCases(ctx, svc, opts, rep, tok, nil, missing)
	}
	a, err := askAll(ctx, svc, opts, rep, tok, modes)
	if err != nil {
		return nil, err
	}
	if err := rerankerOrdered(opts, rep); err != nil {
		return nil, err
	}
	s, err := score(opts.Questions, a.arm)
	if err != nil {
		return nil, err
	}
	rep.Categories = categoriesOf(opts.Questions)
	rep.record(s, a.arm, a.walls)
	rep.Answer = answer{Hits: mean(float64(a.hits), len(a.walls)), Bytes: mean(float64(a.bytes), len(a.walls))}
	rep.Shape = shapeFigures(a.arm, opts.Shape)
	if opts.Page != nil {
		rep.Page = opts.Page.figures()
	}
	rep.NDCG10 = ndcg10(opts.Questions, a.arm, opts.Split)
	if opts.Prior != nil {
		rep.Prior = opts.Prior.figures()
	}
	if opts.Split != nil {
		rep.Split, err = opts.Split.Columns(s.Ranks, rep.Metrics, "")
		if err != nil {
			return nil, err
		}
	}
	// The results are written once everything the run needed of the answers stood: a split that names no
	// case fails here and leaves the comparison as the run before wrote it.
	if opts.Cases != "" {
		if err := recordCases(ctx, svc, opts, rep, tok, s, missing); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

// rerankerOrdered refuses the run that named a reranker and had no answer in
// its order: the product falls back when the reranker fails, and a run where
// every answer did measured nothing it asked for. The line names the model
// and the modes' counts, never a question.
func rerankerOrdered(opts *Options, rep *Report) error {
	if opts.Reranker == "" || rep.Arm.Reranker != "" {
		return nil
	}
	modes := make([]string, 0, len(rep.Arm.Modes))
	for mode, n := range rep.Arm.Modes {
		modes = append(modes, fmt.Sprintf("%s %d", mode, n))
	}
	slices.Sort(modes)
	return fmt.Errorf("%w: %s; modes: %s", errRerankerOrderedNothing, opts.Reranker, strings.Join(modes, ", "))
}

// asked is what the questions' answers gave: each answer's paths and mode in
// the arm, the wall of each search, and the hits and the bytes of them all.
type asked struct {
	arm   map[string]Hits
	walls []float64
	hits  int
	bytes int
}

// askAll asks every question of the arm, each in the mode given for its place — a case's own, nil
// for a question file — a prior re-ranking each answer before it is kept, and keeps the walls of
// the searches.
func askAll(ctx context.Context, svc *service.Service, opts *Options, rep *Report, tok *store.Token, modes []string) (asked, error) {
	a := asked{arm: make(map[string]Hits, len(opts.Questions)), walls: make([]float64, 0, len(opts.Questions))}
	for i, q := range opts.Questions {
		start := time.Now()
		mode := opts.Mode
		if modes != nil {
			mode = modes[i]
		}
		res, err := askOne(ctx, svc, tok, &q, rep.Arm.Limit, opts, serviceMode(caseMode(mode)))
		a.walls = append(a.walls, float64(time.Since(start).Microseconds())/1e3)
		if err != nil {
			return a, hiddenQuestion(i, len(opts.Questions), q.Question, err)
		}
		if opts.Prior != nil {
			if err := opts.Prior.rerank(ctx, res.Hits); err != nil {
				return a, fmt.Errorf("question %d of %d: %w", i+1, len(opts.Questions), err)
			}
		}
		a.keep(res, &opts.Questions[i], rep)
	}
	return a, nil
}

// askOne is one question's search by the arm it is asked of: the substring's,
// the shape's, the page's, an arm of the words', or the search mode's own.
func askOne(ctx context.Context, svc *service.Service, tok *store.Token, q *Question, limit int, opts *Options, mode string) (*service.Result, error) {
	switch {
	case opts.Arm != nil && IsSubstring(opts.Arm.Fusion):
		return askSubstring(ctx, svc, tok, q.Question, limit, opts.Arm.Fusion, opts.Literal)
	case opts.Arm != nil && IsShape(opts.Arm.Fusion):
		return askShape(ctx, svc, tok, *q, limit, opts)
	case opts.Arm != nil && IsPage(opts.Arm.Fusion):
		return askPage(ctx, svc, tok, *q, limit, opts)
	case opts.Arm != nil && IsAcronym(opts.Arm.Fusion):
		return askAcronyms(ctx, svc, tok, q.Question, limit, mode, opts.LongForms)
	case opts.Arm != nil && opts.Arm.Fusion == ArmDualToken:
		return askDualToken(ctx, opts.Words, tok, q.Question, limit)
	case opts.Arm != nil && opts.Arm.Fusion == ArmPRFWords:
		return askPRFWords(ctx, svc, tok, opts.Words, q.Question, limit)
	default:
		return ask(ctx, svc, tok, q.Question, limit, opts.Arm, opts.BM25Max, opts.Reranker != "", mode)
	}
}

// caseMode is a run's mode as the service reads it: a question file's as the options name it; a
// case's as the log kept it — the mode the tool reported, without the reranker's suffix, which is
// the run's own to ask for.
func caseMode(mode string) string {
	return strings.SplitN(mode, "+", 2)[0]
}

// reviewedQuestions reads the base's cases into the options' questions and keeps apart the ones
// whose target is gone: a case is asked when its file — and its section, when it names one —
// stands in the base, as a judged example whose gold is its file and whose judgment is its
// section; a case whose target is gone is not asked, and is written target missing. It answers
// each question's mode — the one the case was kept in, as the log wrote it — and the ids of the
// cases not asked. The report's cases block is begun: the bundle, how many cases the base
// keeps and how many lost their target. A base that keeps no case is errNoCases; one whose every case
// lost its target answers no question, and its cases are written target missing.
func reviewedQuestions(ctx context.Context, svc *service.Service, opts *Options, tok *store.Token, rep *Report) (askedModes []string, missing []int64, err error) {
	cases, err := svc.EvalCases(ctx, tok, opts.Cases)
	if err != nil {
		return nil, nil, fmt.Errorf("the reviewed set: %w", err)
	}
	fig := &casesFigures{Bundle: opts.Cases, Cases: len(cases), Regressed: []int64{}}
	qs := make([]Question, 0, len(cases))
	askedModes, missing = make([]string, 0, len(cases)), []int64{}
	for i := range cases {
		c := &cases[i]
		err := svc.EvalTarget(ctx, tok, opts.Cases, c.Path, c.Section)
		switch {
		case err == nil:
		case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrSectionNotFound):
			missing = append(missing, c.ID)
			fig.TargetMissing++
			continue
		default:
			return nil, nil, fmt.Errorf("the target of case %d: %w", c.ID, err)
		}
		q := Question{ID: strconv.FormatInt(c.ID, 10), Question: c.Query, Gold: []string{opts.Cases + "/" + c.Path + ".md"}}
		if c.Section != "" {
			q.Passage = &judgment{Heading: c.Section}
		}
		qs = append(qs, q)
		askedModes = append(askedModes, c.Mode)
	}
	// A base that keeps no case is refused; one whose every case lost its target is asked nothing, and its
	// cases are written target missing as a run's own.
	if len(cases) == 0 {
		return nil, nil, fmt.Errorf("%w: %s keeps no case", errNoCases, opts.Cases)
	}
	opts.Questions = qs
	rep.Cases = fig
	return askedModes, missing, nil
}

// recordCases writes each case's result of the run and completes the report's cases block. A case
// is solved when its file is among the first five distinct files of the answer under its section —
// the judgment of the passage's scoring, the file's place alone when it names no section — and not
// solved when it is not; a case whose target is gone is target missing, and no regression. The
// service answers the ids of the cases that regressed — solved at the run before and not at this
// one — and they go in the block: no question and no path does. The run that asked nothing brings
// no result: only the cases not asked are written.
func recordCases(ctx context.Context, svc *service.Service, opts *Options, rep *Report, tok *store.Token, s *result, missing []int64) error {
	writes := make([]store.EvalCaseResultWrite, 0, len(opts.Questions)+len(missing))
	for _, q := range opts.Questions {
		id, err := strconv.ParseInt(q.ID, 10, 64)
		if err != nil {
			return fmt.Errorf("the case's id: %w", err)
		}
		place := s.Ranks[q.ID]
		if q.Passage != nil {
			want, err := goldFilesOf(q)
			if err != nil {
				return err
			}
			place = rep.raw[q.ID].passageRank(want)
		}
		result := store.EvalCaseNotSolved
		if place >= 1 && place <= 5 {
			result, rep.Cases.Solved = store.EvalCaseSolved, rep.Cases.Solved+1
		} else {
			rep.Cases.NotSolved++
		}
		writes = append(writes, store.EvalCaseResultWrite{ID: id, Result: result})
	}
	for _, id := range missing {
		writes = append(writes, store.EvalCaseResultWrite{ID: id, Result: store.EvalCaseTargetMissing})
	}
	regressed, err := svc.RecordEvalCases(ctx, tok, opts.Cases, writes, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("write the cases' results: %w", err)
	}
	rep.Cases.Regressed = append(rep.Cases.Regressed, regressed...)
	return nil
}

// hiddenQuestion is a question's error with the question hidden. A question
// is private material: an error quoting it is not shown.
func hiddenQuestion(i, n int, question string, err error) error {
	if question != "" && strings.Contains(err.Error(), question) {
		err = errors.New("the search failed")
	}
	return fmt.Errorf("question %d of %d: %w", i+1, n, err)
}

// corpusHits keeps each file's position even when a search spans several bundles.
func corpusHits(hits []service.Hit, slug string) Hits {
	out := Hits{Paths: make([]string, len(hits))}
	for i := range hits {
		h := &hits[i]
		out.Paths[i] = h.Path
		if h.Bundle != slug {
			if out.OtherBundles == nil {
				out.OtherBundles = make(map[int]string)
			}
			out.OtherBundles[i] = h.Bundle
		}
	}
	return out
}

// keep keeps one answer: its paths and its mode in the arm, its hits and its
// bytes in the sums, and the model of the first answer that came in a
// reranker's order: the arm names a reranker only when it ordered an answer.
// A question that names its passage has every hit judged — a flag, never a text.
func (a *asked) keep(res *service.Result, q *Question, rep *Report) {
	a.hits, a.bytes = a.hits+len(res.Hits), a.bytes+answerBytes(res.Hits)
	hits := corpusHits(res.Hits, rep.Corpus.Slug)
	hits.Mode = res.Mode
	hits.Passage = judge(q, res.Hits, hits)
	a.arm[q.ID] = hits
	rep.Arm.Modes[res.Mode]++
	if res.Reranker != "" {
		// An answer that fell back names none and takes nothing from an earlier one.
		rep.Arm.Reranker = res.Reranker
	}
}

// judge is the passage judgment of one answer, made at run time by text alone — no model is asked: a
// hit's flag is true when it is a gold file whose excerpt the question's judgment names: it stands
// under the heading, or its text contains the fact, letters' case and whitespace aside. A question
// that names no passage is answered nil: its hit list carries no flag and scores by its file alone.
func judge(q *Question, hits []service.Hit, kept Hits) []bool {
	if q.Passage.none() {
		return nil
	}
	want, err := goldFilesOf(*q)
	if err != nil {
		return nil
	}
	out := make([]bool, len(hits))
	for i := range hits {
		f := scoredFile{other: kept.OtherBundles[i], path: kept.Paths[i]}
		_, gold := want[f]
		out[i] = gold && q.Passage.right(hits[i].Heading, hits[i].Text)
	}
	return out
}

// right judges one excerpt: under the heading or holding the fact.
func (j *judgment) right(heading, text string) bool {
	return under(heading, j.Heading) || j.Fact != "" && strings.Contains(fold(text), fold(j.Fact))
}

// under: a breadcrumb is the heading or ends with it — a section's last name — case and whitespace aside.
func under(breadcrumb, heading string) bool {
	b, h := fold(breadcrumb), fold(heading)
	if h == "" {
		return false
	}
	if b == h {
		return true
	}
	_, last, found := strings.Cut(b, " > ")
	return found && last == h
}

// fold is a text as the judgment reads it: lower case, a run of whitespace one space, the ends trimmed.
func fold(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// runBaseline is a run of one of the two baselines (baselines.go): no
// question is asked. No memory returns before the import: it needs no corpus
// and no service (nil is taken). The full context comes after the import
// and reads the bundle once, through the service. No search, so no wall is measured.
func runBaseline(ctx context.Context, svc *service.Service, opts *Options, rep *Report) (*Report, error) {
	// No hits are asked for: the limit is none's.
	rep.Arm.Mode, rep.Arm.Limit = opts.Baseline, 0
	var window *Context
	paths := []string{}
	if opts.Baseline == BaselineFull {
		p, c, err := fullContext(ctx, svc, opts.Slug, opts.ContextTokens)
		if err != nil {
			return nil, err
		}
		paths, window = p, &c
		rep.Answer = answer{Hits: float64(c.Concepts), Bytes: float64(c.Bytes)}
	}
	arm := make(map[string]Hits, len(opts.Questions))
	for _, q := range opts.Questions {
		arm[q.ID] = Hits{Paths: paths, Mode: opts.Baseline}
		rep.Arm.Modes[opts.Baseline]++
	}
	s, err := score(opts.Questions, arm)
	if err != nil {
		return nil, err
	}
	rep.Categories = categoriesOf(opts.Questions)
	rep.record(s, arm, nil)
	rep.Baseline = baselineFigures(opts.Baseline, opts.Questions, window, paths)
	if opts.Split != nil {
		rep.Split, err = opts.Split.Columns(s.Ranks, rep.Metrics, "")
		if err != nil {
			return nil, err
		}
	}
	return rep, nil
}

// record puts a scored arm and the walls of its searches in the report:
// aggregates and ids, the arm's paths stay out of it.
func (r *Report) record(s *result, arm map[string]Hits, walls []float64) {
	r.raw = arm
	r.Answerable, r.Negative = s.Answerable, s.Negative
	r.Metrics = figures{R1: s.R1, R3: s.R3, R5: s.R5, R10: s.R10, MRR10: s.MRR10, NegativesReturned: s.NegativesReturned}
	r.ByCategory, r.Rank, r.Passage = s.ByCategory, s.Ranks, s.Passage
	r.SearchP50Ms, r.SearchP95Ms = round1(percentile(walls, 50)), round1(percentile(walls, 95))
	r.SearchN = len(walls)
}

// percentile is the nearest-rank one: of the samples sorted, the first at or
// past the share asked (ceil(p·n), 1-based). Nothing is interpolated. Zero
// samples: 0.
func percentile(samples []float64, p float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

// round1 is a figure to one decimal: a wall in milliseconds has no more.
func round1(x float64) float64 { return math.Round(x*10) / 10 }

// Slug is the bundle a run imports under when none is named: `eval-` and the
// directory's name, lower case, a run of what a slug cannot hold one dash.
func Slug(dir string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(filepath.Base(dir)) {
		switch {
		case unicode.IsDigit(r), r >= 'a' && r <= 'z', r == '-', r == '_':
			out.WriteRune(r)
		default:
			out.WriteByte('-')
		}
	}
	name := strings.Join(strings.FieldsFunc(out.String(), func(r rune) bool { return r == '-' }), "-")
	return ("eval-" + name)[:min(len("eval-")+len(name), 100)]
}

// Write writes the report under dir as `<UTC time>-<mode>.json` and as
// last.json, replaced through a file of its own directory renamed over it,
// so a reader never sees half a document.
func Write(dir string, rep *Report) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("the output directory: %w", err)
	}
	path := filepath.Join(dir, rep.At.Format("20060102T150405Z")+"-"+rep.Arm.Mode+".json")
	if err := writeJSON(path, rep, 0o644); err != nil {
		return "", err
	}
	if err := writeJSON(filepath.Join(dir, LastFile), rep, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// WriteRaw writes the answers of a run — the paths of every one, private
// material — in the runner's shape to path, readable by its owner alone.
func WriteRaw(path string, rep *Report) error {
	return writeJSON(path, map[string]map[string]Hits{"raw": rep.raw}, 0o600)
}

// writeJSON writes v to path through a temporary file of the same directory,
// renamed over it: a reader sees the whole document or the one before.
func writeJSON(path string, v any, mode os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a renamed file is gone; a failed one goes
	if _, err = f.Write(append(raw, '\n')); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}
