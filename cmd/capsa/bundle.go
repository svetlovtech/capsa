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

// newImportCmd is `capsa import`: store an OKF bundle directory — or, with
// --skills, a directory of Agent Skills — as a bundle.
func newImportCmd(c *cli) *cobra.Command {
	var dir, slug string
	var prune, index, wrap, skills bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Store an OKF bundle directory, or a directory of skills, in the database",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("import needs --dir and --slug")
			}
			if skills && wrap {
				return usagef("import takes --skills or --wrap, not both: a skills directory has no plain markdown to wrap")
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
			if skills {
				st, err := svc.ImportSkills(cmd.Context(), "cli", dir, slug, prune)
				if err != nil {
					if st != nil {
						printJSON(skillsImportReport{SkillImportStats: *st, Error: err.Error()})
					}
					return fmt.Errorf("import: %w", err)
				}
				report := skillsImportReport{SkillImportStats: *st}
				if index {
					if report.IndexResult, report.Pending, err = embedAfterImport(cmd, svc, slug); err != nil {
						return fmt.Errorf("import: %w", err)
					}
				}
				printJSON(report)
				return nil
			}
			st, err := svc.ImportBundle(cmd.Context(), "cli", dir, slug, prune, wrap)
			if err != nil {
				if st != nil {
					printJSON(importReport{ImportStats: *st, Error: err.Error()})
				}
				return fmt.Errorf("import: %w", err)
			}
			report := importReport{ImportStats: *st}
			if index {
				if report.IndexResult, report.Pending, err = embedAfterImport(cmd, svc, slug); err != nil {
					return fmt.Errorf("import: %w", err)
				}
			}
			printJSON(report)
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "bundle directory (OKF markdown tree), or a directory of skills with --skills")
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().BoolVarP(&prune, "prune", "p", false, "remove concepts of the bundle that the directory no longer holds; with --skills, the skills it no longer holds")
	cmd.Flags().BoolVarP(&index, "index", "i", true, "embed the chunks left pending after the import")
	cmd.Flags().BoolVarP(&wrap, "wrap", "w", false, "also import the plain markdown files (no OKF type) as concepts with synthesized frontmatter")
	cmd.Flags().BoolVarP(&skills, "skills", "k", false, "the directory is one of Agent Skills: every subdirectory with a SKILL.md becomes a skill, stored with its files")
	return cmd
}

// importReport is what `capsa import` prints: the stats of the import and
// its indexing step, as one document (`embedded`, and `failed` when the
// provider refused chunks: they stay pending).
type importReport struct {
	service.ImportStats
	service.IndexResult
	// Error is set when the run stopped: what was stored stands, and the
	// stats say how far it came.
	Error string `json:"error,omitempty"`
}

// skillsImportReport is importReport for `capsa import --skills`.
type skillsImportReport struct {
	service.SkillImportStats
	service.IndexResult
	// Error is set when the run stopped: what was stored stands.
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

// newExportCmd is `capsa export`: write a bundle back as an OKF directory,
// or, with --skills, its skills as folders. With --since CURSOR — the
// `cursor` of an earlier export — it writes only what the change feed
// changed since, into the directory of that export, and prints the cursor to
// continue from.
func newExportCmd(c *cli) *cobra.Command {
	var dir, slug, since string
	var skills, yes bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a bundle back as an OKF directory, or its skills as folders",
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
				if skills {
					return usagef("export takes --since or --skills, not both: the feed names concepts, and a skill is its files")
				}
				from = n
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			if !skills {
				if since != "" {
					d, err := svc.ExportBundleSince(cmd.Context(), slug, dir, from, yes)
					if err != nil {
						if errors.Is(err, service.ErrDirNotEmpty) {
							return fmt.Errorf("export: %w; rerun with --yes to write into it", err)
						}
						return fmt.Errorf("export: %w", err)
					}
					printJSON(map[string]any{"slug": slug, "since": d.Since, "cursor": d.Cursor, "changed": d.Changed, "written": d.Written, "removed": d.Removed, "whole_bundle": d.Whole, "dir": dir})
					return nil
				}
				// The head is read before the files: it is the cursor the
				// next --since starts from, and nothing committed while the
				// files are written is missed (service.FeedHead).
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
				printJSON(map[string]any{"slug": slug, "concepts": n, "cursor": cursor, "dir": dir})
				return nil
			}
			n, files, err := svc.ExportSkills(cmd.Context(), slug, dir, yes)
			if err != nil {
				if errors.Is(err, service.ErrDirNotEmpty) {
					return fmt.Errorf("export: %w; rerun with --yes to write into it", err)
				}
				return fmt.Errorf("export: %w", err)
			}
			printJSON(map[string]any{"slug": slug, "skills": n, "files": files, "dir": dir})
			return nil
		},
	}
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "output directory (empty, or not yet there, unless --yes)")
	cmd.Flags().BoolVarP(&skills, "skills", "k", false, "write the bundle's skills back as folders: <name>/SKILL.md and its files, byte for byte")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "write into a directory that is not empty, replacing the files of the same name")
	cmd.Flags().StringVarP(&since, "since", "c", "", "cursor of an earlier export: write only what the change feed changed since, into that directory (not with --skills)")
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
