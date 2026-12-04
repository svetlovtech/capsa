package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/store"
)

// The two variables `capsa decrypt` reads the content key from. They are no
// longer settings of the server (journal 020): capsa stores plaintext, and
// for every other command a set one is a refusal (cli.load).
const (
	contentKeyEnvName     = "CAPSA_CONTENT_KEY"
	contentKeyFileEnvName = "CAPSA_CONTENT_KEY_FILE"
)

// contentKeyConfigured says whether the environment names a content key —
// the variable, or the file's path. Read after LoadConfig, which has loaded
// the env file into the environment.
func contentKeyConfigured() bool {
	return strings.TrimSpace(os.Getenv(contentKeyFileEnvName)) != "" || strings.TrimSpace(os.Getenv(contentKeyEnvName)) != ""
}

// readContentKey reads the key from CAPSA_CONTENT_KEY, or from the file
// named by CAPSA_CONTENT_KEY_FILE when that is set. The file wins: an
// environment variable is spread into every child process a host launches
// (every stdio server an agent starts), while a path is not, and a file
// carries permissions an environment cannot. The file must be readable by
// its owner alone and must not be empty. No key is "" — the command then
// can only say what is sealed.
func readContentKey() (string, error) {
	path := strings.TrimSpace(os.Getenv(contentKeyFileEnvName))
	if path == "" {
		return strings.TrimSpace(os.Getenv(contentKeyEnvName)), nil
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 { // #nosec G703 -- the key file is the operator's choice, read-only
			return "", fmt.Errorf("%s: %s is readable by group or others; chmod 600 it", contentKeyFileEnvName, path)
		}
	}
	raw, err := os.ReadFile(path) // #nosec G703 -- the key file is the operator's choice, read-only
	if err != nil {
		return "", fmt.Errorf("%s: %w", contentKeyFileEnvName, err)
	}
	key := strings.TrimSpace(string(raw))
	if key == "" {
		return "", fmt.Errorf("%s: %s is empty", contentKeyFileEnvName, path)
	}
	return key, nil
}

// contentKeyBox is the key as a Box; nil (and no error) for no key.
func contentKeyBox() (*store.Box, error) {
	spelled, err := readContentKey()
	if err != nil {
		return nil, err
	}
	if spelled == "" {
		return nil, nil
	}
	key, err := store.ParseKey(spelled)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", contentKeyEnvName, err)
	}
	box, err := store.NewBox(key)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", contentKeyEnvName, err)
	}
	return box, nil
}

// newDecryptCmd is `capsa decrypt`: open every value capsa 0.1.0 sealed, in
// place — the way out of a 0.1.0 database, and the only reader of the key.
// The key is proved against the first sealed value of every table before a
// row is touched, and a value the rewrite cannot open takes the whole run
// back. It touches every row of the database, so it says what it is about to
// do before doing it: --dry-run only counts, and without --yes the command
// prints what it would change and exits 1 — a script that forgot the flag
// must not believe the rows were rewritten.
func newDecryptCmd(c *cli) *cobra.Command {
	var dry, yes bool
	cmd := &cobra.Command{
		Use:   "decrypt",
		Short: "Open every value capsa 0.1.0 sealed, in place: the way out of a sealed database",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			box, err := contentKeyBox()
			if err != nil {
				return fmt.Errorf("decrypt: %w", err)
			}
			svc, err := c.openService(box)
			if err != nil {
				return err
			}
			counts, err := svc.ContentCounts(cmd.Context())
			if err != nil {
				return fmt.Errorf("decrypt: %w", err)
			}
			if counts.Sealed > 0 {
				if box == nil {
					// Without the key the command can only say what is
					// sealed: the startup check's own message, the way out
					// included.
					_, err := svc.CheckContent(cmd.Context())
					return fmt.Errorf("decrypt refused: %w", err)
				}
				if err := svc.ProveContentKey(cmd.Context()); err != nil {
					return fmt.Errorf("decrypt refused: the key does not open the stored content (another key sealed it, or a value was moved): %w", err)
				}
			}
			if dry || !yes {
				printJSON(map[string]any{"dry_run": true, "operation": "decrypt", "values_to_change": counts.Sealed,
					"sealed_values": counts.Sealed, "plaintext_values": counts.Plain,
					"note": "nothing was changed; rerun with --yes to " + decryptVerb})
			}
			if dry {
				return nil
			}
			if !yes {
				// Asked for a rewrite, got a count: a script must notice.
				return fmt.Errorf("decrypt changed nothing: rerun with --yes to %s", decryptVerb)
			}
			n, err := svc.DecryptAll(cmd.Context())
			if err != nil {
				return fmt.Errorf("decrypt: %w", err)
			}
			printJSON(map[string]any{"operation": "decrypt", "values_changed": n, "next": decryptNext})
			return nil
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "only report how many values would change (the default without --yes)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "confirm the rewrite")
	return cmd
}

// decryptVerb is what --yes lets the command do, for the message that asks
// for it.
const decryptVerb = "put plaintext back into every sealed row"

// decryptNext says what the rewrite leaves for the operator: capsa is as
// safe as its PostgreSQL from here, and the key must go — every other
// command refuses while it is set.
const decryptNext = "remove " + contentKeyEnvName + " and " + contentKeyFileEnvName + " from the environment (an env file too) and start again: " +
	"capsa stores plaintext, and every other command refuses while a key is set"
