package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/database"
	"github.com/svetlovtech/capsa/internal/store"
)

// newDoctorCmd is `capsa doctor`: examine the database the way the server
// will use it and say what to fix. With --fix it creates the pgvector and
// pg_search extensions when the server has them and the role may; nothing
// else is changed. A database that capsa 0.1.0 sealed makes the report not
// ready, with the way out. Exit status 1 when the server cannot start
// against this database.
func newDoctorCmd(c *cli) *cobra.Command {
	var fix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the database: PostgreSQL, pgvector, pg_search, privileges, schema",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			model := ""
			if c.cfg.EmbeddingsBaseURL != "" {
				model = c.cfg.EmbeddingsModel // what the service records and ranks by (Provider.Name)
			}
			report, err := database.Doctor(cmd.Context(), c.cfg.DatabaseURL, fix, c.logger, model, sealedContent)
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
	cmd.Flags().BoolVar(&fix, "fix", false, "create the pgvector and pg_search extensions when the server has them and the role may")
	return cmd
}

// sealedContent is the doctor's content check: the values a capsa 0.1.0
// database holds sealed, counted by the store over its one list of content
// columns, said with the words every check gives.
func sealedContent(ctx context.Context, conn *pgx.Conn) (*database.Check, error) {
	counts, err := store.CountContentOn(ctx, conn)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store's error is worded ("count content: …"); the doctor names the check once around it
	}
	if counts.Sealed == 0 {
		return nil, nil
	}
	return &database.Check{Name: "content", Status: database.StatusFailed,
		Detail: store.SealedContentDetail(counts.Sealed), Fix: store.SealedContentFix}, nil
}
