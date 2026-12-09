package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/service"
)

// newImportCmd is `capsa import`: store an OKF bundle directory as a bundle.
// --exclude leaves what its patterns name out of the directory, as capsa
// reads it: never linted, never stored — and under --prune a stored concept
// of it goes, which is why the two together ask for --yes. A directory in
// which CAPSA-W007 finds a line that looks like a secret is refused before
// anything is written, unless --allow-secrets is given.
func newImportCmd(c *cli) *cobra.Command {
	var dir, slug string
	var exclude []string
	var prune, index, wrap, yes, allowSecrets bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Store an OKF bundle directory in the database",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// The flags are parsed by now: the prune rule is answered
			// before any configuration is read.
			if err := importPruneUsage(exclude, prune, yes); err != nil {
				return err
			}
			return cmd.Parent().PersistentPreRunE(cmd, nil)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("import needs --dir and --slug")
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			// One indented JSON document on stdout, whatever happened: the
			// import's stats and its indexing step in it. Diagnostics go to
			// stderr, so a script reads stdout as one answer.
			// An import is not atomic: a run that fails leaves what it wrote,
			// and its stats come back with the error — printed here, with the
			// error, as one document; the next run finishes the work.
			st, err := svc.ImportBundleWith(cmd.Context(), "cli", dir, slug,
				service.ImportOptions{Prune: prune, Wrap: wrap, Exclude: exclude, AllowSecrets: allowSecrets})
			if err != nil {
				if gate, refused := errors.AsType[*service.SecretsError](err); refused {
					noteSecrets(cmd.ErrOrStderr(), gate)
				}
				if st != nil {
					printJSON(importReport{ImportStats: *st, Error: err.Error()})
				}
				return fmt.Errorf("import: %w", err)
			}
			report := importReport{ImportStats: *st}
			// The sidecar's vectors go in before the indexing step, so that
			// the step and the worker embed only what is left. A run that
			// stops here leaves what it stored: the document says how far.
			if report.Vectors, err = svc.ImportVectors(cmd.Context(), slug, dir); err != nil {
				report.Error = err.Error()
				printJSON(report)
				return fmt.Errorf("import: %w", err)
			}
			if report.Vectors.Note != "" {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "vectors: %s\n", report.Vectors.Note)
			}
			if index {
				if report.IndexResult, report.Pending, err = embedAfterImport(cmd, svc, slug); err != nil {
					return fmt.Errorf("import: %w", err)
				}
			} else if report.Vectors.Taken > 0 {
				// What the import counted as pending is stored by now: the
				// count the document prints is the store's.
				report.Pending = pendingOf(cmd.Context(), svc, slug)
			}
			printJSON(report)
			noteLint(cmd.ErrOrStderr(), st.Lint)
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "bundle directory (OKF markdown tree)")
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().StringArrayVarP(&exclude, "exclude", "e", nil,
		"leave what the pattern names out of the directory (repeatable; a name at any depth, a directory with its tree)")
	cmd.Flags().BoolVarP(&prune, "prune", "p", false, "remove concepts of the bundle that the directory no longer holds")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "with --exclude and --prune: prune the concepts of the excluded paths too")
	cmd.Flags().BoolVarP(&index, "index", "i", true, "embed the chunks left pending after the import (the sidecar's vectors, .capsa/vectors.jsonl.gz, go in first)")
	cmd.Flags().BoolVarP(&wrap, "wrap", "w", false, "also import the plain markdown files (no OKF type) as concepts with synthesized frontmatter")
	cmd.Flags().BoolVar(&allowSecrets, "allow-secrets", false, "store the directory although a line looks like a secret (CAPSA-W007); the import refuses it otherwise, before anything is written")
	return cmd
}

// noteSecrets says what the import's gate found, one line each on stderr —
// the path, the line and the kind, never the value — before the error that
// names the ways out. A refused import prints no document: nothing was
// stored, so there are no stats.
func noteSecrets(w io.Writer, gate *service.SecretsError) {
	for _, f := range gate.Findings {
		_, _ = fmt.Fprintln(w, f)
	}
}

