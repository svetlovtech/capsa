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
func newImportCmd(c *cli) *cobra.Command {
	var dir, slug, from string
	var exclude []string
	var prune, index, wrap, yes, allowSecrets, dryRun bool
	var plan door
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Store an OKF bundle directory in the database",
		Long: `Store an OKF bundle directory in the database.

The manifest of the bundle, capsa's keys in the frontmatter of its root index.md (x-capsa-links and
x-capsa-write), is kept in the bundle's settings: the last import's file says what it is.

A file is not stored over a change made in capsa since the last import: the import counts it kept when
the file did not change, a conflict when it did. --yes takes the files of a conflict. A concept in the
trash stays there while its file says what the concept stores (kept_trashed, and kept_trashed_paths names
the files) or what the last import wrote (kept): a delete is not undone in silence. A file that differs from
both — and the two differ from each other — is a conflict, and --yes brings the concept back; one that differs from what it stores while the concept
is as the last import wrote it is stored, and brings it back. The
counts and the paths are as the import read the directory: a restore or a delete that lands after a file's
way was decided is answered by the write's own rule.

With a server named the import goes to that server (/api/v1): the same flags, the same document.
The door is read as capsa mcp reads it: the process's environment first, else an env file, and the
token from the same source; a database an env file names beside the environment's server is no second
door. With no server named anywhere the import opens the database. The directory is sent as the scan
reads it — a symbolic link is refused — the sidecar's vectors are not carried, and the chunks left
pending are the server's worker's. --from obsidian is refused against a server (exit 2): the
conversion runs where the database is.

--dry-run answers what the import would change — its counts, and the paths by what it does with them —
and writes nothing. It exits 1 when something would change, as lint --fix does without --yes; with --from obsidian it is refused (exit 2): a vault is converted at the import, not read as it stands.

--from obsidian stores an Obsidian vault: a wikilink becomes a link, a tag of the body goes into the
frontmatter, a note without a type is a Document. It converts once, at the door; a directory that holds
.obsidian/ is imported without the flag as it is read, and the document says so.`,
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// The flags are answered before any configuration is read: the prune rule and --from, then the
			// directory and the slug.
			if err := importPruneUsage(exclude, prune, yes); err != nil {
				return err
			}
			if from != "" && from != service.FromObsidian {
				return usagef("--from knows obsidian alone, not %q", from)
			}
			// The dry run reads an OKF directory as it stands; a vault is converted at the import: the two
			// are refused together, before anything is read.
			if dryRun && from != "" {
				return usagef("--dry-run reads a directory as it stands: it does not convert a vault, so it goes with no --from")
			}
			if dir == "" || slug == "" {
				return usagef("import needs --dir and --slug")
			}
			// The environment's server makes the command the server's client, whatever a file names: --from
			// obsidian is refused against it here, before any file is read.
			if err := importFromUsage(from, strings.TrimSpace(os.Getenv(serverEnv))); err != nil {
				return err
			}
			// The door is read before the root's hook reads a file, as `capsa mcp` reads it.
			var err error
			plan, err = c.throughDoor(func() error { return cmd.Parent().PersistentPreRunE(cmd, nil) })
			if err != nil {
				return err
			}
			// A file's server is the door too.
			return importFromUsage(from, c.cfg.ServerURL)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if c.cfg.ServerURL != "" {
				return importRemote(cmd, c, plan, dir, slug,
					service.ImportOptions{Prune: prune, Wrap: wrap, Exclude: exclude, AllowSecrets: allowSecrets, Yes: yes})
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			// The dry run rides every form of the import, --yes with them: nothing is written.
			if dryRun {
				return importDryRun(cmd, svc, dir, slug,
					service.ImportOptions{Prune: prune, Wrap: wrap, Exclude: exclude, AllowSecrets: allowSecrets, Yes: yes})
			}
			// One JSON document on stdout, whatever happened; diagnostics go to stderr, so a
			// script reads stdout as one answer. An import is not atomic: a run that fails
			// leaves what it wrote, and its stats come back with the error.
			st, err := svc.ImportBundleWith(cmd.Context(), "cli", dir, slug,
				service.ImportOptions{Prune: prune, Wrap: wrap, Exclude: exclude, AllowSecrets: allowSecrets, Yes: yes, From: from})
			// A prune above a tenth of what an import gave is no failed import: the files are stored, the
			// document is answered whole, and the refusal is the command's error.
			refused, aboveLine := errors.AsType[*service.PruneNeedsYesError](err)
			// What the import committed is made fresh on every way out from here, whatever a later
			// step does: a retry that finds nothing changed runs none, so a run failing after its
			// writes would leave the statistics of before. A refused refresh is a line on stderr,
			// never the error.
			refresh := func() bool {
				return refreshStatistics(cmd.Context(), cmd.ErrOrStderr(), svc,
					st != nil && st.Created+st.Updated > 0, "what the import wrote stands")
			}
			if err != nil && !aboveLine {
				if gate, refused := errors.AsType[*service.SecretsError](err); refused {
					noteSecrets(cmd.ErrOrStderr(), gate)
				}
				if st != nil {
					c.printImport(cmd, svc, slug, &importReport{ImportStats: *st,
						Embeddings: svc.EmbeddingsOf(nil, st.Pending), Analyzed: refresh(), Error: err.Error()})
				}
				return fmt.Errorf("import: %w", err)
			}
			report := importReport{ImportStats: *st}
			// The sidecar's vectors go in before the indexing step, so only what is left is embedded.
			if report.Vectors, err = svc.ImportVectors(cmd.Context(), slug, dir); err != nil {
				// Pending is counted again: the sidecar's pages are stored one after another, and a run that stopped
				// may have stored some — the document's two counts say the same thing.
				report.Pending = pendingOf(cmd.Context(), svc, slug)
				report.Embeddings = svc.EmbeddingsOf(nil, report.Pending)
				report.Analyzed = refresh()
				report.Error = err.Error()
				c.printImport(cmd, svc, slug, &report)
				return fmt.Errorf("import: %w", err)
			}
			if report.Vectors.Note != "" {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "vectors: %s\n", report.Vectors.Note)
			}
			if index {
				if report.IndexResult, report.Pending, err = embedAfterImport(cmd, svc, slug); err != nil {
					// The files are stored, and the chunks embedded that were: the document says how many wait still.
					report.Pending = pendingOf(cmd.Context(), svc, slug)
					report.Embeddings = svc.EmbeddingsOf(&report.IndexResult, report.Pending)
					report.Analyzed = refresh()
					report.Error = err.Error()
					c.printImport(cmd, svc, slug, &report)
					return fmt.Errorf("import: %w", err)
				}
				report.Embeddings = svc.EmbeddingsOf(&report.IndexResult, report.Pending)
			} else {
				if report.Vectors.Taken > 0 {
					// Pending is counted again: the import's count is from before the sidecar's vectors went in.
					report.Pending = pendingOf(cmd.Context(), svc, slug)
				}
				// The step did not run: nothing was sent.
				report.Embeddings = svc.EmbeddingsOf(nil, report.Pending)
			}
			// Before the document goes out, so the next search is planned on what is stored now.
			report.Analyzed = refresh()
			c.printImport(cmd, svc, slug, &report)
			noteLint(cmd.ErrOrStderr(), st.Lint)
			if aboveLine {
				// err is the last step's by now: the refusal itself is the error, its paths after its line.
				return fmt.Errorf("import: %w%s", refused, prunePaths(refused))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "bundle directory (OKF markdown tree)")
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().StringArrayVarP(&exclude, "exclude", "e", nil,
		"leave what the pattern names out of the directory (repeatable; a name at any depth, a directory with its tree)")
	cmd.Flags().BoolVarP(&prune, "prune", "p", false, "remove the concepts the directory no longer holds when an import gave them; what was written in capsa stays")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "with --prune: delete more than a tenth of what an import gave, and the concepts of the paths --exclude leaves out; and take a file that conflicts with a change made in capsa")
	cmd.Flags().BoolVarP(&index, "index", "i", true, "embed the chunks left pending after the import (the sidecar's vectors, .capsa/vectors.jsonl.gz, go in first); against a server nothing is embedded here: they are the server's worker's")
	cmd.Flags().BoolVarP(&wrap, "wrap", "w", false, "also import the plain markdown files (no OKF type) as concepts with synthesized frontmatter")
	cmd.Flags().StringVar(&from, "from", "", "what the directory is: obsidian stores an Obsidian vault, converted once (a wikilink becomes a link, a tag of the body goes into the frontmatter)")
	cmd.Flags().BoolVar(&allowSecrets, "allow-secrets", false, "store the directory although a line looks like a secret (CAPSA-W007); the import refuses it otherwise, before anything is written")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "list what the import would change — its counts and the paths, dry_run: true — and write nothing: no concept, no chunk, no audit row, no prune; exits 1 when something would change")
	return cmd
}

