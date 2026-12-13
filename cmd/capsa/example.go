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
		Long: `Write a small OKF bundle to try capsa with: a starter project of three fictional concepts — a
service, a playbook and a convention — that lints to nothing, so its first import prints no finding.

--dir names the directory. It is made when it is not there; one that holds anything is refused
(exit 1) and nothing is written: no file is written over, and there is no --yes. The document names
the next command: ` + "`capsa import` where the settings name a database, `capsa init --docker` where they name none. " +
			"No database and no server is needed here. Where the settings name no embeddings endpoint, the document says\n" +
			"in one line how search by meaning is added: two settings of the env file, and `capsa index` after.",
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
			next, embeddings := examplePlan(dir)
			printJSON(exampleDoc{Dir: dir, Files: n, Next: next, Embeddings: embeddings})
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

// examplePlan is the document's part after the write: the command that stores the bundle, and the line about
// the embeddings where the settings name no endpoint. The door is read as every command reads the settings —
// the env files in their order, then the environment. `capsa import` opens the database,
// as every command that stores does: it is the next one where one is named, and
// where a server alone is named it walks that server from this machine with
// CAPSA_TOKEN — the same command, and no note. Where no door is named the way in
// is the setup in one command. A configuration that does not load is not this
// command's to report: the next one loads it again and names what is wrong.
func examplePlan(dir string) (next, embeddings string) {
	cfg, _, _ := capsa.LoadConfigFrom(os.Getenv("ENV_FILE"))
	next = exampleImport(dir)
	if cfg.DatabaseURL == "" && cfg.ServerURL == "" {
		next = "capsa init --docker --bundle " + shQuote(dir) + " --slug " + exampleSlug
	}
	if cfg.EmbeddingsBaseURL == "" {
		embeddings = exampleNoEmbeddings
	}
	return next, embeddings
}

// exampleNoEmbeddings is said beside `next` when the settings name no embeddings endpoint, in one line as
// `capsa init`'s next steps say it: the way to one — two settings of the env file, a key never on a flag —
// and the command after it.
const exampleNoEmbeddings = "none set — search is by words alone until " + initKeyEmbedURL + " and " + initKeyEmbedModel +
	" (" + initKeyEmbedKey + " too, for a hosted one) are in the env file; then capsa index embeds every pending chunk"

func exampleImport(dir string) string {
	return "capsa import --dir " + shQuote(dir) + " --slug " + exampleSlug
}

// exampleDoc is the document `capsa example` prints: where the bundle stands,
// how many files it holds, and the command that stores it.
type exampleDoc struct {
	Dir   string `json:"dir"`
	Files int    `json:"files"`
	Next  string `json:"next"`
	// Embeddings is said where the settings name no endpoint: search is by words alone until two settings are in
	// the env file, and `capsa index` after.
	Embeddings string `json:"embeddings,omitempty"`
}
