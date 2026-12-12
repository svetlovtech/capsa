package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/example"
)

// exampleSlug is the slug the next command stores the bundle as.
const exampleSlug = "kb"

// newExampleCmd is `capsa example`: write a small OKF bundle, so a first import
// needs no clone of the repository.
func newExampleCmd(_ *cli) *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "example",
		Short: "Write a small OKF bundle to try capsa with",
		Long: `Write a small OKF bundle to try capsa with: three fictional concepts — a lighthouse, a telemetry
pipeline, deploys — the files the smoke test imports.

--dir names the directory. It is made when it is not there; one that holds anything is refused
(exit 1) and nothing is written: no file is written over, and there is no --yes. The document names
the next command: ` + "`capsa import` where the settings name a database, `capsa init --docker` where they name none. " +
			"No database and no server is needed here.",
		Args: cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			// A wrong invocation is answered before anything is read; the bundle needs no configuration.
			if dir == "" {
				return usagef("example needs --dir")
			}
			return nil
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			n, err := example.Write(dir)
			if err != nil {
				return exampleRefusal(dir, err)
			}
			next, note := exampleNext(dir)
			printJSON(exampleDoc{Dir: dir, Files: n, Next: next, Note: note})
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "the directory the bundle is written to (empty, or not yet there)")
	return cmd
}

// exampleRefusal words a write that did not happen: --dir named, and what to do.
func exampleRefusal(dir string, err error) error {
	switch {
	case errors.Is(err, example.ErrNotEmpty):
		return fmt.Errorf("--dir %s holds entries: capsa example writes into a directory that is empty or not there yet, "+
			"and never over a file — name another directory with --dir, or empty this one", dir)
	case errors.Is(err, example.ErrNotDirectory):
		return fmt.Errorf("--dir %s is a file: capsa example writes a directory — name one with --dir", dir)
	}
	return fmt.Errorf("write the bundle under --dir %s: %w", dir, err)
}

// exampleNext is the command that stores what was written, and a note where it
// needs one. The door is read as every command reads the settings — the env
// files in their order, then the environment. `capsa import` opens the
// database, as every command that stores does: it is the next one where one is
// named. A machine that reaches a server alone has no command that stores a
// directory — `capsa mcp` alone is that server's client — so the import stands,
// with where it runs. Where no door is named the way in is the setup in one
// command. A configuration that does not load is not this command's to report:
// the next one loads it again and names what is wrong.
func exampleNext(dir string) (next, note string) {
	cfg, _, _ := capsa.LoadConfigFrom(os.Getenv("ENV_FILE"))
	if cfg.DatabaseURL != "" {
		return exampleImport(dir), ""
	}
	if cfg.ServerURL != "" {
		return exampleImport(dir), "run it where the database is: this machine reaches a server alone (" +
			serverEnv + "), and from here capsa mcp alone is that server's client"
	}
	return "capsa init --docker --bundle " + shQuote(dir) + " --slug " + exampleSlug, ""
}

func exampleImport(dir string) string {
	return "capsa import --dir " + shQuote(dir) + " --slug " + exampleSlug
}

// exampleDoc is the document `capsa example` prints: where the bundle stands,
// how many files it holds, and the command that stores it.
type exampleDoc struct {
	Dir   string `json:"dir"`
	Files int    `json:"files"`
	Next  string `json:"next"`
	// Note says where Next runs when this machine is the client of a server alone.
	Note string `json:"note,omitempty"`
}