// importDryRun is `capsa import --dry-run`: the plan of the import, one JSON document on stdout, and
// nothing written. The exit is the plan's: 0 when nothing would change, 1 when something would — a
// script takes 1 as «nothing was written» — and what would change is the error.
func importDryRun(cmd *cobra.Command, svc *service.Service, dir, slug string, opts service.ImportOptions) error {
	plan, err := svc.PlanImport(cmd.Context(), dir, slug, opts)
	if err != nil {
		if gate, refused := errors.AsType[*service.SecretsError](err); refused {
			noteSecrets(cmd.ErrOrStderr(), gate)
		}
		return fmt.Errorf("import: %w", err)
	}
	printJSON(plan)
	noteLint(cmd.ErrOrStderr(), plan.Lint)
	return dryRunVerdict(plan)
}

// dryRunVerdict is the exit of a dry run: nil when the import would change nothing. A concept created,
// updated or pruned, the bundle's own record, a source of a Document the import would store, or a prune the
// tenth refuses is a change. A file kept or in conflict is not: the import writes nothing for it.
func dryRunVerdict(plan *service.ImportPlan) error {
	var changes []error
	if n := plan.Created + plan.Updated + plan.Removed; n > 0 {
		changes = append(changes, fmt.Errorf("%d concept(s) would change", n))
	}
	if plan.Record {
		changes = append(changes, errors.New("the bundle's own record would change"))
	}
	if plan.SourcesStored > 0 {
		changes = append(changes, fmt.Errorf("%d source(s) of Documents would be stored", plan.SourcesStored))
	}
	if plan.Prune != nil && plan.Prune.NeedsYes {
		refused := &service.PruneNeedsYesError{WouldDelete: plan.Prune.WouldDelete, Of: plan.Prune.Of, Paths: plan.Paths.Refused.Paths}
		changes = append(changes, fmt.Errorf("%w%s", refused, prunePaths(refused)))
	}
	if len(changes) == 0 {
		return nil
	}
	return fmt.Errorf("import: nothing was written; rerun without --dry-run: %w", errors.Join(changes...))
}

