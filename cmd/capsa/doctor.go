package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
)

// newDoctorCmd is `capsa doctor`: examine the HelixDB server the way every
// process will use it and say what to fix — reached, ready, a writer, its
// storage, and the indexes of the graph, a missing one built here as at
// every start. --fix is accepted and adds nothing. The server's own
// diagnostics are said in capsa's words: a filter the engine names as
// scanning without an index, and a read that took a whole label. With an
// embeddings provider the stored vectors are counted: those another model, recipe or
// width made are a warning that names `capsa index`. Exit status 1 when a
// process of capsa cannot start against this server.
func newDoctorCmd(c *cli) *cobra.Command {
	var fix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the HelixDB server: reached, ready, a writer, its storage, the indexes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := c.cfg.NewClient()
			if err != nil {
				return fmt.Errorf("doctor: %w", err)
			}
			defer func() { _ = client.Close() }()
			opts := []capsa.DoctorOption{}
			if identity := c.cfg.VectorIdentity(); c.cfg.VectorWidth() > 0 && identity != "" {
				opts = append(opts, capsa.WithVectorIdentity(identity))
			}
			report, err := capsa.Doctor(cmd.Context(), client, c.cfg.VectorWidth(), fix, c.logger, opts...)
			if err != nil {
				return fmt.Errorf("doctor: %w", err)
			}
			printJSON(report)
			for _, check := range report.Checks {
				if check.Status != capsa.StatusOK {
					c.logger.Warn(check.Name+": "+check.Detail, "fix", check.Fix)
				}
			}
			if !report.Ready {
				return errors.New("the HelixDB server is not ready for capsa: see the checks above")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fix, "fix", false, "accepted and adds nothing: a missing index is built as at every start")
	return cmd
}