// importPruneUsage is the prune rule of --exclude: an excluded path is not in
// the directory as capsa reads it, so prune would delete its concepts — a
// mass operation over files a person may not have in mind, which --yes
// alone allows (AGENTS.md §5, rule 4).
func importPruneUsage(exclude []string, prune, yes bool) error {
	if len(exclude) > 0 && prune && !yes {
		return usagef("--exclude with --prune needs --yes: an excluded path is not in the directory as capsa reads it, " +
			"and prune would delete its concepts")
	}
	return nil
}

// noteLint says on stderr what the import's lint found, on one line: the
// counts by severity, the rules most of the findings come from, and that
// none of it blocked the import — a bundle that imports with thousands of
// warnings is not broken, and `capsa lint --dir` prints every finding.
// Only when there is a finding; a clean import prints nothing. Stdout
// stays the document.
func noteLint(w io.Writer, lint service.ImportLint) {
	if len(lint.TopRules) == 0 {
		return
	}
	rules := make([]string, len(lint.TopRules))
	for i, r := range lint.TopRules {
		rules[i] = r.ID + " × " + strconv.Itoa(r.Count)
	}
	_, _ = fmt.Fprintf(w, "lint: %d errors, %d warnings — they do not block the import; the five rules with the most: %s; "+
		"capsa lint --dir prints them all\n", lint.Errors, lint.Warnings, strings.Join(rules, ", "))
}

// importReport is what `capsa import` prints: the stats of the import and
// its indexing step, as one document (`embedded`, and `failed` when the
// provider refused chunks: they stay pending).
type importReport struct {
	service.ImportStats
	service.IndexResult
	// Vectors is what the import did with the directory's sidecar
	// (.capsa/vectors.jsonl.gz, written by `capsa export --vectors`): the
	// chunks whose vectors it took, kept, found stale or refused — or why it
	// took none (Skipped). Always in the document: a directory without a
	// sidecar says so.
	Vectors service.VectorsOutcome `json:"vectors"`
	// Error is set when the run stopped: what was stored stands, and the
	// stats say how far it came.
	Error string `json:"error,omitempty"`
}

// embedAfterImport is the indexing step of `capsa import`: it embeds the
// pending chunks in one pass, says on stderr what it could not, and returns
// the pass and how many chunks of the bundle still wait. A chunk the
// provider refused is no failure of the import — the bundle is stored, and
// the chunk waits for the worker — so it is said, and counted in `failed`.
func embedAfterImport(cmd *cobra.Command, svc *service.Service, slug string) (service.IndexResult, int, error) {
	step, err := embedPending(cmd.Context(), svc, false)
	if step.Note != "" {
		fmt.Fprintln(os.Stderr, step.Note)
	}
	noteRefused(os.Stderr, step.IndexResult)
	if err != nil {
		return step.IndexResult, -1, err
	}
	// What the import reported as pending is embedded by now, but for what
	// the provider refused: it still waits.
	return step.IndexResult, pendingOf(cmd.Context(), svc, slug), nil
}

// noteRefused names, for stderr, the chunks the provider refused alone: how
// many, and their concepts — identifiers, never a text. It is a fact, not a
// verdict on the provider: when the pass gave up, these are the ones it had
// tried alone before it did.
func noteRefused(w io.Writer, r service.IndexResult) {
	if r.Failed > 0 {
		_, _ = fmt.Fprintf(w, "%d chunk(s) the provider refused, each tried alone, stay pending, in %s\n", r.Failed, strings.Join(r.FailedPaths, ", "))
	}
}

// cursorKey is the field of an export's document with the cursor the next
// --since starts from.
const cursorKey = "cursor"

// exportSince writes what the change feed changed since a cursor into the
// directory of an earlier export.
func exportSince(cmd *cobra.Command, svc *service.Service, slug, dir string, from int64, yes, vectors bool) error {
	d, err := svc.ExportBundleSince(cmd.Context(), slug, dir, from, yes)
	if err != nil {
		if errors.Is(err, service.ErrDirNotEmpty) {
			return fmt.Errorf("export: %w; rerun with --yes to write into it", err)
		}
		return fmt.Errorf("export: %w", err)
	}
	doc, verr := exportVectors(cmd, svc, slug, dir, vectors)
	printJSON(map[string]any{"slug": slug, "since": d.Since, cursorKey: d.Cursor, "changed": d.Changed, "written": d.Written, "removed": d.Removed, "whole_bundle": d.Whole, "dir": dir,
		"vectors": doc})
	return verr
}

