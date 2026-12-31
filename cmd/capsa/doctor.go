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
				opts = append(opts, capsa.WithVectorWidth(c.cfg.VectorWidth()), capsa.WithVectorHalf(c.cfg.VectorHalf))
				if identity := c.cfg.VectorIdentity(); identity != "" {
					opts = append(opts, capsa.WithVectorIdentity(identity))
				}
			}
			report, err := capsa.DoctorDatabase(cmd.Context(), c.cfg.DatabaseURL, fix, c.logger, opts...)
			if err != nil {
				return fmt.Errorf("doctor: %w", err)
			}
			if report.Ready {
				// The memory the build of the vector index takes, past indexBuildMemChunks: never a failure, so
				// ready stands as the doctor's own checks left it.
				if check, ok := c.indexBuildCheck(cmd); ok {
					report.Checks = append(report.Checks, check)
				}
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

// indexBuildSection names the page that holds what was measured against the memory.
const indexBuildSection = "docs/postgresql.md, «The index of the vector search: its build's memory»"

// indexBuildStatus is the doctor's verdict on a count of chunks: ok under indexBuildMemChunks or where
// CAPSA_INDEX_BUILD_MEM names a size; warn past the bound with the setting empty — the build runs inside the
// server's own maintenance_work_mem, 64 MB by default. Never a failure: the server can be used.
func indexBuildStatus(chunks int64, buildMem string) capsa.Status {
	if buildMem != "" || !indexBuildPast(chunks) {
		return capsa.StatusOK
	}
	return capsa.StatusWarn
}

// indexBuildCheck is the doctor's `index_build` check: the chunks of every base of the installation, as
// `capsa stats` counts them, against indexBuildMemChunks and CAPSA_INDEX_BUILD_MEM. Absent when the setting
// stands and saves a read of the count, or when the count cannot be read: the check says what to run, and is
// never a condition of the answer.
func (c *cli) indexBuildCheck(cmd *cobra.Command) (capsa.Check, bool) {
	if mem := c.cfg.IndexBuildMem; mem != "" {
		return capsa.Check{Name: "index_build", Status: capsa.StatusOK, Detail: fmt.Sprintf(
			"CAPSA_INDEX_BUILD_MEM names %s: past %s the build of the vector index takes that memory for itself alone, not the server's own (%s)",
			mem, indexBuildMemBound, indexBuildSection)}, true
	}
	svc, err := c.service()
	if err != nil {
		return capsa.Check{}, false
	}
	bundles, err := svc.ListBundles(cmd.Context())
	if err != nil {
		return capsa.Check{}, false
	}
	var chunks int64
	for i := range bundles {
		chunks += bundles[i].Chunks
	}
	status := indexBuildStatus(chunks, c.cfg.IndexBuildMem)
	if status == capsa.StatusOK {
		return capsa.Check{Name: "index_build", Status: status, Detail: fmt.Sprintf(
			"%d chunks, under %s: the graph of the vector index fits the server's maintenance_work_mem — 64 MB by default (%s)",
			chunks, indexBuildMemBound, indexBuildSection)}, true
	}
	return capsa.Check{Name: "index_build", Status: status, Detail: fmt.Sprintf(
		"%d chunks stand past %s, and CAPSA_INDEX_BUILD_MEM is empty: %s (%s)",
		chunks, indexBuildMemBound, indexBuildMemNotice, indexBuildSection), Fix: fmt.Sprintf(
		"set CAPSA_INDEX_BUILD_MEM before the next start builds the index — a size with its unit, 512MB or 1GB; "+
			"with Docker the container's shared memory at least that size (--shm-size) — see %s", indexBuildSection)}, true
}
