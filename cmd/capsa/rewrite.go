package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// rewriteCmd is `capsa encrypt` or `capsa decrypt`: seal or open every stored
// content value in place — the step after a content key is set, and before a
// rollback or a key change. It touches every row of the database, so it says
// what it is about to do before doing it: --dry-run only counts, and without
// --yes the command prints what it would change and exits 1 — a script that
// forgot the flag must not believe the rows were rewritten.
func rewriteCmd(c *cli, seal bool) *cobra.Command {
	name, short := "encrypt", "Seal every stored content value in place (needs CAPSA_CONTENT_KEY)"
	if !seal {
		name, short = "decrypt", "Open every sealed value: turn encryption off, or prepare a key change"
	}
	var dry, yes bool
	cmd := &cobra.Command{
		Use:   name,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			if _, err := svc.CheckContent(cmd.Context()); err != nil {
				return fmt.Errorf("%s refused: %w", name, err)
			}
			counts, err := svc.ContentCounts(cmd.Context())
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			target := counts.Plain
			if !seal {
				target = counts.Sealed
			}
			if dry || !yes {
				printJSON(map[string]any{"dry_run": true, "operation": name, "values_to_change": target,
					"sealed_values": counts.Sealed, "plaintext_values": counts.Plain,
					"note": "nothing was changed; rerun with --yes to " + verb(seal)})
			}
			if dry {
				return nil
			}
			if !yes {
				// Asked for a rewrite, got a count: a script must notice.
				return fmt.Errorf("%s changed nothing: rerun with --yes to %s", name, verb(seal))
			}
			n, err := svc.RewriteContent(cmd.Context(), seal)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			printJSON(map[string]any{"operation": name, "values_changed": n, "next": nextStep(seal)})
			return nil
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "only report how many values would change (the default without --yes)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "confirm the rewrite")
	return cmd
}

// nextStep says what the rewrite leaves for the operator. Encryption is
// simply the presence of a key: with the key configured, a row written after
// `capsa decrypt` is sealed again — so turning encryption off is the decrypt
// and then the key gone from the environment.
func nextStep(seal bool) string {
	if seal {
		return "keep the key with the database's backups: the server refuses to start on sealed content without it"
	}
	return "to stay without encryption, remove CAPSA_CONTENT_KEY and CAPSA_CONTENT_KEY_FILE from the environment and restart the server; while a key is configured, new rows are sealed again"
}

// verb is what --yes would let the command do, for the message that asks for it.
func verb(seal bool) string {
	if seal {
		return "seal them"
	}
	return "put plaintext back into every sealed row"
}

func newEncryptCmd(c *cli) *cobra.Command { return rewriteCmd(c, true) }
func newDecryptCmd(c *cli) *cobra.Command { return rewriteCmd(c, false) }