// exportVectorsDoc is the `vectors` of an export's document: how many
// vectors the sidecar carries, and its place when it was written.
type exportVectorsDoc struct {
	Written int    `json:"written"`
	File    string `json:"file,omitempty"`
}

// exportVectors writes the sidecar beside the files when the flag was
// given: whole — every concept's vectors of the configured identity, as the
// store holds them now, whatever an export with --since wrote. Without the
// flag, or with nothing indexed yet, no file is written and the document
// says no file. The command checked the provider before anything was
// written (exportVectorsUsage); a sidecar that cannot be written is an
// error, answered after the document — the files are written, and the
// document says they are.
func exportVectors(cmd *cobra.Command, svc *service.Service, slug, dir string, vectors bool) (exportVectorsDoc, error) {
	if !vectors {
		return exportVectorsDoc{}, nil
	}
	n, err := svc.ExportVectors(cmd.Context(), slug, dir)
	if err != nil {
		return exportVectorsDoc{}, fmt.Errorf("export: %w", err)
	}
	if n == 0 {
		return exportVectorsDoc{}, nil
	}
	return exportVectorsDoc{Written: n, File: service.VectorsFile}, nil
}

// exportVectorsUsage is the flag's rule: the sidecar carries the configured
// identity's vectors, so without an embeddings model it is a usage error,
// named as one — before any file is written.
func exportVectorsUsage(svc *service.Service, vectors bool) error {
	if vectors && !svc.HasEmbeddings() {
		return usagef("--vectors needs an embeddings model (CAPSA_EMBEDDINGS_BASE_URL and CAPSA_EMBEDDINGS_MODEL): the sidecar carries the configured identity's vectors")
	}
	return nil
}

// exportBundle writes a whole bundle into a directory. The head is read
// before the files: it is the cursor the next --since starts from, and
// nothing committed while the files are written is missed (service.FeedHead).
func exportBundle(cmd *cobra.Command, svc *service.Service, slug, dir string, yes, vectors bool) error {
	cursor, err := svc.FeedHead(cmd.Context())
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	n, err := svc.ExportBundle(cmd.Context(), slug, dir, yes)
	if err != nil {
		if errors.Is(err, service.ErrDirNotEmpty) {
			return fmt.Errorf("export: %w; rerun with --yes to write into it", err)
		}
		return fmt.Errorf("export: %w", err)
	}
	doc, verr := exportVectors(cmd, svc, slug, dir, vectors)
	printJSON(map[string]any{"slug": slug, "concepts": n, cursorKey: cursor, "dir": dir, "vectors": doc})
	return verr
}

// newExportCmd is `capsa export`: write a bundle back as an OKF directory.
// With --since CURSOR — the `cursor` of an earlier export — it writes only
// what the change feed changed since, into the directory of that export,
// and prints the cursor to continue from. With --vectors, beside the files,
// the sidecar .capsa/vectors.jsonl.gz: the vectors the configured identity
// made, which an import takes instead of embedding the bundle again — the
// files are as they were, byte for byte.
func newExportCmd(c *cli) *cobra.Command {
	var dir, slug, since string
	var yes, vectors bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a bundle back as an OKF directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("export needs --dir and --slug")
			}
			var from int64
			if since != "" {
				// A string flag on purpose: a value that is not a cursor is a
				// usage error of capsa's (exit 2), worded as one.
				n, err := strconv.ParseInt(since, 10, 64)
				if err != nil || n < 0 {
					return usagef("--since is a cursor: the non-negative integer an earlier export printed as \"cursor\"")
				}
				from = n
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			if err := exportVectorsUsage(svc, vectors); err != nil {
				return err
			}
			if since != "" {
				return exportSince(cmd, svc, slug, dir, from, yes, vectors)
			}
			return exportBundle(cmd, svc, slug, dir, yes, vectors)
		},
	}
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "output directory (empty, or not yet there, unless --yes)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "write into a directory that is not empty, replacing the files of the same name")
	cmd.Flags().StringVarP(&since, "since", "c", "", "cursor of an earlier export: write only what the change feed changed since, into that directory")
	cmd.Flags().BoolVarP(&vectors, "vectors", "v", false, "also write the vectors the configured embeddings model made, beside the files (.capsa/vectors.jsonl.gz): an import takes them instead of embedding the bundle again")
	return cmd
}