// noteSecrets says what the import's gate found, one line each on stderr — never the value.
func noteSecrets(w io.Writer, gate *service.SecretsError) {
	for _, f := range gate.Findings {
		_, _ = fmt.Fprintln(w, f)
	}
}

// importPruneUsage is the prune rule of --exclude: prune would delete the concepts
// of an excluded path — a mass operation, which --yes alone allows.
func importPruneUsage(exclude []string, prune, yes bool) error {
	if len(exclude) > 0 && prune && !yes {
		return usagef("--exclude with --prune needs --yes: an excluded path is not in the directory as capsa reads it, " +
			"and prune would delete its concepts; without --yes a prune deletes at most a tenth of what an import gave")
	}
	return nil
}

// importFromUsage is the rule of --from against a server — server is the door's address, empty when the
// door is a database: --from obsidian is refused, never dropped (the directory would be stored as it is
// read), because the conversion runs where the database is.
func importFromUsage(from, server string) error {
	if from == "" || server == "" {
		return nil
	}
	return usagef("--from obsidian needs the database: the conversion runs where the database is — "+
		"run the import there (unset %s, name %s)", serverEnv, databaseEnv)
}

// prunePaths is what the refusal names after its line: the first paths, identifiers
// alone, each on its own line, and how many more there are.
func prunePaths(refused *service.PruneNeedsYesError) string {
	var b strings.Builder
	for _, p := range refused.Paths {
		_, _ = fmt.Fprintf(&b, "\n  %s", p)
	}
	if more := refused.WouldDelete - len(refused.Paths); more > 0 {
		_, _ = fmt.Fprintf(&b, "\n  … and %d more", more)
	}
	return b.String()
}

