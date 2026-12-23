package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
)

// newDoctorCmd is `capsa doctor`. --fix is accepted and adds nothing: a pending
// migration is applied here as at every start. The exit is 1 when a process of
// capsa cannot start against the configured database.
func newDoctorCmd(c *cli) *cobra.Command {
	var fix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the database capsa opens: what a start needs of it, and what to run",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts := []capsa.DoctorOption{capsa.WithPlugins(c.cfg.Plugins)}
			if c.cfg.VectorWidth() > 0 {
				opts = append(opts, capsa.WithVectorWidth(c.cfg.VectorWidth()))
				if identity := c.cfg.VectorIdentity(); identity != "" {
					opts = append(opts, capsa.WithVectorIdentity(identity))
				}
			}
			report, err := capsa.DoctorDatabase(cmd.Context(), c.cfg.DatabaseURL, fix, c.logger, opts...)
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
				if c.cfg.DatabaseURL != "" {
					return errors.New("the database is not ready for capsa: see the checks above")
				}
				return errors.New("the database is not ready for capsa: see the checks above")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fix, "fix", false, "accepted and adds nothing: a missing index is built as at every start")
	return cmd
}
