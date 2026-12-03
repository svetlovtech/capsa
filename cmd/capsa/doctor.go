package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/database"
)

// newDoctorCmd is `capsa doctor`: examine the database the way the server
// will use it and say what to fix. With --fix it creates the pgvector
// extension when the server has it and the role may; nothing else is changed.
// Exit status 1 when the server cannot start against this database.
func newDoctorCmd(c *cli) *cobra.Command {
	var fix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the database: PostgreSQL, pgvector, privileges, schema",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			model := ""
			if c.cfg.EmbeddingsBaseURL != "" {
				model = c.cfg.EmbeddingsModel // what the service records and ranks by (Provider.Name)
			}
			report, err := database.Doctor(cmd.Context(), c.cfg.DatabaseURL, fix, c.logger, model)
			if err != nil {
				return fmt.Errorf("doctor: %w", err)
			}
			printJSON(report)
			for _, check := range report.Checks {
				if check.Status != database.StatusOK {
					c.logger.Warn(check.Name+": "+check.Detail, "fix", check.Fix)
				}
			}
			if !report.Ready {
				return errors.New("the database is not ready for capsa: see the checks above")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fix, "fix", false, "create the pgvector extension when the server has it and the role may")
	return cmd
}