// noteLint says on stderr what the import's lint found: it blocked nothing.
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

// importReport is what `capsa import` prints: the import's stats and its indexing step.
type importReport struct {
	service.ImportStats
	service.IndexResult
	// Vectors is what the import did with the directory's sidecar (.capsa/vectors.jsonl.gz):
	// the chunks whose vectors it took, kept, found stale or refused, or why it took none.
	Vectors service.VectorsOutcome `json:"vectors"`
	// Analyzed says the statistics the searches' plans read were made fresh: true when the import
	// changed a concept and the store's ANALYZE ran, false when nothing changed or the role may not —
	// or when the import went to a server, where the statistics are not this command's to make.
	Analyzed bool `json:"analyzed"`
	// Indexing is who embeds the chunks left pending: "server" for an import that went to a server — its
	// worker's — and absent when the command embedded them itself or was told to leave them (--index=false).
	Indexing string `json:"indexing,omitempty"`
	// Error is set when the run stopped: what was stored stands.
	Error string `json:"error,omitempty"`
	// Embeddings names where the chunks' text went — the endpoint, the model, how many chunks were sent, how
	// many were refused and how many wait — or says that no endpoint is set.
	Embeddings service.EmbeddingsReport `json:"embeddings"`
	// IndexBuild names the memory the build of the vector index takes where the base's chunks stand past
	// indexBuildMemChunks: the count, the setting's value and the notice. Absent under the bound, and on an
	// import that went to a server — the setting there is not this command's to read.
	IndexBuild *indexBuild `json:"index_build,omitempty"`
}

// printImport writes an import's document and says on stderr where the chunks' text went — the first
// address, and the fallback's when it was asked in this run — and, where the base's chunks stand past the
// bound, one line of the memory the build of the vector index takes: the document's object, in words.
func (c *cli) printImport(cmd *cobra.Command, svc *service.Service, slug string, report *importReport) {
	if report.IndexBuild = indexBuildOf(cmd.Context(), svc, slug, c.cfg.IndexBuildMem); report.IndexBuild != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "index_build: %d chunks; %s\n", report.IndexBuild.Chunks, report.IndexBuild.Notice)
	}
	printJSON(report)
	noteEmbeddings(cmd.ErrOrStderr(), report.Embeddings, c.cfg.EmbeddingsBaseURL, c.cfg.EmbeddingsFallbackURL,
		svc.FallbackAsked(), report.Pending)
}

// embedAfterImport is the indexing step of `capsa import`: a refused chunk is no failure of it. Why nothing
// was embedded is the document's and the line's at the import's end (noteEmbeddings), not a line of the step.
func embedAfterImport(cmd *cobra.Command, svc *service.Service, slug string) (service.IndexResult, int, error) {
	step, err := embedPending(cmd.Context(), svc, false)
	noteRefused(os.Stderr, step.IndexResult)
	if err != nil {
		return step.IndexResult, -1, err
	}
	// What the import reported as pending is embedded by now, but for what the provider refused.
	return step.IndexResult, pendingOf(cmd.Context(), svc, slug), nil
}

