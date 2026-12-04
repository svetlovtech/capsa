package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
			if skills {
				st, err := svc.ImportSkills(cmd.Context(), "cli", dir, slug, prune)
				if err != nil {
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
	cmd.Flags().BoolVarP(&prune, "prune", "p", false, "remove concepts of the bundle that the directory no longer holds (skills only, with --skills)")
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
}

// skillsImportReport is importReport for `capsa import --skills`.
type skillsImportReport struct {
	service.SkillImportStats
	service.IndexResult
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
// or, with --skills, its skills as folders.
func newExportCmd(c *cli) *cobra.Command {
	var dir, slug string
	var skills, yes bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a bundle back as an OKF directory, or its skills as folders",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("export needs --dir and --slug")
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			if !skills {
				n, err := svc.ExportBundle(cmd.Context(), slug, dir, yes)
				if err != nil {
					if errors.Is(err, service.ErrDirNotEmpty) {
						return fmt.Errorf("export: %w; rerun with --yes to write into it", err)
					}
					return fmt.Errorf("export: %w", err)
				}
				printJSON(map[string]any{"slug": slug, "concepts": n, "dir": dir})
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
	return cmd
}

// newIndexCmd is `capsa index`: rebuild the stored full-text vectors, then
// embed every pending chunk. One document answers on stdout whatever
// happened — what each step did — so a script can tell that the rebuild ran
// even when the embedding step could not: without an embeddings endpoint the
// rebuild is done, the document says so, the reason is the command's error
// on stderr, and the exit is 1.
func newIndexCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "index",
		Short: "Embed chunks a write or an import left pending; rebuild stored full-text vectors",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			// The rebuild comes first: it needs no embeddings provider, so
			// it is done by the time the embedding step stops without one.
			rebuilt, err := rebuildFTS(cmd.Context(), svc)
			if err != nil {
				return err
			}
			step, err := embedPending(cmd.Context(), svc, true)
			noteRefused(os.Stderr, step.IndexResult)
			// What was done stands and is the answer's, even when the
			// embedding step failed; why it failed is the error, on stderr.
			printJSON(indexReport{Rebuilt: rebuilt, IndexResult: step.IndexResult})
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

// indexReport is what `capsa index` prints: its two steps, as one document
// (`embedded`, and `failed` when the provider refused chunks: they stay
// pending, and the command exits 1, asked as it was to embed every one).
type indexReport struct {
	// Rebuilt is how many stored full-text vectors were brought to the
	// current shape.
	Rebuilt int `json:"rebuilt"`
	service.IndexResult
}

// indexStep is what an indexing step did.
type indexStep struct {
	service.IndexResult
	// Note says why nothing was embedded: no embeddings endpoint.
	Note string
}

// embedPending embeds the pending chunks in one pass (service.IndexPass).
// Without an embeddings endpoint it says so in the note and leaves the chunks
// pending for the worker: an import is not a failure because search runs
// full-text for now. explicit is the `capsa index` command, where the absence
// of an endpoint is the thing to report as an error. A chunk the provider
// refused is not an error here: it is in the result, and the command that
// called decides what it means. It prints nothing on stdout: the command
// that called it decides what one document answers.
func embedPending(ctx context.Context, svc *service.Service, explicit bool) (indexStep, error) {
	if !svc.HasEmbeddings() {
		pending := 0
		if bundles, err := svc.ListBundles(ctx); err == nil {
			for _, b := range bundles {
				pending += b.Pending
			}
		}
		if explicit {
			return indexStep{}, fmt.Errorf("no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): %d chunks are pending", pending)
		}
		return indexStep{Note: fmt.Sprintf("no embeddings endpoint configured; %d chunks stay pending until one is set (then `capsa index`)", pending)}, nil
	}
	pass, err := svc.IndexPass(ctx, 128)
	if err != nil {
		return indexStep{IndexResult: pass}, fmt.Errorf("index pending chunks: %w", err)
	}
	return indexStep{IndexResult: pass}, nil
}

// pendingOf is how many chunks of the bundle still wait for an embedding:
// -1 when the bundle cannot be found or listed.
func pendingOf(ctx context.Context, svc *service.Service, slug string) int {
	bundles, err := svc.ListBundles(ctx)
	if err != nil {
		return -1
	}
	for _, b := range bundles {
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

// rebuildFTS brings the stored full-text vectors to the shape the store
// writes now, before anything is embedded: the rows an upgrade left without
// their bigram leg, and those built under another text-search configuration.
// It needs no embeddings provider, so it runs where `capsa index` would
// otherwise stop at the first check. It returns how many chunks it rebuilt
// and says so on stderr when there were any.
func rebuildFTS(ctx context.Context, svc *service.Service) (int, error) {
	total := 0
	for {
		n, err := svc.BackfillFTS(ctx, 256)
		if err != nil {
			return total, fmt.Errorf("rebuild full-text vectors: %w", err)
		}
		total += n
		if n == 0 {
			break
		}
	}
	if total > 0 {
		fmt.Fprintf(os.Stderr, "rebuilt the full-text vectors of %d chunks\n", total)
	}
	return total, nil
}