// newIndexCmd is `capsa index`: embed every pending chunk — one a write left,
// or one whose vector another model made. One document answers on stdout
// whatever happened, printed before any failure, so a script reads one
// answer. A chunk's words are in the word search index from its write:
// there is nothing to rebuild here.
func newIndexCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "index",
		Short: "Embed chunks a write or an import left pending",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			step, err := embedPending(cmd.Context(), svc, true)
			noteRefused(os.Stderr, step.IndexResult)
			// What was done stands and is the answer's, even when the
			// embedding step failed; why it failed is the error, on stderr.
			// The normalised count is in the document when the setting made
			// any (CAPSA_FTS_NORM=1); off, the document is what it was.
			printJSON(struct {
				service.IndexResult
				Normalised int `json:"normalised_words,omitempty"`
			}{step.IndexResult, step.Normalised})
			if err != nil {
				return err
			}
			if step.Failed > 0 {
				// The pass went through the pending chunks and the provider
				// refused some: the command was asked to embed every one, so it
				// exits 1, with the count in the document and the concepts on stderr.
				return fmt.Errorf("%d chunk(s) stay pending: the provider did not embed them, alone or in a batch; the worker tries them again at every interval", step.Failed)
			}
			return nil
		},
	}
}

// indexStep is what an indexing step did.
type indexStep struct {
	service.IndexResult
	// Note says why nothing was embedded: no embeddings endpoint.
	Note string
	// Normalised is how many chunks got their `text_norm` in this step —
	// the word search's opt-in normalisation (CAPSA_FTS_NORM=1); with the
	// setting off it is 0 and the answer does not carry it.
	Normalised int `json:"normalised_words,omitempty"`
}

// embedPending embeds the pending chunks in one pass (service.IndexPass).
// Without an embeddings endpoint it says so in the note and leaves the chunks
// pending for the worker: an import is not a failure because search runs on
// the words for now. explicit is the `capsa index` command, where the absence
// of an endpoint is the thing to report as an error. A chunk the provider
// refused is not an error here: it is in the result, and the command that
// called decides what it means. It prints nothing on stdout: the command
// that called it decides what one document answers.
//
// The word search's normalisation comes first (CAPSA_FTS_NORM=1): a chunk
// written while it was off gets its `text_norm` here, with or without an
// embeddings endpoint — it is what the normalised search reads.
func embedPending(ctx context.Context, svc *service.Service, explicit bool) (indexStep, error) {
	step := indexStep{}
	n, err := svc.NormalisedWordsPass(ctx, 256)
	step.Normalised = n
	if err != nil {
		// What the pass made stands and is the answer's, as below.
		return step, fmt.Errorf("make the chunks' normalised words: %w", err)
	}
	if !svc.HasEmbeddings() {
		pending := 0
		if bundles, err := svc.ListBundles(ctx); err == nil {
			for i := range bundles {
				pending += bundles[i].Pending
			}
		}
		step.Note = fmt.Sprintf("no embeddings endpoint configured; %d chunks stay pending until one is set (then `capsa index`)", pending)
		if explicit {
			// The step keeps what the normalisation made: the command
			// prints it before this error.
			return step, fmt.Errorf("no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): %d chunks are pending", pending)
		}
		return step, nil
	}
	pass, err := svc.IndexPass(ctx, 128)
	step.IndexResult = pass
	if err != nil {
		return step, fmt.Errorf("index pending chunks: %w", err)
	}
	return step, nil
}

// pendingOf is how many chunks of the bundle still wait for an embedding:
// -1 when the bundle cannot be found or listed.
func pendingOf(ctx context.Context, svc *service.Service, slug string) int {
	bundles, err := svc.ListBundles(ctx)
	if err != nil {
		return -1
	}
	for i := range bundles {
		b := &bundles[i]
		if b.Slug == slug {
			return b.Pending
		}
	}
	return -1
}

// newStatsCmd is `capsa stats`.
func newStatsCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "Bundles, indexing state, query-log aggregates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			st, err := svc.Stats(cmd.Context())
			if err != nil {
				return fmt.Errorf("stats: %w", err)
			}
			printJSON(st)
			return nil
		},
	}
}