// noteRefused names the chunks the provider refused on stderr — identifiers, never a text.
func noteRefused(w io.Writer, r service.IndexResult) { //nolint:gocritic // hugeParam: an IndexResult read once as it is printed; a pointer would add a nil to a count
	if r.Failed > 0 {
		_, _ = fmt.Fprintf(w, "%d chunk(s) the provider refused, each tried alone, stay pending, in %s\n", r.Failed, strings.Join(r.FailedPaths, ", "))
	}
	if r.ImagesUnembedded > 0 {
		_, _ = fmt.Fprintf(w, "%d picture(s) stand without a vector: the model takes none, or refused them by name, or the file store holds not their bytes; `capsa stats` counts them by reason (image_unembedded)\n", r.ImagesUnembedded)
	}
}

// refreshStatistics makes the statistics the searches' plans read fresh after a run that changed
// content — a created or updated concept, a chunk embedded or normalised: the planner plans the next
// search on what is stored now (docs/postgresql.md §5). Best-effort: a role that may not run ANALYZE
// is one line on stderr — the class of the refusal, and what to run as the owner — and the command
// still succeeds, its document saying `analyzed: false`. The exit status is the command's own: a
// refused refresh changes nothing in it.
func refreshStatistics(ctx context.Context, w io.Writer, svc *service.Service, changed bool, tail string) bool {
	if !changed {
		return false
	}
	if err := svc.RefreshSearchStatistics(ctx); err != nil {
		noteStatistics(w, err, tail)
		return false
	}
	return true
}

// noteStatistics says once on stderr why the statistics were not refreshed: the way out, never a
// name and never the server's own message.
func noteStatistics(w io.Writer, err error, tail string) {
	if errors.Is(err, service.ErrAnalyzeDenied) {
		_, _ = fmt.Fprintf(w, "the search statistics were not refreshed: this role may not run ANALYZE — run it as the owner of the store's tables; %s\n", tail)
		return
	}
	_, _ = fmt.Fprintf(w, "the search statistics were not refreshed: %v; %s\n", err, tail)
}

// cursorKey is the field of an export's document with the cursor the next --since starts from.
const cursorKey = "cursor"

// exportSince writes what the change feed changed since a cursor into an earlier export's directory.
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

// exportVectorsDoc is the `vectors` of an export's document: how many vectors, and where.
type exportVectorsDoc struct {
	Written int    `json:"written"`
	File    string `json:"file,omitempty"`
}

// exportVectors writes the sidecar beside the files: whole, whatever an export with
// --since wrote; a sidecar that cannot be written is an error answered after the document.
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

// exportVectorsUsage is the flag's rule: --vectors without an embeddings model is a usage error.
func exportVectorsUsage(svc *service.Service, vectors bool) error {
	if vectors && !svc.HasEmbeddings() {
		return usagef("--vectors needs an embeddings model (CAPSA_EMBEDDINGS_BASE_URL and CAPSA_EMBEDDINGS_MODEL): the sidecar carries the configured identity's vectors")
	}
	return nil
}

