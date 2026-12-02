package main

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/service"
)

// newImportCmd is `capsa import`: store an OKF bundle directory as a bundle.
func newImportCmd(c *cli) *cobra.Command {
	var dir, slug string
	var prune, index, wrap bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Store an OKF bundle directory in the database",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("import needs --dir and --slug")
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			st, err := svc.ImportBundle(cmd.Context(), "cli", dir, slug, prune, wrap)
			if err != nil {
				return fmt.Errorf("import: %w", err)
			}
			if index {
				if err := indexAll(cmd.Context(), svc, false); err != nil {
					return fmt.Errorf("import: %w", err)
				}
				// What the import reported as pending is embedded by now.
				st.Pending = pendingOf(cmd.Context(), svc, slug)
			}
			printJSON(st)
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "bundle directory (OKF markdown tree)")
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().BoolVarP(&prune, "prune", "p", false, "remove concepts of the bundle that the directory no longer holds")
	cmd.Flags().BoolVarP(&index, "index", "i", true, "embed the chunks left pending after the import")
	cmd.Flags().BoolVarP(&wrap, "wrap", "w", false, "also import the plain markdown files (no OKF type) as concepts with synthesized frontmatter")
	return cmd
}

// newExportCmd is `capsa export`: write a bundle back as an OKF directory.
func newExportCmd(c *cli) *cobra.Command {
	var dir, slug string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a bundle back as an OKF directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dir == "" || slug == "" {
				return usagef("export needs --dir and --slug")
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			n, err := svc.ExportBundle(cmd.Context(), slug, dir)
			if err != nil {
				return fmt.Errorf("export: %w", err)
			}
			printJSON(map[string]any{"slug": slug, "concepts": n, "dir": dir})
			return nil
		},
	}
	cmd.Flags().StringVarP(&slug, "slug", "s", "", "bundle slug")
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "output directory")
	return cmd
}

// newIndexCmd is `capsa index`: embed every pending chunk.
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
			return indexAll(cmd.Context(), svc, true)
		},
	}
}

// indexAll embeds every pending chunk, batch by batch, and prints the total.
// Without an embeddings endpoint it reports that and leaves the chunks
// pending for the worker: an import is not a failure because search runs
// full-text for now. explicit is the `capsa index` command, where the
// absence of an endpoint is the thing to report as an error.
func indexAll(ctx context.Context, svc *service.Service, explicit bool) error {
	if !svc.HasEmbeddings() {
		pending := 0
		if bundles, err := svc.ListBundles(ctx); err == nil {
			for _, b := range bundles {
				pending += b.Pending
			}
		}
		if explicit {
			return fmt.Errorf("no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): %d chunks are pending", pending)
		}
		printJSON(map[string]any{"embedded": 0, "pending": pending, "note": "no embeddings endpoint configured; chunks stay pending until one is set (then `capsa index`)"})
		return nil
	}
	total := 0
	for {
		n, err := svc.IndexPending(ctx, 128)
		if err != nil {
			if total > 0 {
				printJSON(map[string]any{"embedded": total, "pending_error": err.Error()})
			}
			return fmt.Errorf("index pending chunks: %w", err)
		}
		total += n
		if n == 0 {
			break
		}
		fmt.Fprintf(os.Stderr, "embedded %d chunks\n", total)
	}
	printJSON(map[string]any{"embedded": total})
	return nil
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
