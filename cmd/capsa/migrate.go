package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

// migrateActor is the audit actor of capsa migrate-bases.
const migrateActor = "cli:migrate-bases"

// moveReminder is the one line a dry run and an applied run print before their document: the order of the move.
// A server still running with the setting off reads the home, where a moved base's rows no longer stand.
const moveReminder = "the server must run with CAPSA_DATABASE_PER_BASE=on before a base moves: restart capsa serve with the setting on first"

// newMigrateBasesCmd is capsa migrate-bases: the home's bases move into a database each. An installation whose bases
// were made before CAPSA_DATABASE_PER_BASE stood on for it runs it once — a base made with the setting on takes a
// database of its own by its first write, and one made before stands in the home until it is moved.
// Without --yes it is a dry run (AGENTS.md rule 4): what would move is answered and nothing is written.
func newMigrateBasesCmd(c *cli) *cobra.Command {
	var slugs string
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "migrate-bases",
		Short: "Move the home's bases into a database of their own, one at a time",
		Long: `Move the bases of the home database into a database of their own, one at a time, in the registry's order.

CAPSA_DATABASE_PER_BASE is on by default: a base made with it on takes a database of its own by its first write. A
base made before an installation had it on stands in the home until this command moves it — an installation that
upgrades runs it once. The bases' rows —
the concepts, the chunks with their vectors, the versions, the links, the notes, the leases and the audit rows —
are read in the home under a lock no write passes, written into the new database, verified there by their counts,
and only then forgotten by the home. A move's audit row stands in both logs under one number, so a change feed's
cursor held before the move resumes right after it. A base that already has a database is named and left.

Keep CAPSA_DATABASE_PER_BASE on for every capsa serve, and have each running this version before a base moves: a
server still running with the setting off reads the home, where the moved base's rows no longer stand. A dry run and an
applied run print one line that says so, before their document.

Without --yes nothing is written: the command answers what would move — a base, its rows by table, the database
it would take — and exits 0. The command refuses while CAPSA_DATABASE_PER_BASE is off.`,
		Args: cobra.NoArgs,
		// The flags are answered before any configuration is read.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if yes && dryRun {
				return usagef("--yes and --dry-run say opposite things: name one")
			}
			return cmd.Parent().PersistentPreRunE(cmd, nil)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			out, err := svc.MigrateBases(cmd.Context(), migrateActor, splitCommas(slugs), yes)
			// A run that stopped answers its document first: it says how far the run went. The line of the order goes
			// with a document alone — a refusal names the setting itself.
			if out != nil {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), moveReminder)
				printJSON(out)
			}
			if err != nil {
				return fmt.Errorf("migrate bases: %w", err)
			}
			if !out.Complete {
				return errors.New("migrate bases: the run stopped; the document names the base")
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&slugs, "slug", "s", "", "bases to move, comma-separated (default: every base of the home that has no database of its own)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "answer what would move and write nothing — the default without --yes")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "move the bases")
	return cmd
}