// exportBundle writes a whole bundle into a directory. The head of the base's
// own log is read before the files, so nothing committed meanwhile is missed.
func exportBundle(cmd *cobra.Command, svc *service.Service, slug, dir string, yes, vectors bool) error {
	cursor, err := svc.FeedHead(cmd.Context(), slug)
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
func newExportCmd(c *cli) *cobra.Command {
	var dir, slug, since string
	var yes, vectors bool
	var plan door
	// from is the cursor --since names: the hook answers one that is not a cursor.
	var from int64
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a bundle back as an OKF directory",
		Long: `Write a bundle back as an OKF directory.

The generated index.md carries the bundle's manifest in its frontmatter (x-capsa-links, x-capsa-write),
so an import of the directory keeps it.

With a server named the bundle comes from that server (/api/v1): the same flags, the same document.
The door is read as capsa mcp reads it: the process's environment first, else an env file, and the
token from the same source; a database an env file names beside the environment's server is no second
door. With no server named anywhere the export opens the database. --vectors is not carried against
a server: it needs the database.`,
		Args: cobra.NoArgs,
		// The flags are answered before any configuration is read; the door is read before the root's hook
		// reads a file, as `capsa mcp` reads it.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("export needs --dir and --slug")
			}
			if since != "" {
				// A string flag on purpose: a value that is not a cursor is a usage error (exit 2).
				n, err := strconv.ParseInt(since, 10, 64)
				if err != nil || n < 0 {
					return usagef("--since is a cursor: the non-negative integer an earlier export printed as \"cursor\"")
				}
				from = n
			}
			var err error
			plan, err = c.throughDoor(func() error { return cmd.Parent().PersistentPreRunE(cmd, nil) })
			return err
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if c.cfg.ServerURL != "" {
				return exportRemote(cmd, c, plan, slug, dir, from, since != "", yes, vectors)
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

// newIndexCmd is `capsa index`: embed every pending chunk, then make the near
// edges of the concepts that wait for them. One document answers on stdout
// whatever happened, printed before any failure.
func newIndexCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "index",
		Short: "Embed chunks a write or an import left pending — pictures by a model that takes them — and make the near edges and the table of the acronyms",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			// The table of the acronyms is made first: a bundle imported before it has none, and the pass asks no provider.
			acronyms, err := svc.AcronymsPass(cmd.Context())
			if err != nil {
				// The pass's writes stand as far as it went, and the document says how many pairs it made — printed
				// before the error, as on every failure of the command; the embedding is not begun.
				printJSON(struct {
					service.IndexResult
					Acronyms int  `json:"acronyms,omitempty"`
					Analyzed bool `json:"analyzed"`
				}{Acronyms: acronyms})
				return fmt.Errorf("make the table of the acronyms: %w", err)
			}
			step, err := embedPending(cmd.Context(), svc, true)
			noteRefused(os.Stderr, step.IndexResult)
			// The pass's writes stand whatever its end: the statistics the searches' plans read follow
			// them before the document goes out, by the counts of what it completed — a pass that
			// makes some and then fails is refreshed too, for a retry finds nothing pending.
			analyzed := refreshStatistics(cmd.Context(), os.Stderr, svc,
				step.Embedded > 0 || step.Images > 0 || step.Normalised > 0, "what the pass wrote stands")
			// What was done stands, even when the embedding step failed; why is the error, on stderr.
			printJSON(struct {
				service.IndexResult
				Normalised int  `json:"normalised_words,omitempty"`
				Near       int  `json:"near_edges,omitempty"`
				Acronyms   int  `json:"acronyms,omitempty"`
				Analyzed   bool `json:"analyzed"`
			}{step.IndexResult, step.Normalised, step.Near, acronyms, analyzed})
			if err != nil {
				return err
			}
			if step.Failed > 0 {
				// The provider refused some chunks: the command exits 1, the count in the document.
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
	// Normalised is how many chunks got their `text_norm` here; 0 and absent with CAPSA_FTS_NORM off.
	Normalised int `json:"normalised_words,omitempty"`
	// Near is how many concepts got their near edges here: 0 when the vectors are not all made.
	Near int `json:"near_edges,omitempty"`
	// BlobsMoved is how many blobs' bytes went to the file store here; BlobsWaiting is how many still carry them
	// in the column — every blob where no file store is set.
	BlobsMoved   int `json:"blobs_moved,omitempty"`
	BlobsWaiting int `json:"blobs_waiting,omitempty"`
}

// embedPending embeds the pending chunks in one pass, then makes the near edges
// of the concepts whose vectors are all made. Without an embeddings endpoint the
// chunks stay pending for the worker, and only explicit — `capsa index` — is an
// error. A chunk the provider refused is in the result: the command that called decides.
func embedPending(ctx context.Context, svc *service.Service, explicit bool) (indexStep, error) {
	step := indexStep{}
	n, err := svc.NormalisedWordsPass(ctx, 256)
	step.Normalised = n
	if err != nil {
		// What the pass made stands and is the answer's, as below.
		return step, fmt.Errorf("make the chunks' normalised words: %w", err)
	}
	blobs, err := svc.MoveBlobsPass(ctx, 256)
	step.BlobsMoved, step.BlobsWaiting = blobs.Moved, blobs.Waiting
	if err != nil {
		// What the pass moved stands and is the answer's, as above.
		return step, fmt.Errorf("move the blobs' bytes to the file store: %w", err)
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
			// The step keeps what the normalisation made: the command prints it before this error.
			return step, fmt.Errorf("no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): %d chunks are pending", pending)
		}
		return step, nil
	}
	pass, err := svc.IndexPass(ctx, 128)
	step.IndexResult = pass
	if err != nil {
		return step, fmt.Errorf("index pending chunks: %w", err)
	}
	// The edges stand on the vectors: a concept whose chunk was refused waits for the worker.
	step.Near, err = svc.NearPassAll(ctx, 256)
	if err != nil {
		return step, fmt.Errorf("make the near edges: %w", err)
	}
	return step, nil
}

// pendingOf is how many chunks of the bundle still wait for an embedding: -1 when it cannot be listed.
func pendingOf(ctx context.Context, svc *service.Service, slug string) int {
	b, ok := bundleOf(ctx, svc, slug)
	if !ok {
		return -1
	}
	return b.Pending
}

// bundleOf is the base's row of the listing — its counts as they stand, as `capsa stats` reads them — and false
// when the listing cannot be read or holds no base of the slug.
func bundleOf(ctx context.Context, svc *service.Service, slug string) (service.BundleInfo, bool) {
	bundles, err := svc.ListBundles(ctx)
	if err != nil {
		return service.BundleInfo{}, false
	}
	for i := range bundles {
		if bundles[i].Slug == slug {
			return bundles[i], true
		}
	}
	return service.BundleInfo{}, false
}

// indexBuildMemChunks is where the import and the doctor name the memory the build of the vector index takes.
// Past it the graph no longer fits the server's default 64 MB of maintenance_work_mem and the build slows:
// docs/postgresql.md, «The index of the vector search: its build's memory» — at 1024 wide the engine's notice
// came after 13,933 tuples of 50,000 under 64MB, and the build stood at 560.4 s where 512MB took 130.3 s
// (measured 2026-12-11).
const indexBuildMemChunks = 14_000

// indexBuildMemBound is the bound in words, as the notice and the doctor say it.
const indexBuildMemBound = "about 14,000 chunks"

// indexBuildMemNotice is what the import's document carries past the bound.
const indexBuildMemNotice = "past " + indexBuildMemBound + " the index is built inside the server's maintenance_work_mem — " +
	"64 MB by default — and the build slows past that; CAPSA_INDEX_BUILD_MEM names more"

// indexBuild is the import's object of the build's memory, where the base stands past the bound: the count of its
// chunks, the setting's value — null when CAPSA_INDEX_BUILD_MEM is empty — and the notice.
type indexBuild struct {
	Chunks   int64   `json:"chunks"`
	BuildMem *string `json:"build_mem"`
	Notice   string  `json:"notice"`
}

// indexBuildPast says whether a count of chunks stands past the bound.
func indexBuildPast(chunks int64) bool { return chunks > indexBuildMemChunks }

// indexBuildOf is the import's object of the build's memory: nil under the bound — nothing is said — and past it
// the count, the setting's value and the notice. A count that cannot be read says nothing: the object is the
// import's courtesy, never its failure.
func indexBuildOf(ctx context.Context, svc *service.Service, slug, buildMem string) *indexBuild {
	b, ok := bundleOf(ctx, svc, slug)
	if !ok || !indexBuildPast(b.Chunks) {
		return nil
	}
	var mem *string
	if buildMem != "" {
		mem = &buildMem
	}
	return &indexBuild{Chunks: b.Chunks, BuildMem: mem, Notice: indexBuildMemNotice}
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
